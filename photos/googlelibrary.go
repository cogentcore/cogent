// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package photos

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"strings"
)

// The photos are backed up to Google Photos with its Library API, which
// since March 2025 only lets apps add photos and albums, and change and
// read those they added: not read the other photos, nor delete any, nor
// share albums, which is done in Google Photos.

// The OAuth scopes of the Library API of Google Photos: adding photos and
// albums, and changing and reading those added by the app.
const (
	libraryAppendScope = "https://www.googleapis.com/auth/photoslibrary.appendonly"
	libraryEditScope   = "https://www.googleapis.com/auth/photoslibrary.edit.appcreateddata"
	libraryReadScope   = "https://www.googleapis.com/auth/photoslibrary.readonly.appcreateddata"
)

// libraryAPI is the base URL of the Library API, which is another one in
// tests.
var libraryAPI = "https://photoslibrary.googleapis.com/v1"

// libraryBatch is the most items in one request of the Library API, as for
// adding photos, or photos to an album.
const libraryBatch = 50

// libraryClient is a client of the Library API, with an HTTP client that
// adds the OAuth token of the account to its requests.
type libraryClient struct {
	http *http.Client

	// api is the base URL of the API, [libraryAPI] if "", as in tests of
	// more than one account.
	api string
}

// url returns the URL of the given path of the API.
func (lc *libraryClient) url(path string) string {
	if lc.api != "" {
		return lc.api + path
	}
	return libraryAPI + path
}

func (lc *libraryClient) do(ctx context.Context, method, u string, body, res any) error {
	return doJSON(ctx, lc.http, method, u, body, res)
}

// itemStatus is the status of an item in a batch request.
type itemStatus struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// libraryAlbum is an album in Google Photos.
type libraryAlbum struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

// mimeTypeOf returns the mime type of files with the given extension, as
// .heic, or "" if it is not known.
func mimeTypeOf(ext string) string {
	switch ext {
	case ".heic", ".heif":
		return "image/heic"
	case ".mov":
		return "video/quicktime"
	case ".avi":
		return "video/x-msvideo"
	case ".mts", ".m2ts":
		return "video/mp2t"
	}
	return mime.TypeByExtension(ext)
}

// upload uploads the bytes of the given file, returning the upload token
// for adding it with [libraryClient.create].
func (lc *libraryClient) upload(ctx context.Context, filename, ext string) (string, error) {
	f, err := os.Open(filename)
	if err != nil {
		return "", err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, lc.url("/uploads"), f)
	if err != nil {
		return "", err
	}
	req.ContentLength = st.Size()
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("X-Goog-Upload-Protocol", "raw")
	if mt := mimeTypeOf(ext); mt != "" {
		req.Header.Set("X-Goog-Upload-Content-Type", mt)
	}
	resp, err := lc.http.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}
	if resp.StatusCode/100 != 2 {
		return "", apiError(resp.StatusCode, data)
	}
	return strings.TrimSpace(string(data)), nil
}

// newItem is a photo uploaded, to be added with [libraryClient.create].
type newItem struct {
	Token    string
	Filename string
	Desc     string
}

// create adds the given uploaded photos (at most [libraryBatch]) to Google
// Photos, returning their IDs, "" for those not added, with their errors.
func (lc *libraryClient) create(ctx context.Context, items []newItem) ([]string, []error, error) {
	type simple struct {
		UploadToken string `json:"uploadToken"`
		FileName    string `json:"fileName"`
	}
	type item struct {
		Description string `json:"description,omitempty"`
		Simple      simple `json:"simpleMediaItem"`
	}
	body := struct {
		Items []item `json:"newMediaItems"`
	}{}
	for _, it := range items {
		desc := it.Desc
		if r := []rune(desc); len(r) > 1000 {
			desc = string(r[:1000])
		}
		body.Items = append(body.Items, item{Description: desc, Simple: simple{it.Token, it.Filename}})
	}
	var res struct {
		Results []struct {
			UploadToken string      `json:"uploadToken"`
			Status      *itemStatus `json:"status"`
			MediaItem   *struct {
				ID string `json:"id"`
			} `json:"mediaItem"`
		} `json:"newMediaItemResults"`
	}
	if err := lc.do(ctx, http.MethodPost, lc.url("/mediaItems:batchCreate"), body, &res); err != nil {
		return nil, nil, err
	}
	ids := make([]string, len(items))
	errs := make([]error, len(items))
	byToken := map[string]int{}
	for i, it := range items {
		byToken[it.Token] = i
		errs[i] = errors.New("not added by Google Photos")
	}
	for _, r := range res.Results {
		i, ok := byToken[r.UploadToken]
		if !ok {
			continue
		}
		if r.MediaItem != nil && r.MediaItem.ID != "" {
			ids[i], errs[i] = r.MediaItem.ID, nil
		} else if r.Status != nil {
			errs[i] = fmt.Errorf("not added by Google Photos: %s", r.Status.Message)
		}
	}
	return ids, errs, nil
}

