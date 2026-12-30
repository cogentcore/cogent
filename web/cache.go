// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package web

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	neturl "net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// resourceCache caches the resources of a page (its HTML, style sheets and
// images) by URL, so that the page can be read again without getting them
// again, as for another width of its viewport (see [Page.SizeFinal]).
// Responses of error statuses, and errors, are cached too, so that they
// are not gotten again for each read of the page.
type resourceCache struct {
	// get gets the resources that are not cached yet.
	get func(url string) (*http.Response, error)

	mu    sync.Mutex
	items map[string]*cachedResource

	// pending has the resources that are being gotten, with a channel
	// that is closed when they have been.
	pending map[string]chan struct{}

	// trace, if set, is called with each resource that is gotten (not
	// from the cache), with how long getting it took, for the verbose
	// console.
	trace atomic.Pointer[func(url string, status, size int, d time.Duration, typ string, err error)]
}

// cachedResource is a resource in a [resourceCache].
type cachedResource struct {
	status int
	header http.Header
	url    *neturl.URL // of the request, after redirects
	body   []byte
	err    error // the error getting it, if any
}

// Get returns the response for the given URL, from the cache if it is in it,
// or once it has been gotten, if it is being gotten (as by [prefetch]).
func (rc *resourceCache) Get(url string) (*http.Response, error) {
	rc.mu.Lock()
	r := rc.items[url]
	if r == nil {
		if wait := rc.pending[url]; wait != nil {
			rc.mu.Unlock()
			<-wait
			return rc.Get(url)
		}
		if rc.pending == nil {
			rc.pending = map[string]chan struct{}{}
		}
		done := make(chan struct{})
		rc.pending[url] = done
		rc.mu.Unlock()
		var err error
		r, err = rc.fetch(url)
		rc.mu.Lock()
		delete(rc.pending, url)
		if r != nil {
			if rc.items == nil {
				rc.items = map[string]*cachedResource{}
			}
			rc.items[url] = r
		}
		rc.mu.Unlock()
		close(done)
		if r == nil {
			return nil, err
		}
	} else {
		rc.mu.Unlock()
	}
	if r.err != nil {
		return nil, r.err
	}
	resp := &http.Response{StatusCode: r.status, Status: http.StatusText(r.status), Header: r.header,
		Body: io.NopCloser(bytes.NewReader(r.body))}
	if r.url != nil {
		resp.Request = &http.Request{URL: r.url}
	}
	return resp, nil
}

// resourceTimeout is how long getting a resource takes at most, except for
// those that are streamed.
const resourceTimeout = 30 * time.Second

// fetch gets the resource at the given URL, which is not in the cache,
// returning it to cache, or nil and the error if it is not to be cached
// (as when the page is stopped).
func (rc *resourceCache) fetch(url string) (*cachedResource, error) {
	start := time.Now()
	resp, err := rc.get(url)
	if err != nil {
		return rc.failed(url, start, err), err
	}
	timeout := resourceTimeout
	if isPDF(resp.Header.Get("Content-Type"), nil) {
		timeout = pdfTimeout
	}
	timer := time.AfterFunc(timeout-time.Since(start), func() { resp.Body.Close() })
	body, err := io.ReadAll(resp.Body)
	timer.Stop()
	resp.Body.Close()
	return rc.gotten(url, start, resp, body, err), err
}

// failed returns the resource to cache for the given error of the request
// of the given URL, or nil if it is not to be cached.
func (rc *resourceCache) failed(url string, start time.Time, err error) *cachedResource {
	if errors.Is(err, errStopped) {
		return nil
	}
	rc.traced(url, 0, 0, start, "", err)
	// a resource that can not be gotten is not tried again for the
	// page (each of the reads of the page that its scripts make got
	// all of those of nytimes.com again, for seconds)
	return &cachedResource{err: err}
}

// gotten returns the resource to cache for the given response of the
// request of the given URL, with the given body, or nil if there was an
// error reading it.
func (rc *resourceCache) gotten(url string, start time.Time, resp *http.Response, body []byte, err error) *cachedResource {
	rc.traced(url, resp.StatusCode, len(body), start, resp.Header.Get("Content-Type"), err)
	if err != nil {
		return nil
	}
	// (also those of an error status, which are not gotten again)
	r := &cachedResource{status: resp.StatusCode, header: resp.Header, body: body}
	if resp.Request != nil {
		r.url = resp.Request.URL
	}
	return r
}

// traced calls the trace function, if any, for a request that started at
// the given time.
func (rc *resourceCache) traced(url string, status, size int, start time.Time, typ string, err error) {
	if t := rc.trace.Load(); t != nil {
		(*t)(url, status, size, time.Since(start), typ, err)
	}
}

