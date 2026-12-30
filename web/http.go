// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package web

import (
	"bytes"
	"fmt"
	"net/http"
	"strings"
	"time"

	"cogentcore.org/cogent/web/script"
	"cogentcore.org/core/htmlcore/htmlengine"
)

// cookies are the cookies of the pages of the app, shared by its pages:
// they are sent with the requests of pages and their resources, and are
// those of the scripts of pages (document.cookie and fetch). The
// persistent ones are saved (see [persistentJar]).
var cookies = newPersistentJar()

// httpClient is the client of the requests of pages and their resources,
// with the [cookies], and a timeout so that a server that does not respond
// does not stop the reading of a page.
var httpClient = &http.Client{Jar: cookies, Timeout: 30 * time.Second}

// postRequest is the body of a POST request that opens a page (as for the
// submission of a form), and its content type.
type postRequest struct {
	contentType string
	body        []byte
}

// withCookies returns a function that gets URLs as the given one does,
// except for http and https URLs, which it gets with the [cookies]. It
// returns the response once its headers have been gotten, and its body comes
// as it is read, without a timeout, which [resourceCache] has for it.
func withCookies(get func(url string) (*http.Response, error)) func(url string) (*http.Response, error) {
	return func(url string) (*http.Response, error) {
		if !strings.HasPrefix(url, "http:") && !strings.HasPrefix(url, "https:") {
			return get(url)
		}
		req, err := newRequest(http.MethodGet, url, nil)
		if err != nil {
			return nil, err
		}
		client := *httpClient
		client.Timeout = 0 // (it is of all of the response)
		return script.DoLive(&client, req)
	}
}

// doRequest makes the given request with the [httpClient], with the
// headers of browsers ([htmlengine.SetRequestHeaders]), and with the given body, if not nil.
func doRequest(method, url string, post *postRequest) (*http.Response, error) {
	req, err := newRequest(method, url, post)
	if err != nil {
		return nil, err
	}
	return httpClient.Do(req)
}

// newRequest returns the request of [doRequest].
func newRequest(method, url string, post *postRequest) (*http.Request, error) {
	var body *bytes.Reader
	if post != nil {
		body = bytes.NewReader(post.body)
	} else {
		body = bytes.NewReader(nil)
	}
	req, err := http.NewRequest(method, url, body)
	if err != nil {
		return nil, err
	}
	htmlengine.SetRequestHeaders(req)
	if post != nil {
		req.Header.Set("Content-Type", post.contentType)
	}
	return req, nil
}

// postPage opens the page of the given URL with the given POST request
// (see [pageResponse]).
func postPage(url string, post *postRequest) (*http.Response, error) {
	return pageResponse(doRequest(http.MethodPost, url, post))
}

// getPage gets the page of the given URL with the given context (see
// [pageResponse]), and other URLs (as data: URLs) as [htmlengine.Get] does.
func getPage(ctx *htmlengine.Context, url string) (*http.Response, error) {
	if !strings.HasPrefix(url, "http:") && !strings.HasPrefix(url, "https:") {
		return htmlengine.Get(ctx, url)
	}
	return pageResponse(ctx.GetURL(url))
}

// pageResponse returns the given response of a page, or an error (closing
// its body) if its status is not OK, except for a page of HTML with an
// error status, which is shown as browsers show it (as the page of
// google.com about unusual traffic, of status 429, which was only an
// error).
func pageResponse(resp *http.Response, err error) (*http.Response, error) {
	if err != nil {
		return resp, err
	}
	if resp.StatusCode == http.StatusOK {
		return resp, nil
	}
	if resp.StatusCode >= 400 && strings.Contains(resp.Header.Get("Content-Type"), "html") {
		return resp, nil
	}
	resp.Body.Close()
	return resp, fmt.Errorf("got error status %q (code %d)", resp.Status, resp.StatusCode)
}
