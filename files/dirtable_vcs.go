// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package main

import (
	"bytes"
	"path/filepath"
	"strings"

	"cogentcore.org/core/base/errors"
	"cogentcore.org/core/base/fileinfo"
	"cogentcore.org/core/base/fsx"
	"cogentcore.org/core/base/translate"
	"cogentcore.org/core/base/vcs"
	"cogentcore.org/core/core"
	"cogentcore.org/core/filetree"
	"cogentcore.org/core/icons"
	"cogentcore.org/core/styles"
	"cogentcore.org/core/text/text"
	"cogentcore.org/core/text/textcore"
	"cogentcore.org/core/tree"
)

// fileRepo returns the version control repository of the given file, which
// for a directory can be the one at the directory itself, or nil if none.
func fileRepo(fi *fileinfo.FileInfo) vcs.Repo {
	dir := fi.Path
	if !fi.IsDir() {
		dir = filepath.Dir(dir)
	}
	root, _ := vcs.DetectRepoRoot(dir)
	if root == "" {
		return nil
	}
	return errors.Log1(vcs.NewRepo("origin", root))
}

// vcsMenuItems adds the version control items for the selected files to the
// given context menu, as in that of the file tree, if they are in a
// repository. The status of the given file, the main selected one, is what
// enables them. That of a directory is not known, as its files can differ.
func (dt *DirTable) vcsMenuItems(m *core.Scene, fi *fileinfo.FileInfo) {
	repo := fileRepo(fi)
	if repo == nil {
		return
	}
	isDir := fi.IsDir()
	single := len(dt.SelectedFiles()) <= 1
	untracked := false
	if !isDir {
		status, _ := repo.Status(fi.Path)
		untracked = status == vcs.Untracked
	}
	add := func(fun any, label string, ic icons.Icon, enabled bool) *core.FuncButton {
		fb := core.NewFuncButton(m).SetFunc(fun)
		fb.SetText(strings.Replace(label, "VCS", repo.Type().String(), 1)).SetIcon(ic).SetEnabled(enabled)
		return fb
	}
	core.NewSeparator(m)
	add(dt.addToVCS, "Add to VCS", icons.Add, isDir || untracked)
	add(dt.deleteFromVCS, "Delete from VCS", icons.Delete, !isDir && !untracked)
	add(dt.commitToVCS, "Commit to VCS", icons.Star, single && !untracked)
	add(dt.revertFromVCS, "Revert from VCS", icons.Undo, !untracked).SetConfirm(true)
	core.NewSeparator(m)
	add(dt.diffVCS, "Diff VCS", icons.Difference, !isDir && !untracked)
	add(dt.logVCS, "Log VCS", icons.List, !untracked)
	add(dt.blameVCS, "Blame VCS", icons.CreditScore, !isDir && !untracked)
}

// selectedVCS calls the given function with each of the selected files and
// its repository, returning all of the errors.
func (dt *DirTable) selectedVCS(fun func(repo vcs.Repo, path string) error) error {
	var errs []error
	for _, fi := range dt.SelectedFiles() {
		repo := fileRepo(fi)
		if repo == nil {
			errs = append(errs, errors.New("file is not in a version control repository: "+fi.Path))
			continue
		}
		errs = append(errs, fun(repo, fi.Path))
	}
	return errors.Join(errs...)
}

// changeVCS is [DirTable.selectedVCS] for functions that change the files or
// their status, which updates the table, and the status in the file tree.
func (dt *DirTable) changeVCS(fun func(repo vcs.Repo, path string) error) error {
	roots := map[string]bool{}
	err := dt.selectedVCS(func(repo vcs.Repo, path string) error {
		roots[repo.LocalPath()] = true
		return fun(repo, path)
	})
	dt.Update()
	if fl, ok := ParentFiles(dt); ok {
		fl.updateTreeVCS(roots)
	}
	return err
}

