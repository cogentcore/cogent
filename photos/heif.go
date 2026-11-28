// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package photos

import (
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
)

// The rotation of HEIC (HEIF) files is in their container, in the irot
// property of their primary image, which apps use, as the Mac and Google
// Photos, instead of the orientation in their EXIF metadata, which phones
// also write, and which is read here. Rotating a HEIC file sets both,
// without decoding the image, so that it loses nothing: the irot
// property is changed in place, or added, with the offsets of the data of
// the file that follows it moved.

// heifBox is a box of a HEIF file: its type, and its start, the start of
// its content, after its header, and its end, in the file.
type heifBox struct {
	typ              string
	start, body, end int
}

// heifBoxes returns the boxes in the given part of the given data.
func heifBoxes(b []byte, start, end int) ([]heifBox, error) {
	var res []heifBox
	for i := start; i < end; {
		if i+8 > end {
			return nil, errors.New("heif: a truncated box")
		}
		size := int(binary.BigEndian.Uint32(b[i:]))
		typ := string(b[i+4 : i+8])
		body := i + 8
		switch size {
		case 0:
			size = end - i
		case 1:
			if i+16 > end {
				return nil, errors.New("heif: a truncated box")
			}
			size = int(binary.BigEndian.Uint64(b[i+8:]))
			body = i + 16
		}
		if size < body-i || i+size > end {
			return nil, fmt.Errorf("heif: the box %q has a bad size", typ)
		}
		res = append(res, heifBox{typ, i, body, i + size})
		i += size
	}
	return res, nil
}

// findBox returns the first box of the given type among the given ones.
func findBox(bs []heifBox, typ string) (heifBox, bool) {
	for _, bx := range bs {
		if bx.typ == typ {
			return bx, true
		}
	}
	return heifBox{}, false
}

// irotAngle returns the angle of the irot property, in quarter turns
// counterclockwise, for the given EXIF orientation, which must be a
// rotation, not a flip.
func irotAngle(o Orientations) (int, error) {
	switch o {
	case NoOrient, Rotated0:
		return 0, nil
	case Rotated180:
		return 2, nil
	case Rotated90L: // shown turned 90 degrees clockwise
		return 3, nil
	case Rotated90R:
		return 1, nil
	}
	return 0, fmt.Errorf("heif: the orientation %v is flipped", o)
}

