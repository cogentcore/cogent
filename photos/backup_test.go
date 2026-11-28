// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package photos

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeLibrary is a fake Library API of Google Photos, in memory.
type fakeLibrary struct {
	mu sync.Mutex

	// uploads are the bytes uploaded, by upload token.
	uploads map[string][]byte

	// items are the descriptions of the photos, by ID, and byHash their IDs
	// by the hash of their bytes, as the same bytes are the same photo.
	items  map[string]string
	byHash map[string]string

	// albums are the titles of the albums, and members their photos.
	albums  map[string]string
	members map[string][]string

	// there are the photos there already, not added by the app, by the
	// hash of their bytes, which the app cannot see nor put in albums.
	there map[string]string

	// requests counts the requests, other than uploads; quota is the
	// number of uploads allowed, before returning 429, if > 0.
	requests, uploaded, quota int
	n                         int
}

func newFakeLibrary(t *testing.T) (*fakeLibrary, *libraryClient) {
	fl := &fakeLibrary{uploads: map[string][]byte{}, items: map[string]string{}, byHash: map[string]string{}, there: map[string]string{},
		albums: map[string]string{}, members: map[string][]string{}}
	reply := func(w http.ResponseWriter, v any) { json.NewEncoder(w).Encode(v) }
	decode := func(r *http.Request, v any) { require.NoError(t, json.NewDecoder(r.Body).Decode(v)) }
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/uploads", func(w http.ResponseWriter, r *http.Request) {
		fl.mu.Lock()
		defer fl.mu.Unlock()
		if fl.quota > 0 && fl.uploaded >= fl.quota {
			w.WriteHeader(http.StatusTooManyRequests)
			reply(w, map[string]any{"error": map[string]any{"message": "Quota exceeded", "status": "RESOURCE_EXHAUSTED"}})
			return
		}
		assert.Equal(t, "raw", r.Header.Get("X-Goog-Upload-Protocol"))
		b, _ := io.ReadAll(r.Body)
		fl.uploaded++
		fl.n++
		tok := fmt.Sprintf("tok%d", fl.n)
		fl.uploads[tok] = b
		io.WriteString(w, tok)
	})
	mux.HandleFunc("POST /v1/mediaItems:batchCreate", func(w http.ResponseWriter, r *http.Request) {
		fl.mu.Lock()
		defer fl.mu.Unlock()
		fl.requests++
		var body struct {
			NewMediaItems []struct {
				Description     string
				SimpleMediaItem struct{ UploadToken string }
			}
		}
		decode(r, &body)
		assert.LessOrEqual(t, len(body.NewMediaItems), libraryBatch)
		var res []map[string]any
		for _, it := range body.NewMediaItems {
			b := fl.uploads[it.SimpleMediaItem.UploadToken]
			h := fmt.Sprintf("%x", sha256.Sum256(b))
			if id, ok := fl.there[h]; ok { // the same photo, not the app's
				res = append(res, map[string]any{"uploadToken": it.SimpleMediaItem.UploadToken,
					"status": map[string]any{"message": "Success"}, "mediaItem": map[string]any{"id": id}})
				continue
			}
			id := fl.byHash[h]
			if _, ok := fl.items[id]; !ok { // none, or deleted
				id = ""
			}
			if id == "" {
				fl.n++
				id = fmt.Sprintf("m%d", fl.n)
				fl.byHash[h] = id
			}
			fl.items[id] = it.Description
			res = append(res, map[string]any{"uploadToken": it.SimpleMediaItem.UploadToken,
				"status": map[string]any{"message": "Success"}, "mediaItem": map[string]any{"id": id}})
		}
		reply(w, map[string]any{"newMediaItemResults": res})
	})
	mux.HandleFunc("GET /v1/mediaItems:batchGet", func(w http.ResponseWriter, r *http.Request) {
		fl.mu.Lock()
		defer fl.mu.Unlock()
		fl.requests++
		var res []map[string]any
		for _, id := range r.URL.Query()["mediaItemIds"] {
			if _, ok := fl.items[id]; ok {
				res = append(res, map[string]any{"mediaItem": map[string]any{"id": id}})
			} else {
				res = append(res, map[string]any{"status": map[string]any{"code": 5, "message": "NOT_FOUND"}})
			}
		}
		reply(w, map[string]any{"mediaItemResults": res})
	})
	mux.HandleFunc("PATCH /v1/mediaItems/{id}", func(w http.ResponseWriter, r *http.Request) {
		fl.mu.Lock()
		defer fl.mu.Unlock()
		fl.requests++
		var body struct{ Description string }
		decode(r, &body)
		fl.items[r.PathValue("id")] = body.Description
		reply(w, map[string]any{})
	})
	mux.HandleFunc("GET /v1/albums", func(w http.ResponseWriter, r *http.Request) {
		fl.mu.Lock()
		defer fl.mu.Unlock()
		fl.requests++
		assert.Equal(t, "true", r.URL.Query().Get("excludeNonAppCreatedData"))
		var res []map[string]any
		for id, title := range fl.albums {
			res = append(res, map[string]any{"id": id, "title": title})
		}
		reply(w, map[string]any{"albums": res})
	})
	mux.HandleFunc("POST /v1/albums", func(w http.ResponseWriter, r *http.Request) {
		fl.mu.Lock()
		defer fl.mu.Unlock()
		fl.requests++
		var body struct{ Album struct{ Title string } }
		decode(r, &body)
		fl.n++
		id := fmt.Sprintf("a%d", fl.n)
		fl.albums[id] = body.Album.Title
		reply(w, map[string]any{"id": id, "title": body.Album.Title})
	})
	mux.HandleFunc("PATCH /v1/albums/{id}", func(w http.ResponseWriter, r *http.Request) {
		fl.mu.Lock()
		defer fl.mu.Unlock()
		fl.requests++
		var body struct{ Title string }
		decode(r, &body)
		fl.albums[r.PathValue("id")] = body.Title
		reply(w, map[string]any{})
	})
	mux.HandleFunc("POST /v1/albums/{op}", func(w http.ResponseWriter, r *http.Request) {
		fl.mu.Lock()
		defer fl.mu.Unlock()
		fl.requests++
		id, op, _ := strings.Cut(r.PathValue("op"), ":")
		var body struct{ MediaItemIds []string }
		decode(r, &body)
		assert.LessOrEqual(t, len(body.MediaItemIds), libraryBatch)
		if _, ok := fl.albums[id]; !ok {
			w.WriteHeader(http.StatusNotFound)
			reply(w, map[string]any{"error": map[string]any{"message": "no album", "status": "NOT_FOUND"}})
			return
		}
		for _, m := range body.MediaItemIds {
			if _, ok := fl.items[m]; !ok {
				w.WriteHeader(http.StatusBadRequest)
				reply(w, map[string]any{"error": map[string]any{"message": "Invalid media item ID.", "status": "INVALID_ARGUMENT"}})
				return
			}
		}
		for _, m := range body.MediaItemIds {
			switch op {
			case "batchAddMediaItems":
				if !slices.Contains(fl.members[id], m) {
					fl.members[id] = append(fl.members[id], m)
				}
			case "batchRemoveMediaItems":
				fl.members[id] = slices.DeleteFunc(fl.members[id], func(s string) bool { return s == m })
			default:
				t.Errorf("unknown album op %q", op)
			}
		}
		reply(w, map[string]any{})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return fl, &libraryClient{http: srv.Client(), api: srv.URL + "/v1"}
}

// album returns the ID of the album with the given title and its photos.
func (fl *fakeLibrary) album(title string) (string, []string) {
	fl.mu.Lock()
	defer fl.mu.Unlock()
	for id, t := range fl.albums {
		if t == title {
			m := slices.Clone(fl.members[id])
			slices.Sort(m)
			return id, m
		}
	}
	return "", nil
}

// deleteItem deletes the given photo, as by hand in Google Photos, which
// removes it from its albums.
func (fl *fakeLibrary) deleteItem(id string) {
	fl.mu.Lock()
	defer fl.mu.Unlock()
	delete(fl.items, id)
	for a, m := range fl.members {
		fl.members[a] = slices.DeleteFunc(m, func(s string) bool { return s == id })
	}
}

// me is the account of the tests.
const me = "me@example.com"

// backupOf returns the backup of the given photo in the account of the
// tests, if any.
func backupOf(ph *Photo) *GoogleBackup {
	return ph.Backups[me]
}

// ids returns the IDs of the backups of the given photos in the given
// account (that of the tests if none), sorted.
func ids(phs ...*Photo) []string {
	return idsIn(me, phs...)
}

func idsIn(acct string, phs ...*Photo) []string {
	var res []string
	for _, ph := range phs {
		res = append(res, ph.Backups[acct].ID)
	}
	slices.Sort(res)
	return res
}

func TestBackupGoogle(t *testing.T) {
	lib := smallLibrary(t, 8)
	fl, lc := newFakeLibrary(t)
	ctx := context.Background()
	backup := func() *BackupResult {
		t.Helper()
		res, err := lib.backupGoogle(ctx, lc, me, nil, nil)
		require.NoError(t, err)
		t.Log(res)
		return res
	}
	phs := lib.Photos(nil)
	require.Len(t, phs, 8)
	a, b, c := phs[0], phs[1], phs[2]
	require.NoError(t, lib.AddTag("2017 Kyoto", a, b))
	require.NoError(t, lib.AddTag("People/Alice", b, c))
	a.Desc = "the temple"
	require.NoError(t, lib.Save(a))
	phs[7].GoogleID = "picked" // from Google Photos
	require.NoError(t, lib.Save(phs[7]))

	res := backup()
	assert.Equal(t, 7, res.Uploaded)
	assert.Equal(t, 1, res.FromGoogle)
	assert.Equal(t, 2, res.Albums)
	assert.Equal(t, 0, res.ToDelete)
	assert.Len(t, fl.items, 7)
	assert.Equal(t, "the temple", fl.items[backupOf(a).ID])
	kyoto, ms := fl.album("2017 / Kyoto")
	assert.Equal(t, ids(a, b), ms)
	_, ms = fl.album("People / Alice")
	assert.Equal(t, ids(b, c), ms)

	// again: nothing to do, but checking
	fl.requests = 0
	res = backup()
	assert.Equal(t, 0, res.Uploaded)
	assert.Equal(t, 1, fl.requests, "only listing the albums")

	// the state is saved in the store
	lib.Close()
	lib2, err := OpenLibrary(lib.Dir)
	require.NoError(t, err)
	lib2.ThumbDir = lib.ThumbDir
	t.Cleanup(func() { lib2.Close() })
	lib = lib2
	a, b, c = lib.Photo(a.Name), lib.Photo(b.Name), lib.Photo(c.Name)
	require.NotNil(t, backupOf(a))

	// renaming a tag renames its album
	require.NoError(t, lib.RenameTag("2017/Kyoto", "2018/Kyoto"))
	backup()
	id, ms := fl.album("2018 / Kyoto")
	assert.Equal(t, kyoto, id, "the same album")
	assert.Equal(t, ids(a, b), ms)

	// a description, a tag removed, and a photo in the trash
	a.Desc = "the old temple"
	require.NoError(t, lib.Save(a))
	require.NoError(t, lib.RemoveTag("2018/Kyoto", b))
	require.NoError(t, lib.Trash(c))
	res = backup()
	assert.Equal(t, 1, res.ToDelete)
	assert.Equal(t, "the old temple", fl.items[backupOf(a).ID])
	_, ms = fl.album("2018 / Kyoto")
	assert.Equal(t, ids(a), ms)
	_, ms = fl.album("People / Alice")
	assert.Equal(t, ids(b), ms)
	_, ms = fl.album(trashAlbumTitle)
	assert.Equal(t, ids(c), ms)

	// restored from the trash: back in its album
	require.NoError(t, lib.Restore(c))
	res = backup()
	assert.Equal(t, 0, res.ToDelete)
	_, ms = fl.album("People / Alice")
	assert.Equal(t, ids(b, c), ms)
	_, ms = fl.album(trashAlbumTitle)
	assert.Empty(t, ms)

	// deleted here: into the trash there, until deleted there
	cid := backupOf(c).ID
	require.NoError(t, lib.Trash(c))
	require.NoError(t, lib.EmptyTrash())
	res = backup()
	assert.Equal(t, 1, res.ToDelete)
	_, ms = fl.album(trashAlbumTitle)
	assert.Equal(t, []string{cid}, ms)
	_, ms = fl.album("People / Alice")
	assert.Equal(t, ids(b), ms)
	fl.deleteItem(cid) // deleted there by hand
	res = backup()
	assert.Equal(t, 0, res.ToDelete)
	assert.Empty(t, lib.backupState(me).Deleted)

	// a changed file is uploaded again, with the old one to be deleted
	old := backupOf(a).ID
	f, err := os.OpenFile(lib.PhotoFile(a), os.O_APPEND|os.O_WRONLY, 0)
	require.NoError(t, err)
	f.Write([]byte{0})
	f.Close()
	res = backup()
	assert.Equal(t, 1, res.Uploaded)
	assert.Equal(t, 1, res.ToDelete)
	assert.NotEqual(t, old, backupOf(a).ID)
	_, ms = fl.album("2018 / Kyoto")
	assert.Equal(t, ids(a), ms)
	_, ms = fl.album(trashAlbumTitle)
	assert.Equal(t, []string{old}, ms)

	// an album deleted there is made again
	id, _ = fl.album("People / Alice")
	fl.mu.Lock()
	delete(fl.albums, id)
	fl.mu.Unlock()
	res = backup()
	assert.Equal(t, 1, res.Albums)
	nid, ms := fl.album("People / Alice")
	assert.NotEqual(t, id, nid)
	assert.Equal(t, ids(b), ms)

	// a photo deleted there by hand, not in the trash here, is uploaded
	// again, when its album changes, and the next time
	gone := backupOf(b).ID
	fl.deleteItem(gone)
	require.NoError(t, lib.AddTag("Home", b))
	backup()
	assert.Nil(t, backupOf(b), "forgotten")
	_, ms = fl.album("Home")
	assert.Empty(t, ms)
	res = backup()
	assert.Equal(t, 1, res.Uploaded)
	assert.NotEqual(t, gone, backupOf(b).ID)
	_, ms = fl.album("Home")
	assert.Equal(t, ids(b), ms)
	_, ms = fl.album("People / Alice")
	assert.Equal(t, ids(b), ms)
}

func TestBackupGoogleQuota(t *testing.T) {
	lib := smallLibrary(t, 120)
	fl, lc := newFakeLibrary(t)
	ctx := context.Background()
	fl.quota = 60
	res, err := lib.backupGoogle(ctx, lc, me, nil, nil)
	assert.ErrorIs(t, err, errQuota)
	t.Log(res, err)
	assert.Equal(t, 50, res.Uploaded, "the first batch")
	assert.Equal(t, 70, res.Left)

	fl.mu.Lock()
	fl.quota = 0 // the next day
	fl.mu.Unlock()
	res, err = lib.backupGoogle(ctx, lc, me, nil, nil)
	require.NoError(t, err)
	assert.Equal(t, 70, res.Uploaded)
	assert.Len(t, fl.items, 120)
	n := 0
	for _, ph := range lib.Photos(nil) {
		if backupOf(ph) != nil {
			n++
		}
	}
	assert.Equal(t, 120, n)
}

func TestBackupCancel(t *testing.T) {
	lib := smallLibrary(t, 120)
	fl, lc := newFakeLibrary(t)
	ctx, cancel := context.WithCancel(context.Background())
	var once sync.Once
	res, err := lib.backupGoogle(ctx, lc, me, nil, func(done, total int) {
		if done >= libraryBatch {
			once.Do(cancel)
		}
	})
	require.NoError(t, err, "stopped")
	assert.Equal(t, 50, res.Uploaded)
	assert.Equal(t, 70, res.Left)
	assert.Len(t, fl.items, 50)
}

// TestBackupAccounts tests backing up to two accounts, each with the
// photos in its dates, with a day in both.
func TestBackupAccounts(t *testing.T) {
	lib := smallLibrary(t, 6)
	fla, lca := newFakeLibrary(t)
	flb, lcb := newFakeLibrary(t)
	ctx := context.Background()
	phs := lib.Photos(nil)
	slices.Reverse(phs) // oldest first
	start := time.Date(2019, 12, 30, 12, 0, 0, 0, time.UTC)
	for i, ph := range phs { // a day apart, from 2019-12-30 to 2020-01-04
		ph.DateTaken = start.AddDate(0, 0, i)
	}
	require.NoError(t, lib.Save(phs...))
	require.NoError(t, lib.AddTag("Home", phs...))
	split := time.Date(2020, 1, 1, 0, 0, 0, 0, time.Local)
	accts := []BackupAccount{{Account: "a@example.com", To: split}, {Account: "b@example.com", From: split}}
	backup := func(i int) *BackupResult {
		t.Helper()
		lc := []*libraryClient{lca, lcb}[i]
		res, err := lib.backupGoogle(ctx, lc, accts[i].Account, accts[i].Has, nil)
		require.NoError(t, err)
		t.Log(accts[i].Account, res)
		return res
	}
	assert.Equal(t, 3, backup(0).Uploaded, "up to and with Jan 1")
	assert.Equal(t, 4, backup(1).Uploaded, "from Jan 1")
	_, ms := fla.album("Home")
	assert.Equal(t, idsIn("a@example.com", phs[:3]...), ms)
	_, ms = flb.album("Home")
	assert.Equal(t, idsIn("b@example.com", phs[2:]...), ms)
	assert.Len(t, phs[2].Backups, 2, "in both")
	assert.Equal(t, []string{"a@example.com", "b@example.com"}, lib.backupAccounts())

	// a date changed: out of a, into b
	ph := phs[0]
	aid := ph.Backups["a@example.com"].ID
	require.NoError(t, lib.SetDate(ph, start.AddDate(0, 0, 10)))
	res := backup(0)
	assert.Equal(t, 1, res.ToDelete)
	_, ms = fla.album(trashAlbumTitle)
	assert.Equal(t, []string{aid}, ms)
	_, ms = fla.album("Home")
	assert.Equal(t, idsIn("a@example.com", phs[1:3]...), ms)
	assert.Equal(t, 1, backup(1).Uploaded)
	_, ms = flb.album("Home")
	assert.Equal(t, idsIn("b@example.com", append([]*Photo{ph}, phs[2:]...)...), ms)

	// a tag renamed in both
	require.NoError(t, lib.RenameTag("Home", "Places/Home"))
	backup(0)
	backup(1)
	_, ms = fla.album("Places / Home")
	assert.Len(t, ms, 2)
	_, ms = flb.album("Places / Home")
	assert.Len(t, ms, 5)
}

// TestBackupOnly tests backing up only some of the photos, as the
// selected ones: the others are not uploaded, and those backed up before
// are left as they are, not moved to the GoogleTrash album.
func TestBackupOnly(t *testing.T) {
	lib := smallLibrary(t, 6)
	fl, lc := newFakeLibrary(t)
	ctx := context.Background()
	phs := lib.Photos(nil)
	require.NoError(t, lib.AddTag("Home", phs...))
	first := map[*Photo]bool{phs[0]: true, phs[1]: true}
	only := func(ph *Photo) bool { return first[ph] }
	res, err := lib.backupGoogleOnly(ctx, lc, me, nil, only, nil)
	require.NoError(t, err)
	assert.Equal(t, 2, res.Uploaded)
	assert.Len(t, fl.items, 2)
	_, ms := fl.album("Home")
	assert.Equal(t, ids(phs[0], phs[1]), ms)

	// others, with the first ones changed here: those are left as they are
	require.NoError(t, lib.Trash(phs[0]))
	next := map[*Photo]bool{phs[2]: true}
	res, err = lib.backupGoogleOnly(ctx, lc, me, nil, func(ph *Photo) bool { return next[ph] }, nil)
	require.NoError(t, err)
	assert.Equal(t, 1, res.Uploaded)
	assert.Equal(t, 0, res.ToDelete)
	_, ms = fl.album("Home")
	assert.Equal(t, ids(phs[0], phs[1], phs[2]), ms, "the trashed one left there")
	_, ms = fl.album(trashAlbumTitle)
	assert.Empty(t, ms)

	// all: the rest, and the trashed one
	res, err = lib.backupGoogle(ctx, lc, me, nil, nil)
	require.NoError(t, err)
	assert.Equal(t, 3, res.Uploaded)
	assert.Equal(t, 1, res.ToDelete)
}

// TestBackupThere tests backing up photos that are in Google Photos
// already, as from a phone: Google gives the photos there, which the app
// cannot see nor put in its albums, and which are recorded as there, so
// that they are not uploaded again, nor put in albums or the GoogleTrash
// album.
func TestBackupThere(t *testing.T) {
	lib := smallLibrary(t, 3)
	fl, lc := newFakeLibrary(t)
	ctx := context.Background()
	phs := lib.Photos(nil)
	require.NoError(t, lib.AddTag("2026/Davis", phs...))
	b, err := os.ReadFile(lib.PhotoFile(phs[0]))
	require.NoError(t, err)
	fl.there[fmt.Sprintf("%x", sha256.Sum256(b))] = "phone1" // backed up by the phone
	res, err := lib.backupGoogle(ctx, lc, me, nil, nil)
	require.NoError(t, err)
	t.Log(res)
	assert.Equal(t, 3, res.Uploaded)
	assert.Equal(t, 1, res.There)
	assert.Contains(t, res.String(), "in Google Photos already")
	require.NotNil(t, backupOf(phs[0]))
	assert.True(t, backupOf(phs[0]).There)
	assert.Equal(t, "phone1", backupOf(phs[0]).ID)
	_, ms := fl.album("2026 / Davis")
	assert.Equal(t, ids(phs[1], phs[2]), ms, "the others")

	// again: not uploaded again, and nothing failed
	fl.requests = 0
	res, err = lib.backupGoogle(ctx, lc, me, nil, nil)
	require.NoError(t, err)
	assert.Equal(t, 0, res.Uploaded)
	assert.Equal(t, 1, fl.requests, "only listing the albums")
	assert.NotNil(t, backupOf(phs[0]), "not forgotten")

	// trashed here: not put in GoogleTrash, which the app cannot do
	require.NoError(t, lib.Trash(phs[0]))
	res, err = lib.backupGoogle(ctx, lc, me, nil, nil)
	require.NoError(t, err)
	assert.Equal(t, 0, res.ToDelete)
	_, ms = fl.album(trashAlbumTitle)
	assert.Empty(t, ms)
}
