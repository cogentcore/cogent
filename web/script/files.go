// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package script

import (
	"bytes"
	"io"
	"log/slog"
	"mime"
	"mime/multipart"
	"strings"
	"time"

	"github.com/dop251/goja"
	"golang.org/x/net/html"
)

// userActivation is how long after an event of the user the scripts can
// open a dialog for files (as in browsers).
const userActivation = 5 * time.Second

// File is a file that the user has chosen in an input element, for the
// scripts of the page, which only get its name, not its path.
type File struct {
	Name     string
	Type     string // the media type
	Modified time.Time
	Data     []byte
}

// SetFiles sets the files of the given input element of type file to those
// that the user has chosen (in a task), and fires its events.
func (e *Engine) SetFiles(n *html.Node, files []File) {
	e.Post(func() {
		vm := e.vm
		var fs []any
		for _, f := range files {
			fs = append(fs, vm.NewArray(f.Name, f.Type, f.Modified.UnixMilli(), vm.NewArrayBuffer(f.Data)))
		}
		e.callPrelude("setFiles", e.nodes.id(n), vm.NewArray(fs...))
	})
}

// userEvent records that the user has done something, for an event of the
// given type (in a task): see [userActivation].
func (e *Engine) userEvent(typ string) {
	switch typ {
	case "click", "dblclick", "mousedown", "mouseup", "pointerdown", "pointerup", "keydown", "keyup", "change":
		e.userAt = time.Now()
	}
}

// defineFiles defines the functions of files for the prelude:
//
//   - chooseFiles(id) opens a dialog for the files of the input element of
//     the given id, if the user has just done something.
//   - parseMultipart(data, type) returns the parts of the given data of the
//     given multipart/form-data content type, as arrays of the name, the
//     name of the file (or null), its type, and the data (an ArrayBuffer),
//     or null if it is not valid.
func (e *Engine) defineFiles(set func(name string, f func(call goja.FunctionCall) goja.Value)) {
	set("chooseFiles", func(call goja.FunctionCall) goja.Value {
		n := e.nodes.node(int(call.Argument(0).ToInteger()))
		if n == nil || e.opts.ChooseFiles == nil {
			return goja.Undefined()
		}
		if time.Since(e.userAt) > userActivation {
			e.logf(slog.LevelWarn, "a dialog for files can only be opened when the user does something")
			return goja.Undefined()
		}
		go e.opts.ChooseFiles(n) // after the task
		return goja.Undefined()
	})
	set("parseMultipart", func(call goja.FunctionCall) goja.Value {
		parts, err := parseMultipart(bytesOf(call.Argument(0)), call.Argument(1).String())
		if err != nil {
			return goja.Null()
		}
		vm := e.vm
		var ps []any
		for _, p := range parts {
			var file any = goja.Null()
			if p.file {
				file = p.Name
			}
			ps = append(ps, vm.NewArray(p.name, file, p.Type, vm.NewArrayBuffer(p.Data)))
		}
		return vm.NewArray(ps...)
	})
}

// formPart is a part of the data of a form: the value of the given name,
// which is that of a [File] if file.
type formPart struct {
	File
	name string
	file bool
}

// formUnescaper undoes the escaping of the names in the data of forms.
var formUnescaper = strings.NewReplacer("%0D", "\r", "%0A", "\n", "%22", `"`)

// parseMultipart returns the parts of the given data of a form, of the
// given multipart/form-data content type.
func parseMultipart(data []byte, contentType string) ([]formPart, error) {
	_, params, err := mime.ParseMediaType(contentType)
	if err != nil {
		return nil, err
	}
	r := multipart.NewReader(bytes.NewReader(data), params["boundary"])
	var parts []formPart
	for {
		p, err := r.NextRawPart()
		if err == io.EOF {
			return parts, nil
		}
		if err != nil {
			return nil, err
		}
		_, disp, err := mime.ParseMediaType(p.Header.Get("Content-Disposition"))
		if err != nil {
			return nil, err
		}
		fp := formPart{name: formUnescaper.Replace(disp["name"])}
		fp.Name, fp.file = disp["filename"]
		fp.Name = formUnescaper.Replace(fp.Name)
		fp.Type = p.Header.Get("Content-Type")
		if fp.file && fp.Type == "" {
			fp.Type = "text/plain"
		}
		if fp.Data, err = io.ReadAll(p); err != nil {
			return nil, err
		}
		parts = append(parts, fp)
	}
}