// setHEIFRotation returns a copy of the given HEIF data with the rotation
// of its primary image set to the given EXIF orientation (see
// [irotAngle]), in its irot property, which is added if needed.
func setHEIFRotation(data []byte, orient Orientations) ([]byte, error) {
	angle, err := irotAngle(orient)
	if err != nil {
		return nil, err
	}
	top, err := heifBoxes(data, 0, len(data))
	if err != nil {
		return nil, err
	}
	meta, ok := findBox(top, "meta")
	if !ok {
		return nil, errors.New("heif: no meta box")
	}
	mb, err := heifBoxes(data, meta.body+4, meta.end) // a full box
	if err != nil {
		return nil, err
	}
	pitm, ok1 := findBox(mb, "pitm")
	iprp, ok2 := findBox(mb, "iprp")
	iloc, ok3 := findBox(mb, "iloc")
	if !ok1 || !ok2 || !ok3 {
		return nil, errors.New("heif: no primary item, properties, or locations")
	}
	var primary uint32
	if data[pitm.body] == 0 {
		primary = uint32(binary.BigEndian.Uint16(data[pitm.body+4:]))
	} else {
		primary = binary.BigEndian.Uint32(data[pitm.body+4:])
	}
	pb, err := heifBoxes(data, iprp.body, iprp.end)
	if err != nil {
		return nil, err
	}
	ipco, ok1 := findBox(pb, "ipco")
	ipma, ok2 := findBox(pb, "ipma")
	if !ok1 || !ok2 {
		return nil, errors.New("heif: no property boxes")
	}
	props, err := heifBoxes(data, ipco.body, ipco.end)
	if err != nil {
		return nil, err
	}

	// the associations of the primary item
	version := data[ipma.body]
	large := data[ipma.body+3]&1 != 0 // 2-byte associations
	p := ipma.body + 4
	n := int(binary.BigEndian.Uint32(data[p:]))
	p += 4
	assocEnd := -1 // the end of the associations of the primary item
	countAt := -1  // where their count is
	var indexes []int
	for range n {
		var id uint32
		if version < 1 {
			id = uint32(binary.BigEndian.Uint16(data[p:]))
			p += 2
		} else {
			id = binary.BigEndian.Uint32(data[p:])
			p += 4
		}
		cnt := int(data[p])
		cp := p
		p++
		var idx []int
		for range cnt {
			if large {
				idx = append(idx, int(binary.BigEndian.Uint16(data[p:])&0x7fff))
				p += 2
			} else {
				idx = append(idx, int(data[p]&0x7f))
				p++
			}
		}
		if id == primary {
			assocEnd, countAt, indexes = p, cp, idx
		}
		if p > ipma.end {
			return nil, errors.New("heif: a truncated ipma box")
		}
	}
	if assocEnd < 0 {
		return nil, errors.New("heif: no properties of the primary item")
	}
	for _, i := range indexes {
		if i >= 1 && i <= len(props) {
			switch props[i-1].typ {
			case "irot": // in place
				out := slices.Clone(data)
				out[props[i-1].body] = byte(angle)
				return out, nil
			case "imir":
				return nil, errors.New("heif: the image is mirrored")
			}
		}
	}
	if angle == 0 {
		return slices.Clone(data), nil
	}

	// a new irot property, at the end of ipco, associated with the primary
	// item, after its other properties
	index := len(props) + 1
	if (!large && index > 0x7f) || index > 0x7fff || data[countAt] == 0xff {
		return nil, errors.New("heif: too many properties")
	}
	irot := []byte{0, 0, 0, 9, 'i', 'r', 'o', 't', byte(angle)}
	assoc := []byte{0x80 | byte(index)} // essential
	if large {
		assoc = binary.BigEndian.AppendUint16(nil, 0x8000|uint16(index))
	}
	// the insertions, in the order of the file
	type insertion struct {
		at   int
		data []byte
	}
	ins := []insertion{{ipco.end, irot}, {assocEnd, assoc}}
	if assocEnd < ipco.end {
		ins[0], ins[1] = ins[1], ins[0]
	}
	delta := len(irot) + len(assoc)
	// shifted returns the new offset of the given offset in the file
	shifted := func(off int) int {
		res := off
		for _, in := range ins {
			if off >= in.at {
				res += len(in.data)
			}
		}
		return res
	}
	// the sizes of the boxes that contain them
	grow := func(out []byte, bx heifBox, by int) error {
		at := shifted(bx.start)
		if bx.body-bx.start == 16 {
			binary.BigEndian.PutUint64(out[at+8:], uint64(bx.end-bx.start+by))
			return nil
		}
		size := uint64(bx.end - bx.start + by)
		if size > 0xffffffff {
			return errors.New("heif: a box is too large")
		}
		binary.BigEndian.PutUint32(out[at:], uint32(size))
		return nil
	}
	out := make([]byte, 0, len(data)+delta)
	last := 0
	for _, in := range ins {
		out = append(out, data[last:in.at]...)
		out = append(out, in.data...)
		last = in.at
	}
	out = append(out, data[last:]...)
	out[shifted(countAt)]++
	for _, g := range []struct {
		bx heifBox
		by int
	}{{meta, delta}, {iprp, delta}, {ipco, len(irot)}, {ipma, len(assoc)}} {
		if err := grow(out, g.bx, g.by); err != nil {
			return nil, err
		}
	}
	if err := shiftLocations(out, shifted(iloc.body), shifted(iloc.end), meta.end, delta); err != nil {
		return nil, err
	}
	return out, nil
}

// shiftLocations adds the given delta to the offsets in the file in the
// iloc box with the given content, in the given data, of those at or after
// the given offset (the end of the meta box, before the insertions).
func shiftLocations(b []byte, start, end, after, delta int) error {
	if start+8 > end {
		return errors.New("heif: a truncated iloc box")
	}
	version := b[start]
	p := start + 4
	offsetSize := int(b[p] >> 4)
	lengthSize := int(b[p] & 0xf)
	baseSize := int(b[p+1] >> 4)
	indexSize := 0
	if version == 1 || version == 2 {
		indexSize = int(b[p+1] & 0xf)
	}
	p += 2
	var count int
	if version < 2 {
		count = int(binary.BigEndian.Uint16(b[p:]))
		p += 2
	} else {
		count = int(binary.BigEndian.Uint32(b[p:]))
		p += 4
	}
	read := func(at, size int) uint64 {
		var v uint64
		for i := range size {
			v = v<<8 | uint64(b[at+i])
		}
		return v
	}
	write := func(at, size int, v uint64) {
		for i := size - 1; i >= 0; i-- {
			b[at+i] = byte(v)
			v >>= 8
		}
	}
	for range count {
		if version < 2 {
			p += 2
		} else {
			p += 4
		}
		method := 0
		if version == 1 || version == 2 {
			method = int(binary.BigEndian.Uint16(b[p:]) & 0xf)
			p += 2
		}
		p += 2 // data reference index
		baseAt := p
		base := read(p, baseSize)
		p += baseSize
		extents := int(binary.BigEndian.Uint16(b[p:]))
		p += 2
		if p > end {
			return errors.New("heif: a truncated iloc box")
		}
		inFile := method == 0
		if inFile && baseSize > 0 && base >= uint64(after) {
			write(baseAt, baseSize, base+uint64(delta))
			inFile = false // the extents are relative to it
		}
		for range extents {
			p += indexSize
			if inFile && offsetSize > 0 {
				if off := read(p, offsetSize); base+off >= uint64(after) {
					write(p, offsetSize, off+uint64(delta))
				}
			}
			p += offsetSize + lengthSize
			if p > end {
				return errors.New("heif: a truncated iloc box")
			}
		}
	}
	return nil
}
