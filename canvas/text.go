// Copyright (c) 2021, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package canvas

import (
	"image/color"
	"strings"

	"cogentcore.org/core/base/reflectx"
	"cogentcore.org/core/colors"
	"cogentcore.org/core/core"
	"cogentcore.org/core/events"
	"cogentcore.org/core/icons"
	"cogentcore.org/core/styles"
	"cogentcore.org/core/styles/units"
	"cogentcore.org/core/svg"
	"cogentcore.org/core/text/rich"
	"cogentcore.org/core/text/text"
	"cogentcore.org/core/tree"
)

// TextStyle is the text and style of the selected text, which the Text
// panel edits, with the settings that SVG text has.
type TextStyle struct {

	// String is the text, as lines (Shift+Enter for a new line), with
	// <b>, <i>, <u>, <sup> and <sub> for bold, italic, underlined,
	// superscript and subscript runs. Any other text is as it is: only
	// a < that would start one of those tags is written &lt;.
	String string `label:"Text"`

	// Color is the fill color to render the text in.
	Color color.RGBA `new-window:"+"`

	// Stroke is the stroke color to render the text in: this is typically
	// not set for standard text rendering, but can be used to render an outline
	// around the text glyphs.
	Stroke color.RGBA `new-window:"+"`

	// Opacity is the overall opacity multiplier on the text, between 0-1.
	Opacity float32 `min:"0" max:"1" step:"0.1"`

	// Size is the size of the font.
	Size units.Value `step:"1"`

	// Family is the family of the font.
	Family rich.Family

	// Slant is whether the font is italic.
	Slant rich.Slants

	// Weight is the weight of the font, such as bold.
	Weight rich.Weights

	// Stretch is the width of the font, such as condensed.
	Stretch rich.Stretch

	// Decoration is the decoration of the text, such as underline.
	Decoration rich.Decorations

	// Align is how the lines of the text are aligned at its position
	// (its text-anchor): their start, center or end.
	Align text.Aligns

	// LineHeight is the spacing of the lines of the text, as a multiple
	// of the size of its font.
	LineHeight float32 `min:"0.5" step:"0.05"`

	// props are the properties of the text when it was last set from a
	// node, from which those that are changed are set on the text.
	props map[string]any

	// the parent [Canvas]
	Canvas *Canvas `copier:"-" json:"-" xml:"-" display:"-"`
}

func (ts *TextStyle) Defaults() {
	ts.Color = colors.Black
	ts.Stroke = colors.Transparent
	ts.Opacity = 1
	ts.Size.Px(32)
	ts.Family = rich.SansSerif
	ts.Slant = rich.SlantNormal
	ts.Weight = rich.Normal
	ts.Stretch = rich.StretchNormal
	ts.Decoration = 0
	ts.Align = text.Start
	ts.LineHeight = 1.25
	ts.props = nil
}

// textAnchors are the text-anchor values of the alignments of text.
var textAnchors = map[text.Aligns]string{text.Start: "start", text.Center: "middle", text.End: "end"}

// TextProperties returns the style properties of the text style.
func (ts *TextStyle) TextProperties() map[string]any {
	tps := map[string]any{
		"font-size":       ts.Size.StringCSS(),
		"font-family":     ts.Family.String(),
		"font-style":      ts.Slant.String(),
		"font-weight":     ts.Weight.String(),
		"font-stretch":    ts.Stretch.String(),
		"text-decoration": "none",
		"text-anchor":     "start",
		"line-height":     reflectx.ToString(ts.LineHeight),
		"fill":            colors.AsHex(ts.Color),
		"opacity":         reflectx.ToString(ts.Opacity),
		"stroke":          "none",
	}
	if ts.Slant == rich.SlantNormal {
		tps["font-style"] = "normal"
	}
	d := ts.Decoration // those that SVG has
	d.SetFlag(false, rich.DottedUnderline, rich.ParagraphStart)
	if ds := d.String(); ds != "" {
		tps["text-decoration"] = ds
	}
	if a, ok := textAnchors[ts.Align]; ok {
		tps["text-anchor"] = a
	}
	if ts.Stroke != colors.Transparent {
		tps["stroke"] = colors.AsHex(ts.Stroke)
	}
	return tps
}

// changedProperties returns the properties of the text style that are
// not those it was set from (all, if it was not).
func (ts *TextStyle) changedProperties() map[string]any {
	tps := ts.TextProperties()
	if ts.props == nil {
		return tps
	}
	for k, v := range tps {
		if reflectx.ToString(ts.props[k]) == reflectx.ToString(v) {
			delete(tps, k)
		}
	}
	return tps
}

