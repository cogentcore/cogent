// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build !js

package webgl

import (
	"encoding/binary"
	"math"

	"cogentcore.org/cogent/web/glsl"
	"github.com/oliverbestmann/webgpu/wgpu"
)

// Buffer is a buffer. Its data is kept here, for what WebGPU cannot do with
// that on the GPU, which gets what has changed when it is next used.
type Buffer struct {
	Handle
	data  []byte
	usage uint32

	// index is whether it is for indexes, which no others can be.
	index, bound bool

	// gpu is the buffer on the GPU, and lo to hi the bytes that it does
	// not have yet.
	gpu     *wgpu.Buffer
	gpuID   uint32
	lo, hi  int
	lastUse uint64

	// gen changes with the data, and converted has the buffers with it in
	// other formats.
	gen       uint64
	converted map[convertKey]*convertedBuffer

	ranges map[rangeKey]indexRange
}

// convertKey is how data is converted: attributes to floats or integers, or
// for typ 0 indexes to 16 bits.
type convertKey struct {
	typ                  uint32
	size, stride, offset int
	normalized, integer  bool
	divisor              int
}

type convertedBuffer struct {
	gpu     *wgpu.Buffer
	gen     uint64
	count   int
	lastUse uint64
}

type bufferRange struct {
	buf          *Buffer
	offset, size int // size is 0 for all
}

// attribPointer is an attribute of a vertex array.
type attribPointer struct {
	enabled             bool
	buf                 *Buffer
	size                int
	typ                 uint32
	normalized, integer bool
	stride, offset      int
	divisor             int
}

// constAttrib is the value of an attribute that has no array.
type constAttrib struct {
	scalar glsl.Scalar
	bits   [4]uint32
}

// VertexArray is a vertex array object.
type VertexArray struct {
	Handle
	attribs [maxAttribs]attribPointer
	index   *Buffer
	bound   bool
}

func (c *Context) newVertexArray() *VertexArray {
	v := &VertexArray{Handle: c.handle()}
	for i := range v.attribs {
		v.attribs[i].size, v.attribs[i].typ = 4, FLOAT
	}
	return v
}

// CreateVertexArray returns a new vertex array.
func (c *Context) CreateVertexArray() *VertexArray { return c.newVertexArray() }

// BindVertexArray binds a vertex array, or the default one.
func (c *Context) BindVertexArray(v *VertexArray) {
	if v == nil {
		v = c.defaultVAO
	}
	if v.deleted {
		c.fail(INVALID_OPERATION, "bindVertexArray: it is deleted")
		return
	}
	v.bound = true
	c.vao = v
}

// DeleteVertexArray deletes a vertex array.
func (c *Context) DeleteVertexArray(v *VertexArray) {
	if v == nil || v.deleted {
		return
	}
	v.deleted = true
	if c.vao == v {
		c.vao = c.defaultVAO
	}
}

// CreateBuffer returns a new buffer.
func (c *Context) CreateBuffer() *Buffer { return &Buffer{Handle: c.handle(), usage: STATIC_DRAW} }

// DeleteBuffer deletes a buffer.
func (c *Context) DeleteBuffer(b *Buffer) {
	if b == nil || b.deleted {
		return
	}
	b.deleted = true
	for t, o := range c.buffers {
		if o == b {
			delete(c.buffers, t)
		}
	}
	for i := range c.uniformBufs {
		if c.uniformBufs[i].buf == b {
			c.uniformBufs[i] = bufferRange{}
		}
	}
	if c.vao.index == b {
		c.vao.index = nil
	}
	for i := range c.vao.attribs {
		if c.vao.attribs[i].buf == b {
			c.vao.attribs[i].buf = nil
		}
	}
	// (other vertex arrays may use it still, for which it is made again)
	if b.gpu != nil {
		c.dead = append(c.dead, b.gpu)
		b.gpu = nil
	}
	for k, cb := range b.converted {
		c.dead = append(c.dead, cb.gpu)
		delete(b.converted, k)
	}
}

