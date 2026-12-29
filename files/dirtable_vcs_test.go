// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package main

import (
	"image"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"cogentcore.org/core/core"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestVCSMenu tests the version control items of the context menu of the
// table of the files, and what they do, in a git repository.
func TestVCSMenu(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	root := testRoot(t)
	testSettings(t)
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "git %v: %s", args, out)
		return string(out)
	}
	b := core.NewBody()
	fl := NewFiles(b).SetRoot(root)

	// enabled returns the version control items of the menu for the file in
	// the given row, and whether each is enabled
	enabled := func(row int) map[string]bool {
		dt := fl.CurrentDirTable()
		selectRow(dt, row)
		m := core.NewScene()
		dt.contextMenu(m, image.Point{})
		items := map[string]bool{}
		for _, c := range m.Children {
			if fb, ok := c.(*core.FuncButton); ok && strings.HasSuffix(fb.Text, "Git") {
				items[strings.Fields(fb.Text)[0]] = !fb.IsDisabled()
			}
		}
		return items
	}
	const docs, aGo, bTxt = 0, 2, 3
	core.AssertRender(t, b, "vcs", func() {
		b.AsyncLock()
		defer b.AsyncUnlock()
		dt := fl.CurrentDirTable()
		assert.Empty(t, enabled(aGo), "not in a repository")

		git("init", "-q", "-b", "main")
		git("config", "user.name", "Test")
		git("config", "user.email", "test@example.com")
		git("config", "commit.gpgsign", "false")
		git("config", "core.autocrlf", "false")
		git("add", "docs", "a.go")
		git("commit", "-q", "-m", "first")

		file := map[string]bool{"Add": false, "Delete": true, "Commit": true, "Revert": true, "Diff": true, "Log": true, "Blame": true}
		assert.Equal(t, file, enabled(aGo))
		assert.Equal(t, map[string]bool{"Add": true, "Delete": false, "Commit": false, "Revert": false, "Diff": false, "Log": false, "Blame": false}, enabled(bTxt), "untracked")
		assert.Equal(t, map[string]bool{"Add": true, "Delete": false, "Commit": true, "Revert": true, "Diff": false, "Log": true, "Blame": false}, enabled(docs), "directory")

		selectRow(dt, bTxt)
		require.NoError(t, dt.addToVCS())
		assert.Equal(t, "A  b.txt\n", git("status", "--porcelain", "b.txt"))
		assert.Equal(t, file, enabled(bTxt), "added")
		require.NoError(t, dt.commitToVCS("second"))
		assert.Equal(t, "second\n", git("log", "-1", "--format=%s"))
		assert.Empty(t, git("status", "--porcelain", "b.txt"))

		path := filepath.Join(root, "b.txt")
		require.NoError(t, os.WriteFile(path, []byte("changed\n"), 0o644))
		require.NoError(t, dt.revertFromVCS())
		got, err := os.ReadFile(path)
		require.NoError(t, err)
		assert.Equal(t, "b.txt\n", string(got))

		require.NoError(t, dt.diffVCS("", ""))
		require.NoError(t, dt.logVCS())
		require.NoError(t, dt.blameVCS())

		// each of the selected files
		selectRow(dt, aGo)
		dt.table.SelectIndex(dt.table.SliceIndex(bTxt))
		require.Len(t, dt.SelectedFiles(), 2)
		require.NoError(t, dt.deleteFromVCS())
		assert.Equal(t, "docs/readme.md\n", git("ls-files"))
		assert.FileExists(t, path, "only removed from the repository")

		selectRow(dt, docs)
		assert.Error(t, dt.commitToVCS("nothing to commit"))
	})
}

// TestBlameInfo tests removing the text of the lines from a blame report.
func TestBlameInfo(t *testing.T) {
	blame := "1a2b (Me 1) one\n1a2b (Me 2) \n3c4d (Me 3) two\n"
	assert.Equal(t, "1a2b (Me 1) \n1a2b (Me 2) \n3c4d (Me 3) \n", string(blameInfo([]byte(blame), []byte("one\n\ntwo\n"))))
}
