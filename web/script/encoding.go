// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package script

import (
	"bytes"
	"strings"
	"unicode/utf8"

	"github.com/dop251/goja"
	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/htmlindex"
	"golang.org/x/text/encoding/unicode"
	"golang.org/x/text/transform"
)

// encodingOf returns the encoding with the given label, and its name, as
// for TextDecoder, or "" if there is none.
func encodingOf(label string) (encoding.Encoding, string) {
	label = strings.Trim(label, "\t\n\f\r ")
	for i := range len(label) {
		if label[i] <= ' ' || label[i] >= 0x7F {
			return nil, "" // (htmlindex ignores other spaces, and the case of others)
		}
	}
	enc, err := htmlindex.Get(label)
	if err != nil {
		return nil, ""
	}
	name, err := htmlindex.Name(enc)
	if err != nil || name == "replacement" {
		return nil, ""
	}
	switch name {
	case "utf-8":
		enc = unicode.UTF8
	case "utf-16le":
		enc = unicode.UTF16(unicode.LittleEndian, unicode.IgnoreBOM)
	case "utf-16be":
		enc = unicode.UTF16(unicode.BigEndian, unicode.IgnoreBOM)
	}
	return enc, name
}

// textDecoder decodes the text of a TextDecoder, in parts.
type textDecoder struct {
	name             string
	fatal, ignoreBOM bool
	dec              transform.Transformer

	// rest has the bytes at the end of the last part that are of a
	// character that goes on in the next one.
	rest []byte

	// started is whether there has been any text (for the byte order mark).
	started bool
}

// decode returns the text of the next bytes, which are the last ones
// unless stream, and false if they are not valid, if fatal.
func (d *textDecoder) decode(b []byte, stream bool) (string, bool) {
	if len(d.rest) > 0 {
		b = append(d.rest, b...)
		d.rest = nil
	}
	if d.fatal && strings.HasPrefix(d.name, "utf-") && !d.valid(b, stream) {
		return "", false
	}
	in := b
	var out bytes.Buffer
	if d.name == "utf-8" {
		d.rest = decodeUTF8(&out, b, stream)
	} else {
		buf := make([]byte, 4096)
		for {
			nd, ns, err := d.dec.Transform(buf, b, !stream)
			out.Write(buf[:nd])
			b = b[ns:]
			if err == transform.ErrShortSrc {
				d.rest = append([]byte(nil), b...)
			}
			if err != transform.ErrShortDst {
				break
			}
		}
	}
	s := out.String()
	if strings.HasPrefix(d.name, "iso-8859-") || strings.HasPrefix(d.name, "windows-") {
		s = c1Controls(s, in)
	}
	if d.fatal && !strings.HasPrefix(d.name, "utf-") && strings.Contains(s, "\uFFFD") {
		return "", false
	}
	if !d.started && s != "" {
		d.started = true
		if !d.ignoreBOM && strings.HasPrefix(d.name, "utf-") {
			s = strings.TrimPrefix(s, "\uFEFF")
		}
	}
	return s, true
}

// decodeUTF8 writes the given bytes as UTF-8, with the replacement character
// for each part of a character that is not valid. It returns the bytes of a
// character that is not whole at their end, if stream.
func decodeUTF8(out *bytes.Buffer, b []byte, stream bool) []byte {
	if utf8.Valid(b) {
		out.Write(b)
		return nil
	}
	for len(b) > 0 {
		r, n := utf8.DecodeRune(b)
		if r != utf8.RuneError || n > 1 {
			out.Write(b[:n])
			b = b[n:]
			continue
		}
		// the bytes that could start a character are one replacement
		n = 1
		for n < len(b) && n < utf8.UTFMax && !utf8.FullRune(b[:n]) {
			n++
		}
		whole := utf8.FullRune(b[:n])
		if !whole && stream {
			return append([]byte(nil), b...)
		}
		if whole && n > 1 {
			n-- // (without the one that is not of it)
		}
		out.WriteString("\uFFFD")
		b = b[n:]
	}
	return nil
}

// c1Controls returns the given text, decoded from the given bytes in an
// encoding with one for each character, with those from 0x80 to 0x9F that
// the encoding does not have as the control characters with their values.
func c1Controls(s string, b []byte) string {
	if !strings.Contains(s, "\uFFFD") {
		return s
	}
	rs := []rune(s)
	if len(rs) != len(b) {
		return s
	}
	for i, r := range rs {
		if r == '\uFFFD' && b[i] >= 0x80 && b[i] <= 0x9F {
			rs[i] = rune(b[i])
		}
	}
	return string(rs)
}

// valid returns whether the given bytes are valid UTF-8 or UTF-16, other
// than a character that is not whole at their end, if stream.
func (d *textDecoder) valid(b []byte, stream bool) bool {
	if d.name == "utf-8" {
		for len(b) > 0 {
			r, n := utf8.DecodeRune(b)
			if r == utf8.RuneError && n <= 1 {
				return stream && !utf8.FullRune(b)
			}
			b = b[n:]
		}
		return true
	}
	if len(b)%2 == 1 && !stream {
		return false
	}
	high := false // the last unit is that of the start of a pair
	for i := 0; i+1 < len(b); i += 2 {
		c := b[i]
		if d.name == "utf-16le" {
			c = b[i+1]
		}
		low := c >= 0xDC && c <= 0xDF
		if low != high {
			return false
		}
		high = c >= 0xD8 && c <= 0xDB
	}
	return !high || stream
}

// setEncodingFuncs defines the Go functions of __dom for the encodings of
// text, with the given function.
func (e *Engine) setEncodingFuncs(set func(name string, f func(call goja.FunctionCall) goja.Value)) {
	set("encodingName", func(call goja.FunctionCall) goja.Value {
		_, name := encodingOf(call.Argument(0).String())
		return e.vm.ToValue(name)
	})
	// newDecoder returns a function that decodes the next bytes of a text
	// in the given encoding (see textDecoder), or null if not valid.
	set("newDecoder", func(call goja.FunctionCall) goja.Value {
		enc, name := encodingOf(call.Argument(0).String())
		if enc == nil {
			return goja.Null()
		}
		d := &textDecoder{name: name, fatal: call.Argument(1).ToBoolean(), ignoreBOM: call.Argument(2).ToBoolean(), dec: enc.NewDecoder().Transformer}
		return e.vm.ToValue(func(call goja.FunctionCall) goja.Value {
			s, ok := d.decode(bytesOf(call.Argument(0)), call.Argument(1).ToBoolean())
			if !ok {
				return goja.Null()
			}
			return e.vm.ToValue(s)
		})
	})
	set("percentDecode", func(call goja.FunctionCall) goja.Value {
		s, _, err := transform.String(unicode.UTF8.NewDecoder(), percentDecode(call.Argument(0).String()))
		if err != nil {
			s = strings.ToValidUTF8(s, "\uFFFD")
		}
		return e.vm.ToValue(s)
	})
}