// BindBuffer binds a buffer to a target.
func (c *Context) BindBuffer(target uint32, b *Buffer) {
	switch target {
	case ARRAY_BUFFER, ELEMENT_ARRAY_BUFFER:
	case COPY_READ_BUFFER, COPY_WRITE_BUFFER, PIXEL_PACK_BUFFER, PIXEL_UNPACK_BUFFER, TRANSFORM_FEEDBACK_BUFFER, UNIFORM_BUFFER:
		if c.opts.Version == 2 {
			break
		}
		fallthrough
	default:
		c.fail(INVALID_ENUM, "bindBuffer: 0x%X", target)
		return
	}
	if b != nil {
		if b.deleted {
			c.fail(INVALID_OPERATION, "bindBuffer: the buffer is deleted")
			return
		}
		index := target == ELEMENT_ARRAY_BUFFER
		if copying := target == COPY_READ_BUFFER || target == COPY_WRITE_BUFFER; !copying {
			if b.bound && b.index != index {
				c.fail(INVALID_OPERATION, "bindBuffer: a buffer of indexes cannot have other data")
				return
			}
			b.bound, b.index = true, index
		}
	}
	if target == ELEMENT_ARRAY_BUFFER {
		c.vao.index = b
		return
	}
	c.buffers[target] = b
}

// BindBufferRange binds a part of a buffer to an indexed target, or all of
// it if size is 0.
func (c *Context) BindBufferRange(target uint32, index int, b *Buffer, offset, size int) {
	if target != UNIFORM_BUFFER {
		if target != TRANSFORM_FEEDBACK_BUFFER {
			c.fail(INVALID_ENUM, "bindBufferRange: 0x%X", target)
		}
		return
	}
	if index < 0 || index >= maxUniformBufs || offset < 0 || size < 0 || offset%int(c.limits.MinUniformBufferOffsetAlignment) != 0 {
		c.fail(INVALID_VALUE, "bindBufferRange: index %d, offset %d, size %d", index, offset, size)
		return
	}
	c.BindBuffer(target, b)
	if c.buffers[target] == b {
		c.uniformBufs[index] = bufferRange{b, offset, size}
	}
}

// bound returns the buffer that is bound to the target, or fails.
func (c *Context) bound(what string, target uint32) *Buffer {
	b := c.buffers[target]
	if target == ELEMENT_ARRAY_BUFFER {
		b = c.vao.index
	}
	if b == nil {
		c.fail(INVALID_OPERATION, "%s: no buffer is bound to 0x%X", what, target)
	}
	return b
}

// BoundBuffer returns the buffer that is bound to the target, or nil.
func (c *Context) BoundBuffer(target uint32) *Buffer {
	if target == ELEMENT_ARRAY_BUFFER {
		return c.vao.index
	}
	return c.buffers[target]
}

// BufferData sets the data of the buffer: a copy of the given data, or for
// nil zeros of the given size.
func (c *Context) BufferData(target uint32, data []byte, size int, usage uint32) {
	b := c.bound("bufferData", target)
	if b == nil {
		return
	}
	if data != nil {
		size = len(data)
	}
	if size < 0 {
		c.fail(INVALID_VALUE, "bufferData: size %d", size)
		return
	}
	if uint64(size) > min(c.limits.MaxBufferSize, 1<<30) {
		c.fail(OUT_OF_MEMORY, "bufferData: %d bytes", size)
		return
	}
	if cap(b.data) >= size && cap(b.data) <= 2*size+1024 {
		b.data = b.data[:size]
		if data == nil {
			clear(b.data)
		}
	} else {
		b.data = make([]byte, size)
	}
	copy(b.data, data)
	b.usage = usage
	b.gen++
	b.lo, b.hi = 0, size
}

// BufferSubData sets a part of the data of the buffer.
func (c *Context) BufferSubData(target uint32, offset int, data []byte) {
	b := c.bound("bufferSubData", target)
	if b == nil {
		return
	}
	if offset < 0 || offset+len(data) > len(b.data) {
		c.fail(INVALID_VALUE, "bufferSubData: %d bytes at %d of %d", len(data), offset, len(b.data))
		return
	}
	copy(b.data[offset:], data)
	b.changed(offset, offset+len(data))
}