// updateTreeVCS updates the status of the files in the file tree that are in
// the repositories at the given root directories. The tree has repositories
// of its own, with a cached status of their files.
func (fl *Files) updateTreeVCS(roots map[string]bool) {
	fl.Tree.WidgetWalkDown(func(cw core.Widget, cwb *core.WidgetBase) bool {
		fn := filetree.AsNode(cw)
		if fn == nil || fn.DirRepo == nil || !roots[fn.DirRepo.LocalPath()] {
			return tree.Continue
		}
		fn.DirRepo.Files(func(f vcs.Files) { // (in another goroutine)
			if fl.AsyncLockIfShown() {
				fn.Update()
				fl.AsyncUnlock()
			}
		})
		return tree.Continue
	})
}

// addToVCS adds the selected files to the version control system.
func (dt *DirTable) addToVCS() error { //types:add
	return dt.changeVCS(func(repo vcs.Repo, path string) error {
		return repo.Add(path)
	})
}

// deleteFromVCS removes the selected files from the version control system,
// keeping the files themselves.
func (dt *DirTable) deleteFromVCS() error { //types:add
	return dt.changeVCS(func(repo vcs.Repo, path string) error {
		return repo.DeleteRemote(path)
	})
}

// commitToVCS commits the changes of the selected file or directory to the
// version control system, with the given message.
func (dt *DirTable) commitToVCS(message string) error { //types:add
	return dt.changeVCS(func(repo vcs.Repo, path string) error {
		return repo.CommitFile(path, message)
	})
}

// revertFromVCS reverts the selected files to their last version in the
// version control system, losing any changes made since then.
func (dt *DirTable) revertFromVCS() error { //types:add
	return dt.changeVCS(func(repo vcs.Repo, path string) error {
		return repo.RevertFile(path)
	})
}

// diffVCS shows the diffs between two versions of the selected files, given
// by the revision specifiers. If empty, A is the current HEAD, and B is the
// current file. -1, -2 etc also work for prior revisions.
func (dt *DirTable) diffVCS(revA, revB string) error { //types:add
	return dt.selectedVCS(func(repo vcs.Repo, path string) error {
		_, err := textcore.DiffEditorDialogFromRevs(dt, repo, path, nil, revA, revB)
		return err
	})
}

// logVCS shows the version control log of the commits of the selected files.
func (dt *DirTable) logVCS() error { //types:add
	return dt.selectedVCS(func(repo vcs.Repo, path string) error {
		lg, err := repo.Log(path, "")
		if err != nil {
			return err
		}
		d := core.NewBody(translate.Sprintf("VCS Log: %s", fsx.DirAndFile(path)))
		filetree.NewVCSLog(d).SetRepo(repo).SetLog(lg).SetFile(path)
		d.RunWindowDialog(dt)
		return nil
	})
}

// blameVCS shows the revision and author of the last change of each line of
// the selected files, beside the line.
func (dt *DirTable) blameVCS() error { //types:add
	return dt.selectedVCS(func(repo vcs.Repo, path string) error {
		// (of the current file, as the blame is)
		file, err := repo.FileContents(path, "")
		if err != nil {
			return err
		}
		blame, err := repo.Blame(path)
		if err != nil {
			return err
		}
		d := core.NewBody(translate.Sprintf("VCS Blame: %s", fsx.DirAndFile(path)))
		te := textcore.NewTwinEditors(d)
		te.SetSplits(.3, .7)
		te.SetFiles(path, path)
		te.BufferA.SetText(blameInfo(blame, file))
		te.BufferB.SetText(file)
		te.Update() // makes the editors
		style := func(ed *textcore.Editor, chars float32) {
			ed.Styler(func(s *styles.Style) {
				s.Text.WhiteSpace = text.WhiteSpacePre
				s.Min.X.Ch(chars)
				s.Min.Y.Em(40)
			})
		}
		a, b := te.Editors()
		style(a, 30)
		style(b, 80)
		d.AddOKOnly().RunWindowDialog(dt)
		return nil
	})
}

// blameInfo returns the given blame report of a file without the text of its
// lines, which is at the end of each line of the report.
func blameInfo(blame, file []byte) []byte {
	infos := bytes.Split(blame, []byte("\n"))
	lines := bytes.Split(file, []byte("\n"))
	for i := range min(len(infos), len(lines)) {
		infos[i] = bytes.TrimSuffix(infos[i], lines[i])
	}
	return bytes.Join(infos, []byte("\n"))
}
