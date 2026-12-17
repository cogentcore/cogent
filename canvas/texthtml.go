// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package canvas

import (
	"html"
	"maps"
	"strconv"
	"strings"

	"cogentcore.org/core/base/reflectx"
	"cogentcore.org/core/math32"
	"cogentcore.org/core/svg"
)

// The text of a text element is edited as lines of HTML, with <b>, <i> and
// <u> for the runs of its lines that are bold, italic or underlined, which
// SVG does not have: a text of one line in one style has its text in
// itself, and any other has its spans (tspans), one at the start of each
// line, as Inkscape writes them, with a span after it for each run in
// another style, which follows it. Its lines are spaced by its line
// height, from its first line, at the same x (that of its text-anchor).
// A text that does not fit this (spans in other styles, or lines that are
// not spaced evenly) is split into texts that do, as it is selected.

// textTagKeys are the style properties of the spans of a text that its
// HTML has, as <b>, <i> and <u>.
var textTagKeys = []string{"font-weight", "font-style", "text-decoration"}

// textRun is a run of text in one style, of a line of a text.
type textRun struct {
	text                    string
	bold, italic, underline bool

	// shift is the baseline shift of a run that is superscript ("super",
	// <sup>) or subscript ("sub", <sub>), as a span (with a smaller size).
	shift string
}

// sameStyle returns whether the run has the same style as the given one.
func (r *textRun) sameStyle(o *textRun) bool {
	return r.bold == o.bold && r.italic == o.italic && r.underline == o.underline && r.shift == o.shift
}

// scriptSize is the font size of the superscript and subscript runs of
// a text, as Inkscape makes them.
const scriptSize = "65%"

// isRelativeSize returns whether the given font size is relative to that of
// the parent, which a span that is superscript or subscript has.
func isRelativeSize(v any) bool {
	s := propString(v)
	return strings.HasSuffix(s, "%") || strings.HasSuffix(s, "em")
}

// scriptShift returns the baseline shift of the given span, as it is in
// HTML (<sup> or <sub>), if it is.
func scriptShift(sp *svg.Text) string {
	switch s := propString(sp.Properties["baseline-shift"]); s {
	case "super", "sub":
		return s
	}
	return ""
}

// hasTag returns whether the given tag key is on for the run.
func (r *textRun) hasTag(key string) bool {
	switch key {
	case "font-weight":
		return r.bold
	case "font-style":
		return r.italic
	}
	return r.underline
}

// tagValue returns the value of the given tag key that turns it on.
func tagValue(key string) string {
	switch key {
	case "font-weight":
		return "bold"
	case "font-style":
		return "italic"
	}
	return "underline"
}

// tagOn returns whether the given value of the given tag key turns it on,
// and whether it is one that HTML has (as bold or not).
func tagOn(key, value string) (on, ok bool) {
	switch key {
	case "font-weight":
		switch value {
		case "bold", "700":
			return true, true
		case "normal", "400":
			return false, true
		}
	case "font-style":
		switch value {
		case "italic", "oblique":
			return true, true
		case "normal":
			return false, true
		}
	case "text-decoration":
		switch value {
		case "underline":
			return true, true
		case "none":
			return false, true
		}
	}
	return false, false
}

// propString returns the given property value as a string.
func propString(v any) string {
	return reflectx.ToString(v)
}

// textSpans returns the spans (tspans) of the given parent text.
func textSpans(txt *svg.Text) []*svg.Text {
	var sps []*svg.Text
	for _, k := range txt.Children {
		if kt, ok := k.(*svg.Text); ok {
			sps = append(sps, kt)
		}
	}
	return sps
}

// isBlank returns whether the given span has no text to show.
func isBlank(sp *svg.Text) bool {
	return strings.TrimSpace(sp.Text) == ""
}