// changed records that the given bytes have changed.
func (b *Buffer) changed(lo, hi int) {
	if lo >= hi {
		return
	}
	b.gen++
	if b.lo >= b.hi {
		b.lo, b.hi = lo, hi
		return
	}
	b.lo, b.hi = min(b.lo, lo), max(b.hi, hi)
}

// CopyBufferSubData copies data between buffers.
func (c *Context) CopyBufferSubData(read, write uint32, from, to, size int) {
	r, w := c.bound("copyBufferSubData", read), c.bound("copyBufferSubData", write)
	if r == nil || w == nil {
		return
	}
	if from < 0 || to < 0 || size < 0 || from+size > len(r.data) || to+size > len(w.data) {
		c.fail(INVALID_VALUE, "copyBufferSubData: %d bytes from %d to %d", size, from, to)
		return
	}
	copy(w.data[to:to+size], r.data[from:])
	w.changed(to, to+size)
}

// GetBufferSubData copies data of the buffer to dst.
func (c *Context) GetBufferSubData(target uint32, offset int, dst []byte) {
	b := c.bound("getBufferSubData", target)
	if b == nil {
		return
	}
	if offset < 0 || offset+len(dst) > len(b.data) {
		c.fail(INVALID_VALUE, "getBufferSubData: %d bytes at %d of %d", len(dst), offset, len(b.data))
		return
	}
	copy(dst, b.data[offset:])
}

// BufferParameter returns a parameter of the buffer.
func (c *Context) BufferParameter(target, p uint32) any {
	b := c.bound("getBufferParameter", target)
	if b == nil {
		return nil
	}
	switch p {
	case BUFFER_SIZE:
		return len(b.data)
	case BUFFER_USAGE:
		return b.usage
	}
	c.fail(INVALID_ENUM, "getBufferParameter: 0x%X", p)
	return nil
}

const bufferUsage = wgpu.BufferUsageCopyDst | wgpu.BufferUsageVertex | wgpu.BufferUsageIndex | wgpu.BufferUsageUniform

// sync gives the GPU what has changed of the data, for drawing with it,
// returning whether it has it.
func (c *Context) sync(b *Buffer) bool {
	if b.lo >= b.hi && b.gpu != nil {
		b.lastUse = c.batch
		return true
	}
	// (with some more for attributes of 3 values that are read as 4)
	size := uint64((len(b.data)+3)&^3 + 16)
	if b.gpu != nil && b.lastUse == c.batch {
		// What is recorded needs the data that it had: this is another
		// buffer then, unless it is large.
		const small = 1 << 18
		if size <= small || (b.lo == 0 && b.hi == len(b.data)) {
			c.dead = append(c.dead, b.gpu)
			b.gpu = nil
		} else {
			c.Flush()
		}
	}
	if b.gpu != nil && b.gpu.GetSize() != size {
		c.dead = append(c.dead, b.gpu)
		b.gpu = nil
	}
	ok := c.do("buffer", func() (err error) {
		if b.gpu == nil {
			b.gpu, err = c.dev.TryCreateBuffer(&wgpu.BufferDescriptor{Size: size, Usage: bufferUsage})
			if err != nil {
				b.gpu = nil
				return err
			}
			c.allocated(int(size))
			c.ids++
			b.gpuID = c.ids
			b.lo, b.hi = 0, len(b.data)
		}
		return c.write(b.gpu, b.data, b.lo, b.hi)
	})
	if ok {
		b.lo, b.hi = 0, 0
	}
	b.lastUse = c.batch
	return ok
}