const (
	// streamPending is how long other requests of a URL wait for one that
	// is being streamed, as it may not end.
	streamPending = 2 * time.Second

	// streamMax is the size of the largest streamed resource that is cached.
	streamMax = 32 << 20
)

// Stream returns the response for the given URL as [resourceCache.Get]
// does, except that if it is not in the cache, it returns once the headers
// of the response have been gotten, and the body comes as it is read (as
// for the fetch of scripts, whose response may not end). It is in the cache
// once all of it has been read. The body must be closed.
func (rc *resourceCache) Stream(url string) (*http.Response, error) {
	rc.mu.Lock()
	if rc.items[url] != nil || rc.pending[url] != nil {
		wait := rc.pending[url]
		rc.mu.Unlock()
		if wait != nil {
			<-wait
			return rc.Stream(url)
		}
		return rc.Get(url)
	}
	if rc.pending == nil {
		rc.pending = map[string]chan struct{}{}
	}
	done := make(chan struct{})
	rc.pending[url] = done
	rc.mu.Unlock()
	var once sync.Once
	// release ends the wait of the others, with the resource to cache, if any
	release := func(r *cachedResource) {
		rc.mu.Lock()
		defer rc.mu.Unlock()
		if r != nil {
			if rc.items == nil {
				rc.items = map[string]*cachedResource{}
			}
			rc.items[url] = r
		}
		once.Do(func() {
			delete(rc.pending, url)
			close(done)
		})
	}
	start := time.Now()
	resp, err := rc.get(url)
	if err != nil {
		release(rc.failed(url, start, err))
		return nil, err
	}
	timer := time.AfterFunc(streamPending, func() { release(nil) })
	resp.Body = &streamedBody{ReadCloser: resp.Body, keep: !strings.Contains(resp.Header.Get("Content-Type"), "event-stream"),
		end: func(body []byte, err error, keep bool) {
			timer.Stop()
			r := rc.gotten(url, start, resp, body, err)
			if !keep {
				r = nil
			}
			release(r)
		}}
	return resp, nil
}

// streamedBody is the body of a response of [resourceCache.Stream], which
// keeps what is read of it for the cache.
type streamedBody struct {
	io.ReadCloser

	// end is called once, at the end of the body, or when it is closed
	// before that, with what was read of it if it is to be kept.
	end func(body []byte, err error, keep bool)

	mu   sync.Mutex
	keep bool
	body []byte
}

func (sb *streamedBody) Read(b []byte) (int, error) {
	n, err := sb.ReadCloser.Read(b)
	sb.mu.Lock()
	defer sb.mu.Unlock()
	if sb.keep {
		sb.body = append(sb.body, b[:n]...)
		if len(sb.body) > streamMax {
			sb.keep, sb.body = false, nil
		}
	}
	if err == io.EOF {
		sb.ended(nil)
	} else if err != nil {
		sb.ended(err)
	}
	return n, err
}

func (sb *streamedBody) Close() error {
	err := sb.ReadCloser.Close()
	sb.mu.Lock()
	defer sb.mu.Unlock()
	sb.ended(errStopped)
	return err
}

// ended calls end, the first time.
func (sb *streamedBody) ended(err error) {
	if sb.end == nil {
		return
	}
	end := sb.end
	sb.end = nil
	end(sb.body, err, sb.keep)
	sb.body = nil
}

// save writes the cached resources to the given directory, with an index
// of their URLs (index.tsv: file, URL, status and content type), for the
// page to be read again offline (see [Page.saveDOM]), up to the given
// total size.
func (rc *resourceCache) save(dir string, maxBytes int) (int, error) {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	if len(rc.items) == 0 {
		return 0, nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return 0, err
	}
	urls := make([]string, 0, len(rc.items))
	for u := range rc.items {
		urls = append(urls, u)
	}
	sort.Strings(urls)
	var index strings.Builder
	n, total := 0, 0
	for _, u := range urls {
		r := rc.items[u]
		if r.err != nil {
			fmt.Fprintf(&index, "-\t%s\terror\t%s\n", u, strings.ReplaceAll(r.err.Error(), "\t", " "))
			continue
		}
		if total+len(r.body) > maxBytes {
			continue
		}
		file := fmt.Sprintf("%04d", n)
		if err := os.WriteFile(filepath.Join(dir, file), r.body, 0o644); err != nil {
			return n, err
		}
		total += len(r.body)
		n++
		fmt.Fprintf(&index, "%s\t%s\t%d\t%s\n", file, u, r.status, r.header.Get("Content-Type"))
	}
	return n, os.WriteFile(filepath.Join(dir, "index.tsv"), []byte(index.String()), 0o644)
}
