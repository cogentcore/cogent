// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package web

import (
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestResourceCacheFailures tests that the responses of error statuses and
// the errors of the resources of a page are cached, so that they are not
// gotten again for each read of the page (as those of nytimes.com, which
// its scripts read again many times), except a stop, and that the cache
// is saved with its index.
func TestResourceCacheFailures(t *testing.T) {
	gets := map[string]int{}
	rc := &resourceCache{get: func(u string) (*http.Response, error) {
		gets[u]++
		switch u {
		case "https://x/missing":
			return &http.Response{StatusCode: 404, Body: io.NopCloser(strings.NewReader("gone")), Header: http.Header{}}, nil
		case "https://x/down":
			return nil, errors.New("connection refused")
		case "https://x/stopped":
			return nil, errStopped
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("ok")), Header: http.Header{"Content-Type": {"text/css"}}}, nil
	}}
	for range 3 {
		resp, err := rc.Get("https://x/missing")
		require.NoError(t, err)
		assert.Equal(t, 404, resp.StatusCode)
		_, err = rc.Get("https://x/down")
		assert.Error(t, err)
		rc.Get("https://x/stopped")
		rc.Get("https://x/a.css")
	}
	assert.Equal(t, map[string]int{"https://x/missing": 1, "https://x/down": 1, "https://x/stopped": 3, "https://x/a.css": 1}, gets)

	dir := t.TempDir()
	n, err := rc.save(dir, 1<<20)
	require.NoError(t, err)
	assert.Equal(t, 2, n)
	index, err := os.ReadFile(filepath.Join(dir, "index.tsv"))
	require.NoError(t, err)
	assert.Contains(t, string(index), "\thttps://x/a.css\t200\ttext/css")
	assert.Contains(t, string(index), "-\thttps://x/down\terror\tconnection refused")
}

// TestResourceCacheStream tests that a streamed resource comes as it is
// read, is in the cache once all of it has been read, and that others do
// not wait for one that does not end.
func TestResourceCacheStream(t *testing.T) {
	gets := map[string]int{}
	var mu sync.Mutex
	pw := map[string]*io.PipeWriter{}
	rc := &resourceCache{get: func(u string) (*http.Response, error) {
		mu.Lock()
		defer mu.Unlock()
		gets[u]++
		r, w := io.Pipe()
		pw[u] = w
		h := http.Header{}
		if strings.HasSuffix(u, "events") {
			h.Set("Content-Type", "text/event-stream")
		}
		return &http.Response{StatusCode: 200, Body: r, Header: h}, nil
	}}
	read := func(r io.Reader, n int) string {
		b := make([]byte, n)
		_, err := io.ReadFull(r, b)
		require.NoError(t, err)
		return string(b)
	}
	for u, want := range map[string]int{"https://x/data": 1, "https://x/events": 2} {
		resp, err := rc.Stream(u)
		require.NoError(t, err)
		go pw[u].Write([]byte("one"))
		assert.Equal(t, "one", read(resp.Body, 3))
		go func() {
			pw[u].Write([]byte("two"))
			pw[u].Close()
		}()
		rest, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		assert.Equal(t, "two", string(rest))
		resp.Body.Close()

		again, err := rc.Stream(u)
		require.NoError(t, err)
		if want == 1 {
			b, _ := io.ReadAll(again.Body)
			assert.Equal(t, "onetwo", string(b))
		}
		again.Body.Close()
		assert.Equal(t, want, gets[u], u)
	}

	// not in the cache if it was not all read, and others can get it
	resp, err := rc.Stream("https://x/part")
	require.NoError(t, err)
	got := make(chan bool)
	go func() {
		r, err := rc.Stream("https://x/part")
		assert.NoError(t, err)
		r.Body.Close()
		got <- true
	}()
	select {
	case <-got:
	case <-time.After(streamPending + 2*time.Second):
		t.Error("waits for a stream that does not end")
	}
	resp.Body.Close()
	assert.Equal(t, 2, gets["https://x/part"])
}