// write writes the given bytes of data to the buffer of it, as WebGPU does
// in units of 4 bytes.
func (c *Context) write(gpu *wgpu.Buffer, data []byte, lo, hi int) error {
	lo &^= 3
	if hi = (hi + 3) &^ 3; hi <= len(data) {
		return c.queue.TryWriteBuffer(gpu, uint64(lo), data[lo:hi])
	}
	hi = len(data) &^ 3
	if lo < hi {
		if err := c.queue.TryWriteBuffer(gpu, uint64(lo), data[lo:hi]); err != nil {
			return err
		}
	}
	var last [4]byte
	copy(last[:], data[hi:])
	return c.queue.TryWriteBuffer(gpu, uint64(hi), last[:])
}

// convert returns a buffer with the data in another format, for at least
// the given count of elements, making it if there is none for the current
// data.
func (c *Context) convert(b *Buffer, k convertKey, count int) *wgpu.Buffer {
	cb := b.converted[k]
	if cb != nil && cb.gen == b.gen && cb.count >= count {
		cb.lastUse = c.batch
		return cb.gpu
	}
	var out []byte
	if k.typ == 0 {
		out = make([]byte, len(b.data)*2)
		for i, v := range b.data {
			n := uint16(v)
			if v == 0xFF && c.opts.Version == 2 {
				n = 0xFFFF // (which starts a new strip)
			}
			binary.LittleEndian.PutUint16(out[2*i:], n)
		}
	} else {
		out = convertAttrib(b.data, k, count)
	}
	for len(out)%4 != 0 || len(out) == 0 {
		out = append(out, 0)
	}
	if cb != nil {
		c.dead = append(c.dead, cb.gpu)
	}
	cb = &convertedBuffer{gen: b.gen, count: count, lastUse: c.batch}
	if !c.do("buffer", func() (err error) {
		cb.gpu, err = c.dev.TryCreateBuffer(&wgpu.BufferDescriptor{Size: uint64(len(out)), Usage: bufferUsage})
		if err != nil {
			return err
		}
		return c.queue.TryWriteBuffer(cb.gpu, 0, out)
	}) {
		return nil
	}
	if b.converted == nil {
		b.converted = map[convertKey]*convertedBuffer{}
	}
	b.converted[k] = cb
	return cb.gpu
}

// convertAttrib returns 4 floats or integers for each element of an
// attribute, or for each instance with a divisor.
func convertAttrib(data []byte, k convertKey, count int) []byte {
	out := make([]byte, count*16)
	read, bytes := reader(k.typ, k.normalized)
	for i := range count {
		at := k.offset + i/max(k.divisor, 1)*k.stride
		var v [4]float64
		v[3] = 1
		switch k.typ {
		case INT_2_10_10_10_REV, UNSIGNED_INT_2_10_10_10_REV:
			if at+4 <= len(data) {
				v = unpack2101010(binary.LittleEndian.Uint32(data[at:]), k.typ == INT_2_10_10_10_REV, k.normalized)
			}
		default:
			for j := range k.size {
				if p := at + j*bytes; p+bytes <= len(data) {
					v[j] = read(data[p:])
				}
			}
		}
		for j, f := range v {
			bits := math.Float32bits(float32(f))
			if k.integer {
				bits = uint32(int64(f))
			}
			binary.LittleEndian.PutUint32(out[i*16+j*4:], bits)
		}
	}
	return out
}

func unpack2101010(v uint32, signed, normalized bool) (out [4]float64) {
	for i := range out {
		bits := 10
		if i == 3 {
			bits = 2
		}
		n := v >> (10 * i) & (1<<bits - 1)
		if signed {
			s := int32(n<<(32-bits)) >> (32 - bits)
			out[i] = float64(s)
			if normalized {
				out[i] = max(out[i]/float64(int(1)<<(bits-1)-1), -1)
			}
			continue
		}
		out[i] = float64(n)
		if normalized {
			out[i] /= float64(int(1)<<bits - 1)
		}
	}
	return
}

// typeSize returns the size of a value of the given type of attributes, or
// 0 for others.
func typeSize(typ uint32) int {
	switch typ {
	case BYTE, UNSIGNED_BYTE:
		return 1
	case SHORT, UNSIGNED_SHORT, HALF_FLOAT, HALF_FLOAT_OES:
		return 2
	case INT, UNSIGNED_INT, FLOAT, INT_2_10_10_10_REV, UNSIGNED_INT_2_10_10_10_REV:
		return 4
	}
	return 0
}