// textLines returns the spans of the given parent text by line, each
// starting with the span that has a position (x or y) of its own, and the
// start of each line: that of its first span, or of the text for a first
// line that has none. The blank spans at the end of a line are not in it.
func textLines(txt *svg.Text) (lines [][]*svg.Text, starts []math32.Vector2) {
	for _, sp := range textSpans(txt) {
		pos, hasX, hasY := sp.AbsPos()
		if hasX || hasY || len(lines) == 0 {
			if !hasX && !hasY {
				pos = txt.Pos
			} else if !hasX || !hasY {
				pos = sp.Pos // laid out
			}
			if len(lines) > 0 || !isBlank(sp) || hasX || hasY {
				lines = append(lines, nil)
				starts = append(starts, pos)
			} else {
				continue // leading white space, before the first line
			}
		}
		li := len(lines) - 1
		lines[li] = append(lines[li], sp)
	}
	for li, ln := range lines {
		for len(ln) > 1 && isBlank(ln[len(ln)-1]) {
			ln = ln[:len(ln)-1]
		}
		lines[li] = ln
	}
	return
}

// spanFits returns whether the given span (with the given style
// properties of its own) fits in the HTML of its text: only the tag keys,
// with values that HTML has, and no positions of its characters.
func spanFits(sp *svg.Text, props map[string]any) bool {
	shift := ""
	if v, has := props["baseline-shift"]; has {
		shift = propString(v)
		if shift != "super" && shift != "sub" && shift != "baseline" {
			return false
		}
	}
	for k, v := range props {
		switch k {
		case "role", "baseline-shift":
			continue
		case "font-size": // that of a superscript or subscript
			if (shift == "super" || shift == "sub") && isRelativeSize(v) {
				continue
			}
			return false
		}
		if _, ok := tagOn(k, propString(v)); !ok {
			return false
		}
	}
	if len(sp.CharPosX) > 1 || len(sp.CharPosY) > 1 || len(sp.CharRots) > 0 {
		return false
	}
	for _, d := range append(sp.CharPosDX, sp.CharPosDY...) {
		if d != 0 {
			return false
		}
	}
	return true
}

// lineFits returns whether all the spans of the given line fit in HTML.
func lineFits(ln []*svg.Text) bool {
	for i, sp := range ln {
		if i > 0 {
			if _, hasX, hasY := sp.AbsPos(); hasX || hasY {
				return false
			}
		}
		if !isBlank(sp) && !spanFits(sp, sp.Properties) {
			return false
		}
	}
	return true
}

// lineSpacing returns the number of lines from the line at start a to the
// line at start b, with the given line spacing (if > 0), and whether b is
// such a whole number of lines below a, at the same x.
func lineSpacing(a, b math32.Vector2, lh float32) (int, bool) {
	if math32.Abs(a.X-b.X) > 0.01 || b.Y <= a.Y {
		return 0, false
	}
	if lh <= 0 {
		return 1, true
	}
	n := math32.Round((b.Y - a.Y) / lh)
	if n < 1 || math32.Abs(b.Y-a.Y-n*lh) > 0.01*lh+0.01 {
		return 0, false
	}
	return int(n), true
}

// fontHeight returns the height of the font of the given text, in its
// units, by which its line height spaces its lines.
func fontHeight(txt *svg.Text) float32 {
	return txt.Paint.Text.FontSize.Dots * txt.Paint.Font.Size
}

// textPropsChanges returns the style properties that the spans of the
// given text have in common (with values that are not those of the text),
// which it should have instead, and whether any of its spans have one with
// the value of the text, which they should not.
func textPropsChanges(txt *svg.Text) (common map[string]string, redundant bool) {
	first := true
	for _, sp := range textSpans(txt) {
		if isBlank(sp) {
			continue
		}
		own := map[string]string{}
		for k, v := range sp.Properties {
			if k == "role" || k == "baseline-shift" || (k == "font-size" && isRelativeSize(v)) {
				continue // its own, relative to the text
			}
			vs := propString(v)
			if tv, has := txt.Properties[k]; has && propString(tv) == vs {
				redundant = true
				continue
			}
			own[k] = vs
		}
		if first {
			common, first = own, false
			continue
		}
		for k, v := range common {
			if own[k] != v {
				delete(common, k)
			}
		}
	}
	return
}

