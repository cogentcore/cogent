// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package main

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"image"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"cogentcore.org/core/core"
	"cogentcore.org/core/events"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// readArchive returns the contents of the files in the given archive by
// their names, with those of links being what they link to, and their modes.
func readArchive(t *testing.T, path string) (map[string]string, map[string]fs.FileMode) {
	files, modes := map[string]string{}, map[string]fs.FileMode{}
	add := func(name string, mode fs.FileMode, r io.Reader) {
		b, err := io.ReadAll(r)
		require.NoError(t, err)
		files[name], modes[name] = string(b), mode
	}
	if strings.HasSuffix(path, ".zip") {
		zr, err := zip.OpenReader(path)
		require.NoError(t, err)
		defer zr.Close()
		for _, f := range zr.File {
			r, err := f.Open()
			require.NoError(t, err)
			add(f.Name, f.Mode(), r)
			r.Close()
		}
		return files, modes
	}
	f, err := os.Open(path)
	require.NoError(t, err)
	defer f.Close()
	gz, err := gzip.NewReader(f)
	require.NoError(t, err)
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return files, modes
		}
		require.NoError(t, err)
		add(h.Name, h.FileInfo().Mode(), io.MultiReader(strings.NewReader(h.Linkname), tr))
	}
}

// TestMakeArchive tests the archives of a directory, in each format: its contents, including
// hidden files, empty directories, modes and links, and its name when
// there is one already.
func TestMakeArchive(t *testing.T) {
	for _, af := range archiveFormats {
		t.Run(af.ext, func(t *testing.T) { testMakeArchive(t, af) })
	}
}

func testMakeArchive(t *testing.T, af *archiveFormat) {
	root := testRoot(t)
	docs := filepath.Join(root, "docs")
	require.NoError(t, os.MkdirAll(filepath.Join(docs, "sub", "empty"), 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(docs, ".hid"), []byte("hidden"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(docs, "sub", "run.sh"), []byte("#!/bin/sh\n"), 0o755))
	want := map[string]string{
		"docs/": "", "docs/readme.md": "docs/readme.md\n", "docs/.hid": "hidden",
		"docs/sub/": "", "docs/sub/empty/": "", "docs/sub/run.sh": "#!/bin/sh\n",
	}
	links := runtime.GOOS != "windows" // (where they need a privilege)
	if links {
		require.NoError(t, os.Symlink("readme.md", filepath.Join(docs, "link")))
		require.NoError(t, os.Symlink("sub", filepath.Join(docs, "dirlink")))
		want["docs/link"], want["docs/dirlink"] = "readme.md", "sub"
	}

	zf, err := makeArchive(af, docs)
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(root, "docs."+af.ext), zf)
	files, modes := readArchive(t, zf)
	assert.Equal(t, want, files)
	assert.True(t, modes["docs/sub/"].IsDir())
	if links {
		assert.Equal(t, fs.FileMode(0o755), modes["docs/sub/run.sh"].Perm())
		assert.NotZero(t, modes["docs/link"]&fs.ModeSymlink)
	}

	// one that exists is not overwritten
	require.NoError(t, os.WriteFile(zf, []byte("mine"), 0o644))
	zf1, err := makeArchive(af, docs+string(filepath.Separator))
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(root, "docs_1."+af.ext), zf1)
	b, err := os.ReadFile(zf)
	require.NoError(t, err)
	assert.Equal(t, "mine", string(b))

	if links { // of a link to a directory, by the name of the link
		require.NoError(t, os.Symlink(docs, filepath.Join(root, "mydocs")))
		zf, err = makeArchive(af, filepath.Join(root, "mydocs"))
		require.NoError(t, err)
		files, _ = readArchive(t, zf)
		assert.Equal(t, "docs/readme.md\n", files["mydocs/readme.md"])
	}

	// nothing is left after an error
	_, err = makeArchive(af, filepath.Join(root, "none"))
	assert.Error(t, err)
	assert.NoFileExists(t, filepath.Join(root, "none."+af.ext))
	_, err = makeArchive(af, string(filepath.Separator))
	assert.Error(t, err)
}

// TestMakeArchiveMenus tests Make zip and Make tar.gz in the context menus of the directory
// table and the file tree, which make an archive of each of the selected
// directories, and show it in the table.
func TestMakeArchiveMenus(t *testing.T) {
	root := testRoot(t)
	testSettings(t)
	b := core.NewBody()
	fl := NewFiles(b).SetRoot(root)

	// makeArchive clicks the item for the given format in the given menus
	makeArchive := func(ext string, menus ...func(m *core.Scene, pos image.Point)) {
		m := core.NewScene()
		for _, menu := range menus {
			menu(m, image.Point{})
		}
		for _, c := range m.Children {
			if bt, ok := c.(*core.Button); ok && bt.Text == "Make "+ext {
				bt.Send(events.Click)
				return
			}
		}
		t.Error("no Make " + ext)
	}
	// shown waits until the given files are in the table
	shown := func(files ...string) {
		assert.Eventually(t, func() bool {
			b.AsyncLock()
			defer b.AsyncUnlock()
			nms := names(fl.CurrentDirTable())
			return !slices.ContainsFunc(files, func(f string) bool { return !slices.Contains(nms, f) })
		}, 5*time.Second, 10*time.Millisecond, "%v", files)
	}
	core.RenderImage(b, core.Locked(b, func() {
		dt := fl.CurrentDirTable()
		dt.table.ResetSelection()
		for _, row := range []int{0, 1, 2} { // docs, src and a.go
			dt.table.SelectIndex(dt.table.SliceIndex(row))
		}
		makeArchive("zip", dt.contextMenu)
	}), func() {
		shown("docs.zip", "src.zip")
		assert.NoFileExists(t, filepath.Join(root, "a.go.zip"), "only directories")
	}, core.Locked(b, func() {
		fn, ok := fl.Tree.FindFile(filepath.Join(root, "docs"))
		require.True(t, ok)
		fn.SelectEvent(events.SelectOne) // (as the context menu does)
		makeArchive("zip", fn.ContextMenus...)
		makeArchive("tar.gz", fn.ContextMenus...)
	}), func() {
		shown("docs_1.zip", "docs.tar.gz")
	})
	for _, f := range []string{"docs_1.zip", "docs.tar.gz"} {
		files, _ := readArchive(t, filepath.Join(root, f))
		assert.Equal(t, map[string]string{"docs/": "", "docs/readme.md": "docs/readme.md\n"}, files, f)
	}
}