// EnableAttrib sets whether an attribute has an array.
func (c *Context) EnableAttrib(i int, on bool) {
	if c.checkAttrib("vertexAttribArray", i) {
		c.vao.attribs[i].enabled = on
	}
}

func (c *Context) checkAttrib(what string, i int) bool {
	if i < 0 || i >= maxAttribs {
		c.fail(INVALID_VALUE, "%s: attribute %d", what, i)
		return false
	}
	return true
}

// AttribPointer sets the array of an attribute to the buffer that is bound.
func (c *Context) AttribPointer(i, size int, typ uint32, normalized, integer bool, stride, offset int) {
	const what = "vertexAttribPointer"
	if !c.checkAttrib(what, i) {
		return
	}
	packed := typ == INT_2_10_10_10_REV || typ == UNSIGNED_INT_2_10_10_10_REV
	n := typeSize(typ)
	b := c.buffers[ARRAY_BUFFER]
	switch {
	case n == 0 || (integer && (typ == FLOAT || typ == HALF_FLOAT || packed)):
		c.fail(INVALID_ENUM, "%s: type 0x%X", what, typ)
		return
	case size < 1 || size > 4 || stride < 0 || stride > 255 || offset < 0:
		c.fail(INVALID_VALUE, "%s: size %d, stride %d, offset %d", what, size, stride, offset)
		return
	case (packed && size != 4) || stride%n != 0 || offset%n != 0 || (b == nil && offset != 0):
		c.fail(INVALID_OPERATION, "%s: stride %d and offset %d for values of %d bytes, or no buffer", what, stride, offset, n)
		return
	}
	p := &c.vao.attribs[i]
	p.buf, p.size, p.typ, p.normalized, p.integer, p.stride, p.offset = b, size, typ, normalized, integer, stride, offset
}

// AttribDivisor sets the number of instances for each value of an attribute.
func (c *Context) AttribDivisor(i, divisor int) {
	if c.checkAttrib("vertexAttribDivisor", i) {
		c.vao.attribs[i].divisor = divisor
	}
}

// SetAttrib sets the value of an attribute that has no array: the bits of
// its values, which are of the given type.
func (c *Context) SetAttrib(i int, scalar glsl.Scalar, bits [4]uint32) {
	if c.checkAttrib("vertexAttrib", i) {
		c.attribs[i] = constAttrib{scalar, bits}
	}
}

// AttribParameter returns a parameter of an attribute.
func (c *Context) AttribParameter(i int, p uint32) any {
	if !c.checkAttrib("getVertexAttrib", i) {
		return nil
	}
	a := &c.vao.attribs[i]
	switch p {
	case VERTEX_ATTRIB_ARRAY_BUFFER_BINDING:
		return a.buf
	case VERTEX_ATTRIB_ARRAY_ENABLED:
		return a.enabled
	case VERTEX_ATTRIB_ARRAY_SIZE:
		return a.size
	case VERTEX_ATTRIB_ARRAY_STRIDE:
		return a.stride
	case VERTEX_ATTRIB_ARRAY_TYPE:
		return a.typ
	case VERTEX_ATTRIB_ARRAY_NORMALIZED:
		return a.normalized
	case VERTEX_ATTRIB_ARRAY_INTEGER:
		return a.integer
	case VERTEX_ATTRIB_ARRAY_DIVISOR:
		return a.divisor
	case VERTEX_ATTRIB_ARRAY_POINTER:
		return a.offset
	case CURRENT_VERTEX_ATTRIB:
		switch v := c.attribs[i]; v.scalar {
		case glsl.Int:
			return []int32{int32(v.bits[0]), int32(v.bits[1]), int32(v.bits[2]), int32(v.bits[3])}
		case glsl.Uint:
			return v.bits[:]
		default:
			fs := make([]float32, 4)
			for j, b := range v.bits {
				fs[j] = math.Float32frombits(b)
			}
			return fs
		}
	}
	c.fail(INVALID_ENUM, "getVertexAttrib: 0x%X", p)
	return nil
}