// textNeedsUpdate returns whether the given text does not fit its HTML as
// it is (see [Canvas.UpdateTextSpans]).
func textNeedsUpdate(txt *svg.Text) bool {
	if !txt.IsParText() {
		return false
	}
	common, redundant := textPropsChanges(txt)
	if redundant || len(common) > 0 {
		return true
	}
	lines, starts := textLines(txt)
	lh := float32(0)
	for li, ln := range lines {
		if !lineFits(ln) {
			return true
		}
		if li == 0 {
			continue
		}
		n, ok := lineSpacing(starts[li-1], starts[li], lh)
		if !ok {
			return true
		}
		if lh == 0 {
			lh = (starts[li].Y - starts[li-1].Y) / float32(n)
			if fh := fontHeight(txt); fh > 0 && math32.Abs(lh-txt.Paint.Text.LineHeight*fh) > 0.01 {
				return true // the line height to set
			}
		}
	}
	return false
}

// UpdateTextSpans makes the given text fit its HTML, if it does not, which
// it saves for undo, returning whether it did: the style properties that
// all of its spans have are its own, and a text with spans that are not in
// HTML, or with lines that are not spaced evenly, is split into texts that
// are, as it was, with the texts of those that are lines of their own.
func (cv *Canvas) UpdateTextSpans(txt *svg.Text) bool {
	if !textNeedsUpdate(txt) {
		return false
	}
	sv := cv.SVG
	sv.UndoSave("TextSpans", txt.Name)
	cv.fitTextSpans(txt, 0)
	sv.SVG.Style()
	cv.ChangeMade()
	return true
}

// spanData is the data of a span of a text, for making it again.
type spanData struct {
	text    string
	fontPx  float32 // its font size, for a relative one
	props   map[string]any
	pos     math32.Vector2 // its start: abs for the first of a line, else laid out
	lineIdx int            // the line in its block, for the first of a line
	first   bool           // first of its line
}

// textBlock is the spans of a text to be made, which starts at pos.
type textBlock struct {
	pos        math32.Vector2
	keepAnchor bool       // its text-anchor (a whole line), or else start
	spans      []spanData // in order
	lh         float32    // line spacing, from its first two lines
	lastStart  math32.Vector2
	lastLine   int
	lines      bool // whole lines
}