// Update updates the selected text from the text style: the settings that
// were changed, on all selected texts (and not on their spans, which have
// them instead), and the text, if one is selected, with its lines spaced
// by its line height. It is one undo step.
func (ts *TextStyle) Update() {
	cv := ts.Canvas
	tps := ts.changedProperties()
	tn := cv.selectedText()
	if len(tps) == 0 && (tn == nil || ts.String == TextHTML(tn)) {
		return
	}
	sv := cv.SVG
	sv.UndoSave("SetText", "")
	for itm := range cv.EditState.Selected {
		txt, ok := itm.(*svg.Text)
		if !ok {
			continue
		}
		txt.DeleteProperty("text-align") // the text-anchor
		txt.DeleteProperty("stroke-color")
		for k, v := range tps {
			txt.SetProperty(k, v)
			for _, sp := range textSpans(txt) {
				sp.DeleteProperty(k)
			}
		}
	}
	sv.SVG.Style()
	if tn != nil {
		html := ts.String
		if len(tps) > 0 { // its runs as they are now, with the settings
			html = TextHTML(tn)
		}
		if html != "" {
			cv.SetTextHTML(tn, html) // lays out its lines again
		}
	}
	cv.ChangeMade()
	sv.UpdateView()
	if tn != nil {
		sv.SVG.Style()
		ts.SetFromNode(tn) // as it is now
	} else {
		ts.props = ts.TextProperties()
	}
}

// selectedText returns the text that is selected, if one is (and only it).
func (cv *Canvas) selectedText() *svg.Text {
	es := &cv.EditState
	if len(es.Selected) != 1 {
		return nil
	}
	tn, _ := es.SelectedList(reflectx.Ascending)[0].(*svg.Text)
	return tn
}

// SetText sets the text of the selected text, if one is selected, from
// the given lines of HTML (see [TextHTML]).
func (cv *Canvas) SetText(txt string) {
	if txt == "" {
		return
	}
	tn := cv.selectedText()
	if tn == nil || txt == TextHTML(tn) {
		return
	}
	sv := cv.SVG
	sv.UndoSave("SetText", "")
	cv.SetTextHTML(tn, txt)
	cv.EditState.Text.String = TextHTML(tn)
	cv.ChangeMade()
	sv.UpdateView()
}

// SetFromNode sets the text style from the given text.
func (ts *TextStyle) SetFromNode(txt *svg.Text) {
	ts.Defaults() // always start fresh
	ts.String = TextHTML(txt)
	pc := &txt.Paint
	if fs := txt.Property("font-size"); fs != nil {
		ts.Size.SetString(reflectx.ToString(fs))
	} else {
		ts.Size = pc.Text.FontSize
	}
	ts.Family = pc.Font.Family
	ts.Slant = pc.Font.Slant
	ts.Weight = pc.Font.Weight
	ts.Stretch = pc.Font.Stretch
	ts.Decoration = pc.Font.Decoration
	ts.Align = pc.Text.Align
	ts.LineHeight = pc.Text.LineHeight
	ts.Color = colors.AsRGBA(colors.ToUniform(pc.Fill.Color)) // this is where it goes
	ts.Opacity = pc.Opacity
	if sc := pc.Stroke.Color; sc != nil {
		ts.Stroke = colors.AsRGBA(colors.ToUniform(sc))
	} else if sc := pc.Font.StrokeColor(); sc != nil {
		ts.Stroke = colors.AsRGBA(sc)
	}
	ts.props = ts.TextProperties()
	ts.Canvas.UpdateText()
}

//////// Toolbar

func (cv *Canvas) MakeTextToolbar(p *tree.Plan) {
	es := &cv.EditState
	ts := &es.Text
	ts.Canvas = cv

	if strings.Contains(ts.String, "\n") { // edited in the Text panel
		tree.Add(p, func(w *core.Button) {
			w.SetText("Edit text").SetIcon(icons.Edit)
			w.SetTooltip("Edit the lines of the text in the Text panel")
			w.OnClick(func(e events.Event) {
				cv.EditTextInPanel()
			})
		})
	} else {
		tree.Add(p, func(w *core.TextField) {
			core.Bind(&ts.String, w)
			w.Styler(func(s *styles.Style) { // one line, scrolling within it
				s.SetTextWrap(false)
				s.Min.X.Em(10)
				s.Max.X.Em(20)
			})
			w.SetTooltip("Current text: <b>, <i>, <u>, <sup> and <sub> mark bold, italic, underlined, superscript and subscript runs; any other text is as it is (&lt; for a < that starts one of those tags); Shift+Enter for a new line")
			w.OnChange(func(e events.Event) {
				cv.SetText(ts.String)
				ts.Canvas.UpdateText()
				cv.UpdateModalToolbar()
			})
		})
	}

	tree.Add(p, func(w *core.Spinner) {
		core.Bind(&ts.Size.Value, w)
		w.Step = 1
		w.SetTooltip("Current text size")
		w.OnChange(func(e events.Event) {
			ts.Update()
			ts.Canvas.UpdateText()
		})
	})

	tree.Add(p, func(w *core.Chooser) {
		core.Bind(&ts.Size.Unit, w)
		w.SetTooltip("Current text size units")
		w.OnChange(func(e events.Event) {
			ts.Update()
			ts.Canvas.UpdateText()
		})
	})
}

// EditTextInPanel selects the Text panel and focuses its text field, to
// edit the lines of the selected text.
func (cv *Canvas) EditTextInPanel() {
	cv.tabs.SelectTabByName("Text")
	tt := cv.Tab("Text")
	var tf *core.TextField
	tt.WidgetWalkDown(func(cw core.Widget, cwb *core.WidgetBase) bool {
		if w, ok := cw.(*core.TextField); ok && tf == nil {
			tf = w
		}
		return tf == nil
	})
	if tf != nil {
		tf.SetFocus()
	}
}