// vertexFormat returns the format of WebGPU for an attribute with values
// for the given number of components in the shader, or 0 if there is none.
func vertexFormat(a *attribPointer, rows int) wgpu.VertexFormat {
	size := a.size
	small := typeSize(a.typ) < 4
	if size == 3 && small {
		if rows > 3 {
			return 0 // (the 4th is 1)
		}
		size = 4
	}
	i := size - 1
	if small {
		i = map[int]int{1: 0, 2: 1, 4: 2}[size]
	}
	pick := func(fs ...wgpu.VertexFormat) wgpu.VertexFormat { return fs[i] }
	switch a.typ {
	case FLOAT:
		return pick(wgpu.VertexFormatFloat32, wgpu.VertexFormatFloat32x2, wgpu.VertexFormatFloat32x3, wgpu.VertexFormatFloat32x4)
	case HALF_FLOAT, HALF_FLOAT_OES:
		return pick(wgpu.VertexFormatFloat16, wgpu.VertexFormatFloat16x2, wgpu.VertexFormatFloat16x4)
	case UNSIGNED_INT_2_10_10_10_REV:
		if a.normalized {
			return wgpu.VertexFormatUnorm10_10_10_2
		}
	}
	switch {
	case a.integer:
		switch a.typ {
		case BYTE:
			return pick(wgpu.VertexFormatSint8, wgpu.VertexFormatSint8x2, wgpu.VertexFormatSint8x4)
		case UNSIGNED_BYTE:
			return pick(wgpu.VertexFormatUint8, wgpu.VertexFormatUint8x2, wgpu.VertexFormatUint8x4)
		case SHORT:
			return pick(wgpu.VertexFormatSint16, wgpu.VertexFormatSint16x2, wgpu.VertexFormatSint16x4)
		case UNSIGNED_SHORT:
			return pick(wgpu.VertexFormatUint16, wgpu.VertexFormatUint16x2, wgpu.VertexFormatUint16x4)
		case INT:
			return pick(wgpu.VertexFormatSint32, wgpu.VertexFormatSint32x2, wgpu.VertexFormatSint32x3, wgpu.VertexFormatSint32x4)
		case UNSIGNED_INT:
			return pick(wgpu.VertexFormatUint32, wgpu.VertexFormatUint32x2, wgpu.VertexFormatUint32x3, wgpu.VertexFormatUint32x4)
		}
	case a.normalized:
		switch a.typ {
		case BYTE:
			return pick(wgpu.VertexFormatSnorm8, wgpu.VertexFormatSnorm8x2, wgpu.VertexFormatSnorm8x4)
		case UNSIGNED_BYTE:
			return pick(wgpu.VertexFormatUnorm8, wgpu.VertexFormatUnorm8x2, wgpu.VertexFormatUnorm8x4)
		case SHORT:
			return pick(wgpu.VertexFormatSnorm16, wgpu.VertexFormatSnorm16x2, wgpu.VertexFormatSnorm16x4)
		case UNSIGNED_SHORT:
			return pick(wgpu.VertexFormatUnorm16, wgpu.VertexFormatUnorm16x2, wgpu.VertexFormatUnorm16x4)
		}
	}
	return 0
}

// BufferBytes returns the data of a buffer from an offset, or fails,
// returning nil.
func (c *Context) BufferBytes(b *Buffer, offset int) []byte {
	if offset < 0 || offset > len(b.data) {
		c.fail(INVALID_OPERATION, "the offset %d is not in the buffer", offset)
		return nil
	}
	return b.data[offset:len(b.data):len(b.data)]
}

// ReadPixelsBuffer copies pixels of the framebuffer to a buffer.
func (c *Context) ReadPixelsBuffer(x, y, w, h int, format, typ uint32, b *Buffer, offset int) {
	if dst := c.BufferBytes(b, offset); dst != nil {
		c.ReadPixels(x, y, w, h, format, typ, dst)
		b.changed(offset, len(b.data))
	}
}