// fitTextSpans makes the given text fit its HTML (see [Canvas.UpdateTextSpans]).
func (cv *Canvas) fitTextSpans(txt *svg.Text, depth int) {
	if !txt.IsParText() || depth > 3 {
		return
	}
	common, _ := textPropsChanges(txt)
	for _, sp := range textSpans(txt) {
		for k, v := range sp.Properties {
			if tv, has := txt.Properties[k]; has && k != "role" && propString(tv) == propString(v) {
				delete(sp.Properties, k)
			}
		}
		for k := range common {
			delete(sp.Properties, k)
		}
	}
	for k, v := range common {
		txt.SetProperty(k, v)
	}
	cv.SVG.SVG.Style()

	lines, starts := textLines(txt)
	var blocks []*textBlock
	var cur *textBlock
	for li, ln := range lines {
		if lineFits(ln) {
			if cur != nil && cur.lines {
				if n, ok := lineSpacing(cur.lastStart, starts[li], cur.lh); ok {
					if cur.lh == 0 {
						cur.lh = starts[li].Y - cur.lastStart.Y
					}
					cur.lastLine += n
					cur.lastStart = starts[li]
					cur.addLine(ln, starts[li], cur.lastLine)
					continue
				}
			}
			cur = &textBlock{pos: starts[li], keepAnchor: true, lines: true, lastStart: starts[li]}
			cur.addLine(ln, starts[li], 0)
			blocks = append(blocks, cur)
			continue
		}
		cur = nil
		// a line of its own, in pieces: the runs that fit, and each span
		// that does not
		var seg *textBlock
		for i, sp := range ln {
			fits := isBlank(sp) || spanFits(sp, sp.Properties)
			if i > 0 {
				if _, hasX, hasY := sp.AbsPos(); hasX || hasY {
					fits = false
				}
			}
			if seg == nil || !fits || !seg.lines {
				seg = &textBlock{pos: sp.Pos, lines: fits}
				blocks = append(blocks, seg)
			}
			seg.spans = append(seg.spans, spanData{text: sp.Text, props: maps.Clone(sp.Properties), pos: sp.Pos, first: len(seg.spans) == 0, fontPx: fontHeight(sp)})
			if !fits {
				seg = nil
			}
		}
		if n := len(blocks); n > 0 && blocks[n-1].spans != nil && len(blocks[n-1].spans) == len(ln) {
			b := blocks[n-1] // the whole line: as it was
			b.pos, b.keepAnchor = starts[li], true
			b.spans[0].pos = starts[li]
		}
	}
	// the texts of the blocks: this one, and new ones after it
	par := txt.Parent
	idx := txt.IndexInParent()
	if len(blocks) == 0 {
		return
	}
	props := maps.Clone(txt.Properties)
	for bi, b := range blocks {
		t := txt
		if bi > 0 {
			t = svg.NewText()
			par.AsTree().InsertChild(t, idx+bi)
			cv.SVG.SetSVGName(t) // as a text, before it has its text
			t.Properties = maps.Clone(props)
		}
		t.DeleteChildren()
		t.Pos = b.pos
		if !b.keepAnchor {
			t.SetProperty("text-anchor", "start")
		}
		if len(b.spans) == 1 { // its text
			sd := b.spans[0]
			t.Text = sd.text
			for k, v := range sd.props {
				switch {
				case k == "role" || k == "baseline-shift": // laid out where it was
				case k == "font-size" && isRelativeSize(v) && sd.fontPx > 0:
					t.SetProperty(k, strconv.FormatFloat(float64(sd.fontPx), 'g', 6, 32)+"px")
				default:
					t.SetProperty(k, v)
				}
			}
		} else {
			t.Text = ""
			for _, sd := range b.spans {
				sp := svg.NewText(t)
				sp.Text = sd.text
				sp.Properties = sd.props
				if sd.first {
					sp.SetAbsPos(sd.pos)
				}
				cv.SVG.SetSVGName(sp)
			}
		}
		cv.SVG.SVG.Style()
		if b.lh > 0 && fontHeight(t) > 0 {
			f := b.lh / fontHeight(t)
			t.SetProperty("line-height", strconv.FormatFloat(float64(math32.Round(f*10000)/10000), 'g', -1, 32))
		}
		cv.fitTextSpans(t, depth+1)
	}
	cv.UpdateTree()
}

// addLine adds the spans of the given line, which starts at the given
// position, as line n of the block.
func (b *textBlock) addLine(ln []*svg.Text, start math32.Vector2, n int) {
	for i, sp := range ln {
		sd := spanData{text: sp.Text, props: maps.Clone(sp.Properties), pos: sp.Pos, lineIdx: n, first: i == 0, fontPx: fontHeight(sp)}
		if i == 0 {
			sd.pos = start
		}
		b.spans = append(b.spans, sd)
	}
}

// textRuns returns the runs of the lines of the given text, with an empty
// line for each line that it does not have, between those it does.
func textRuns(txt *svg.Text) [][]textRun {
	base := func(key string) bool {
		on, _ := tagOn(key, propString(txt.Properties[key]))
		return on
	}
	run := func(sp *svg.Text, text string) textRun {
		r := textRun{text: text}
		on := func(key string) bool {
			if v, has := sp.Properties[key]; has {
				o, _ := tagOn(key, propString(v))
				return o
			}
			return base(key)
		}
		r.bold, r.italic, r.underline = on("font-weight"), on("font-style"), on("text-decoration")
		r.shift = scriptShift(sp)
		return r
	}
	if !txt.IsParText() {
		return [][]textRun{{run(txt, txt.Text)}}
	}
	lines, starts := textLines(txt)
	lh := txt.Paint.Text.LineHeight * fontHeight(txt)
	minGap := float32(0)
	for li := 1; li < len(starts); li++ {
		if _, ok := lineSpacing(starts[li-1], starts[li], lh); !ok {
			lh = -1 // not spaced by it: by the least spacing
		}
		if g := starts[li].Y - starts[li-1].Y; g > 0 && (minGap == 0 || g < minGap) {
			minGap = g
		}
	}
	if lh < 0 {
		lh = minGap
	}
	var rl [][]textRun
	for li, ln := range lines {
		if li > 0 {
			n, ok := lineSpacing(starts[li-1], starts[li], lh)
			for ok && n > 1 {
				rl = append(rl, nil)
				n--
			}
		}
		var rs []textRun
		for _, sp := range ln {
			rs = append(rs, run(sp, sp.Text))
		}
		rl = append(rl, rs)
	}
	return rl
}