// albums returns the albums made by the app.
func (lc *libraryClient) albums(ctx context.Context) ([]libraryAlbum, error) {
	var all []libraryAlbum
	token := ""
	for {
		q := url.Values{"pageSize": {"50"}, "excludeNonAppCreatedData": {"true"}}
		if token != "" {
			q.Set("pageToken", token)
		}
		var res struct {
			Albums        []libraryAlbum `json:"albums"`
			NextPageToken string         `json:"nextPageToken"`
		}
		if err := lc.do(ctx, http.MethodGet, lc.url("/albums?"+q.Encode()), nil, &res); err != nil {
			return all, err
		}
		all = append(all, res.Albums...)
		if res.NextPageToken == "" {
			return all, nil
		}
		token = res.NextPageToken
	}
}

// createAlbum makes an album with the given title, returning its ID.
func (lc *libraryClient) createAlbum(ctx context.Context, title string) (string, error) {
	var res libraryAlbum
	body := map[string]any{"album": map[string]string{"title": title}}
	if err := lc.do(ctx, http.MethodPost, lc.url("/albums"), body, &res); err != nil {
		return "", err
	}
	return res.ID, nil
}

// renameAlbum sets the title of the given album.
func (lc *libraryClient) renameAlbum(ctx context.Context, id, title string) error {
	u := lc.url("/albums/" + url.PathEscape(id) + "?updateMask=title")
	return lc.do(ctx, http.MethodPatch, u, map[string]string{"title": title}, nil)
}

// addToAlbum adds the given photos (at most [libraryBatch]) to the given
// album, or removes them from it, if remove.
func (lc *libraryClient) addToAlbum(ctx context.Context, album string, ids []string, remove bool) error {
	op := ":batchAddMediaItems"
	if remove {
		op = ":batchRemoveMediaItems"
	}
	u := lc.url("/albums/" + url.PathEscape(album) + op)
	return lc.do(ctx, http.MethodPost, u, map[string]any{"mediaItemIds": ids}, nil)
}

// setDesc sets the description of the given photo.
func (lc *libraryClient) setDesc(ctx context.Context, id, desc string) error {
	if r := []rune(desc); len(r) > 1000 {
		desc = string(r[:1000])
	}
	u := lc.url("/mediaItems/" + url.PathEscape(id) + "?updateMask=description")
	return lc.do(ctx, http.MethodPatch, u, map[string]string{"description": desc}, nil)
}

// gone returns which of the given photos (at most [libraryBatch]) are no
// longer in Google Photos, as those deleted there.
func (lc *libraryClient) gone(ctx context.Context, ids []string) (map[string]bool, error) {
	if len(ids) == 0 {
		return map[string]bool{}, nil
	}
	q := url.Values{"mediaItemIds": ids}
	var res struct {
		Results []struct {
			Status    *itemStatus `json:"status"`
			MediaItem *struct {
				ID string `json:"id"`
			} `json:"mediaItem"`
		} `json:"mediaItemResults"`
	}
	if err := lc.do(ctx, http.MethodGet, lc.url("/mediaItems:batchGet?"+q.Encode()), nil, &res); err != nil {
		return nil, err
	}
	if len(res.Results) != len(ids) {
		return nil, fmt.Errorf("google photos: %d results for %d photos", len(res.Results), len(ids))
	}
	g := map[string]bool{}
	for i, r := range res.Results {
		if r.MediaItem == nil || r.MediaItem.ID == "" {
			g[ids[i]] = true
		}
	}
	return g, nil
}

// isQuota returns whether the given error is that of the limit of the
// requests to Google Photos, per day or minute.
func isQuota(err error) bool {
	var ge *googleError
	return errors.As(err, &ge) && (ge.HTTP == http.StatusTooManyRequests || ge.Status == "RESOURCE_EXHAUSTED")
}
