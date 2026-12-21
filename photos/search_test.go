// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package photos

import (
	"path/filepath"
	"testing"

	"github.com/blevesearch/bleve/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestSearchDoc tests searching the descriptions of the photos, with the
// doc: field too (and desc: and description:).
func TestSearchDoc(t *testing.T) {
	si, err := openSearch(filepath.Join(t.TempDir(), searchDir))
	require.NoError(t, err)
	defer si.Close()
	require.NoError(t, si.add(&Photo{Name: "a", Doc: "sunset over the lake"}, &Photo{Name: "b", Doc: "mountains"}))
	for _, s := range []string{"lake", "doc:lake", "desc:lake", "description:sunset"} {
		got, err := si.search(s)
		require.NoError(t, err)
		assert.Equal(t, map[string]bool{"a": true}, got, s)
	}
}

// TestSearchVersion tests that an index of another version (as one made
// before Desc was renamed Doc) is made again, empty, for adding all of the
// photos to it, and that an index of this version is kept.
func TestSearchVersion(t *testing.T) {
	dir := filepath.Join(t.TempDir(), searchDir)
	old, err := bleve.New(dir, bleve.NewIndexMapping())
	require.NoError(t, err)
	require.NoError(t, old.Index("a", map[string]string{"Desc": "lake"}))
	require.NoError(t, old.Close())

	si, err := openSearch(dir)
	require.NoError(t, err)
	assert.Zero(t, si.count(), "made again")
	require.NoError(t, si.add(&Photo{Name: "a", Doc: "lake"}))
	require.NoError(t, si.Close())

	si, err = openSearch(dir)
	require.NoError(t, err)
	defer si.Close()
	assert.Equal(t, 1, si.count(), "kept")
}