// The HTML of a text in the Text panel is restricted: only the tags of
// [htmlTags] are markup, and only the entities (&lt;, &amp;, &#60; ...) are
// decoded; anything else is text as it is, so that "<xy> & b" is shown and
// read as it is. A "<" or "&" of the text is escaped only where it would
// otherwise be read as a tag or an entity.

// htmlTags are the tags of the HTML of a text, by name, with the style
// that each sets: "b" (bold), "i" (italic), "u" (underline), "sup" or "sub".
var htmlTags = map[string]string{"b": "b", "strong": "b", "i": "i", "em": "i", "u": "u", "sup": "sup", "sub": "sub"}

// htmlTagAt returns the tag at the start of s, if there is one of
// [htmlTags], as <name> or </name>: its style, whether it closes,
// and its length.
func htmlTagAt(s string) (style string, closes bool, n int) {
	if !strings.HasPrefix(s, "<") {
		return "", false, 0
	}
	end := strings.IndexByte(s, '>')
	if end < 0 {
		return "", false, 0
	}
	name := s[1:end]
	if closes = strings.HasPrefix(name, "/"); closes {
		name = name[1:]
	}
	style, ok := htmlTags[strings.ToLower(strings.TrimSpace(name))]
	if !ok || strings.ContainsAny(name, "<&") {
		return "", false, 0
	}
	return style, closes, end + 1
}

// htmlEntityAt returns the text of the entity at the start of s, if there
// is one (named, as &lt;, or numeric, as &#60; or &#x3c;), and its length.
func htmlEntityAt(s string) (text string, n int) {
	if !strings.HasPrefix(s, "&") {
		return "", 0
	}
	end := 1
	for end < len(s) && end < 40 {
		c := s[end]
		if !(c == '#' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z') {
			break
		}
		end++
	}
	if end == 1 || end >= len(s) || s[end] != ';' {
		return "", 0
	}
	ent := s[:end+1]
	if txt := html.UnescapeString(ent); txt != ent {
		return txt, end + 1
	}
	return "", 0
}

// escapeText escapes the characters of the given text that would be read
// as markup in the HTML of a text: a "<" that starts a tag of [htmlTags]
// and a "&" that starts an entity. Everything else is as it is.
func escapeText(s string) string {
	var sb strings.Builder
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '<':
			if _, _, n := htmlTagAt(s[i:]); n > 0 {
				sb.WriteString("&lt;")
				continue
			}
		case c == '&':
			if _, n := htmlEntityAt(s[i:]); n > 0 {
				sb.WriteString("&amp;")
				continue
			}
		}
		sb.WriteByte(s[i])
	}
	return sb.String()
}

// TextHTML returns the text of the given text as lines of HTML, with the
// runs that are bold, italic or underlined (when not all of them are) in
// <b>, <i> and <u>.
func TextHTML(txt *svg.Text) string {
	rl := textRuns(txt)
	all := map[string]bool{}
	for _, key := range textTagKeys {
		all[key] = true
		for _, rs := range rl {
			for _, r := range rs {
				if strings.TrimSpace(r.text) != "" && !r.hasTag(key) {
					all[key] = false
				}
			}
		}
	}
	tags := map[string]string{"font-weight": "b", "font-style": "i", "text-decoration": "u"}
	var sb strings.Builder
	for li, rs := range rl {
		if li > 0 {
			sb.WriteString("\n")
		}
		for _, r := range rs {
			var open []string
			for _, key := range textTagKeys {
				if r.hasTag(key) && !all[key] {
					open = append(open, tags[key])
				}
			}
			if r.shift != "" {
				open = append(open, map[string]string{"super": "sup", "sub": "sub"}[r.shift])
			}
			for _, tg := range open {
				sb.WriteString("<" + tg + ">")
			}
			sb.WriteString(escapeText(r.text))
			for i := len(open) - 1; i >= 0; i-- {
				sb.WriteString("</" + open[i] + ">")
			}
		}
	}
	return sb.String()
}

