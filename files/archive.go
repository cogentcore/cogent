// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package main

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"cogentcore.org/core/base/translate"
	"cogentcore.org/core/core"
	"cogentcore.org/core/events"
	"cogentcore.org/core/icons"
)

// archiveWriter writes the files of an archive.
type archiveWriter interface {

	// add adds the file or directory of the given name, which ends with a
	// slash for a directory, with what it links to if it is a link, and
	// returns the writer for the contents of a regular file.
	add(name, link string, info fs.FileInfo) (io.Writer, error)

	// Close finishes the archive.
	Close() error
}

// archiveFormat is a format of the archives made of directories.
type archiveFormat struct {

	// ext is the extension of its files, without the dot, which is also
	// the name of the format in the menus.
	ext string

	// newWriter returns a writer of an archive to the given writer.
	newWriter func(w io.Writer) archiveWriter
}

// archiveFormats are the formats of the archives in the context menus.
var archiveFormats = []*archiveFormat{
	{"zip", func(w io.Writer) archiveWriter { return zipWriter{zip.NewWriter(w)} }},
	{"tar.gz", func(w io.Writer) archiveWriter {
		gz := gzip.NewWriter(w)
		return tarWriter{tar.NewWriter(gz), gz}
	}},
}

// zipWriter is the [archiveWriter] of zip files.
type zipWriter struct {
	*zip.Writer
}

func (zw zipWriter) add(name, link string, info fs.FileInfo) (io.Writer, error) {
	h, err := zip.FileInfoHeader(info) // with its mode and time
	if err != nil {
		return nil, err
	}
	h.Name = name
	if info.Mode().IsRegular() {
		h.Method = zip.Deflate
	}
	w, err := zw.CreateHeader(h)
	if err == nil && link != "" { // what it links to is its contents
		_, err = io.WriteString(w, link)
	}
	return w, err
}

// tarWriter is the [archiveWriter] of tar files compressed with gzip.
type tarWriter struct {
	*tar.Writer
	gz *gzip.Writer
}

func (tw tarWriter) add(name, link string, info fs.FileInfo) (io.Writer, error) {
	h, err := tar.FileInfoHeader(info, link)
	if err != nil {
		return nil, err
	}
	h.Name = name
	return tw.Writer, tw.WriteHeader(h)
}

func (tw tarWriter) Close() error {
	return errors.Join(tw.Writer.Close(), tw.gz.Close())
}

// archiveMenuItems adds the context menu items that make an archive of each
// of the given directories, in each of the [archiveFormats].
func (fl *Files) archiveMenuItems(m *core.Scene, dirs []string) {
	for _, af := range archiveFormats {
		tip := translate.Sprintf("Make a %s file of each of the selected directories, beside them", af.ext)
		if len(dirs) == 1 {
			tip = translate.Sprintf("Make a %s file of %s, beside it", af.ext, dirs[0])
		}
		core.NewButton(m).SetText(translate.Sprintf("Make %s", af.ext)).SetIcon(icons.FolderZip).
			SetTooltip(tip).
			OnClick(func(e events.Event) {
				fl.makeArchives(af, dirs)
			})
	}
}

// makeArchives makes an archive of each of the given directories, beside it
// (see [makeArchive]), in the background, as that can take a while, with
// messages when it starts and when it is done.
func (fl *Files) makeArchives(af *archiveFormat, dirs []string) {
	names := make([]string, len(dirs))
	for i, dir := range dirs {
		names[i] = filepath.Base(dir)
	}
	core.MessageSnackbar(fl, translate.Sprintf("Making a %s file of %s", af.ext, strings.Join(names, ", ")))
	go func() {
		var made []string
		var errs []error
		for _, dir := range dirs {
			path, err := makeArchive(af, dir)
			if err != nil {
				errs = append(errs, err)
				continue
			}
			made = append(made, filepath.Base(path))
		}
		if !fl.AsyncLockIfShown() {
			return
		}
		defer fl.AsyncUnlock()
		for _, dir := range dirs {
			fl.updateDir(filepath.Dir(dir))
		}
		if err := errors.Join(errs...); err != nil {
			core.ErrorSnackbar(fl, err, translate.Sprintf("Error making %s file", af.ext))
			return
		}
		core.MessageSnackbar(fl, translate.Sprintf("Made %s", strings.Join(made, ", ")))
	}()
}

// updateDir updates the files shown of the given directory, in the file
// tree and the current directory tab, for where it is not watched.
func (fl *Files) updateDir(dir string) {
	if dt := fl.CurrentDirTable(); dt != nil && dt.Dir == dir {
		dt.Update()
	}
	if fl.Tree == nil {
		return
	}
	if fn, ok := fl.Tree.FindFile(dir); ok && fn.IsDir() && !fn.Closed {
		fn.Update()
	}
}

// makeArchive makes an archive of the given directory, with all of its
// contents in a directory of its name, and returns its path: beside the
// directory, named by it, as docs.zip, or docs_1.zip, docs_2.zip, etc if
// that exists. It is removed if there is an error.
func makeArchive(af *archiveFormat, dir string) (path string, err error) {
	dir = filepath.Clean(dir)
	parent, name := filepath.Split(dir)
	if name == "" || name == "." || name == ".." {
		return "", fmt.Errorf("cannot make a %s file beside %s", af.ext, dir)
	}
	// opened only if it is new, so that nothing is ever overwritten
	var f *os.File
	for i := 0; ; i++ {
		path = filepath.Join(parent, name+"."+af.ext)
		if i > 0 {
			path = filepath.Join(parent, fmt.Sprintf("%s_%d.%s", name, i, af.ext))
		}
		f, err = os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err == nil {
			break
		}
		if !errors.Is(err, fs.ErrExist) {
			return "", err
		}
	}
	aw := af.newWriter(f)
	err = archiveDir(aw, dir, name)
	if err = errors.Join(err, aw.Close(), f.Close()); err != nil {
		return "", errors.Join(err, os.Remove(path))
	}
	return path, nil
}

// archiveDir adds the given directory to the given archive, with its
// contents in a directory of the given name. Symbolic links are kept as
// links, as those in app bundles, instead of the files that they link to,
// and files that are not regular, such as sockets, are skipped.
func archiveDir(aw archiveWriter, dir, name string) error {
	root, err := filepath.EvalSymlinks(dir) // the directory itself can be a link
	if err != nil {
		return err
	}
	return filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		link := ""
		switch {
		case d.Type()&fs.ModeSymlink != 0:
			link, err = os.Readlink(p)
			if err != nil {
				return err
			}
			link = filepath.ToSlash(link)
		case !d.IsDir() && !d.Type().IsRegular():
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		fname := filepath.ToSlash(filepath.Join(name, rel))
		if d.IsDir() {
			fname += "/"
		}
		w, err := aw.add(fname, link, info)
		if err != nil || !info.Mode().IsRegular() {
			return err
		}
		f, err := os.Open(p)
		if err != nil {
			return err
		}
		defer f.Close()
		// not more than its size in the archive, if it is being written
		_, err = io.Copy(w, io.LimitReader(f, info.Size()))
		return err
	})
}