// htmlRuns returns the runs of the given lines of HTML: the tags of
// [htmlTags] style them (each line starts unstyled), entities are decoded,
// and everything else is text as it is.
func htmlRuns(html string) [][]textRun {
	var rl [][]textRun
	for _, ln := range strings.Split(html, "\n") {
		var rs []textRun
		on := map[string]int{} // the depth of each style
		var cur strings.Builder
		flush := func() {
			if cur.Len() == 0 {
				return
			}
			tr := textRun{text: cur.String(), bold: on["b"] > 0, italic: on["i"] > 0, underline: on["u"] > 0}
			switch {
			case on["sup"] > 0:
				tr.shift = "super"
			case on["sub"] > 0:
				tr.shift = "sub"
			}
			cur.Reset()
			if n := len(rs); n > 0 && rs[n-1].sameStyle(&tr) {
				rs[n-1].text += tr.text
				return
			}
			rs = append(rs, tr)
		}
		for i := 0; i < len(ln); {
			if style, closes, n := htmlTagAt(ln[i:]); n > 0 {
				flush()
				if closes {
					on[style] = max(on[style]-1, 0)
				} else {
					on[style]++
				}
				i += n
				continue
			}
			if txt, n := htmlEntityAt(ln[i:]); n > 0 {
				cur.WriteString(txt)
				i += n
				continue
			}
			cur.WriteByte(ln[i])
			i++
		}
		flush()
		rl = append(rl, rs)
	}
	return rl
}

// SetTextHTML sets the text of the given text from the given lines of HTML
// (see [TextHTML]), with its spans, from the start of its first line, by
// its line height. It does not save for undo.
func (cv *Canvas) SetTextHTML(txt *svg.Text, html string) {
	rl := htmlRuns(html)
	start := txt.Pos
	if txt.IsParText() {
		if _, starts := textLines(txt); len(starts) > 0 {
			start = starts[0]
		}
	}
	// the tags that all runs have are the text's, and those that only some
	// have are theirs: the text keeps those that none have
	for _, key := range textTagKeys {
		all, any := true, false
		for _, rs := range rl {
			for _, r := range rs {
				if strings.TrimSpace(r.text) == "" {
					continue
				}
				if r.hasTag(key) {
					any = true
				} else {
					all = false
				}
			}
		}
		switch {
		case all && any:
			txt.SetProperty(key, tagValue(key))
		case any:
			txt.DeleteProperty(key)
		}
	}
	txt.DeleteChildren()
	if len(rl) == 1 && (len(rl[0]) == 0 || (len(rl[0]) == 1 && rl[0][0].shift == "")) { // its text
		txt.Text = ""
		if len(rl[0]) == 1 {
			txt.Text = rl[0][0].text
		}
		txt.Pos = start
		return
	}
	txt.Text = ""
	txt.Pos = start
	cv.SVG.SVG.Style()
	lh := txt.Paint.Text.LineHeight * fontHeight(txt)
	for li, rs := range rl {
		for ri, r := range rs {
			sp := svg.NewText(txt)
			sp.Text = r.text
			for _, key := range textTagKeys {
				if r.hasTag(key) && txt.Properties[key] == nil {
					sp.SetProperty(key, tagValue(key))
				}
			}
			if r.shift != "" {
				sp.SetProperty("baseline-shift", r.shift)
				sp.SetProperty("font-size", scriptSize)
			}
			if ri == 0 {
				sp.SetProperty("role", "line")
				sp.SetAbsPos(math32.Vec2(start.X, start.Y+float32(li)*lh))
			}
			cv.SVG.SetSVGName(sp)
		}
	}
	cv.SVG.SVG.Style() // the new spans, as they are laid out
}
