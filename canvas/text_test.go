// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package canvas

import (
	"math/rand/v2"
	"strings"
	"testing"

	"cogentcore.org/core/colors"
	"cogentcore.org/core/core"
	"cogentcore.org/core/events"
	"cogentcore.org/core/math32"
	"cogentcore.org/core/styles/units"
	"cogentcore.org/core/svg"
	"cogentcore.org/core/text/rich"
	"cogentcore.org/core/text/text"
	"cogentcore.org/core/tree"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// selectText selects the text with the given name, as a click does, and
// returns it.
func selectText(t *testing.T, cv *Canvas, name string) *svg.Text {
	t.Helper()
	selectNodes(t, cv, name)
	cv.UpdateTabs()
	require.True(t, cv.EditState.SelectIsText)
	return node(t, cv, name).(*svg.Text)
}

// texts returns the texts (not spans) of the drawing, by name.
func texts(cv *Canvas) map[string]*svg.Text {
	m := map[string]*svg.Text{}
	svg.SVGWalkDownNoDefs(cv.SVG.Root(), func(sn svg.Node, nb *svg.NodeBase) bool {
		if tx, ok := sn.(*svg.Text); ok {
			if _, isSpan := tx.Parent.(*svg.Text); !isSpan {
				m[tx.Name] = tx
			}
		}
		return true
	})
	return m
}

// TestTextSettings tests that each setting of the Text panel is set on the
// selected text, as a property, and in its style, and that it is shown
// again when the text is selected again: also those set back to their
// defaults, and with the other settings of the text kept.
func TestTextSettings(t *testing.T) {
	runCanvas(t, "texts.svg", func(cv *Canvas) {
		es := &cv.EditState
		ts := &es.Text
		tests := []struct {
			name, key, value string
			set              func()
			check            func(txt *svg.Text) bool
		}{
			{"size", "font-size", "48px", func() { ts.Size = units.Px(48) },
				func(txt *svg.Text) bool { return ts.Size.Value == 48 && ts.Size.Unit == units.UnitPx }},
			{"family", "font-family", "serif", func() { ts.Family = rich.Serif },
				func(txt *svg.Text) bool { return ts.Family == rich.Serif && txt.Paint.Font.Family == rich.Serif }},
			{"italic", "font-style", "italic", func() { ts.Slant = rich.Italic },
				func(txt *svg.Text) bool { return ts.Slant == rich.Italic }},
			{"bold", "font-weight", "bold", func() { ts.Weight = rich.Bold },
				func(txt *svg.Text) bool { return ts.Weight == rich.Bold && txt.Paint.Font.Weight == rich.Bold }},
			{"condensed", "font-stretch", "condensed", func() { ts.Stretch = rich.Condensed },
				func(txt *svg.Text) bool { return ts.Stretch == rich.Condensed }},
			{"underline", "text-decoration", "underline", func() { ts.Decoration.SetFlag(true, rich.Underline) },
				func(txt *svg.Text) bool { return ts.Decoration.HasFlag(rich.Underline) }},
			{"center", "text-anchor", "middle", func() { ts.Align = text.Center },
				func(txt *svg.Text) bool { return ts.Align == text.Center && txt.Paint.Text.Align == text.Center }},
			{"line height", "line-height", "1.5", func() { ts.LineHeight = 1.5 },
				func(txt *svg.Text) bool { return ts.LineHeight == 1.5 }},
			{"color", "fill", "#FF0000", func() { ts.Color = colors.Red },
				func(txt *svg.Text) bool { return ts.Color == colors.Red }},
			{"stroke", "stroke", "#0000FF", func() { ts.Stroke = colors.Blue },
				func(txt *svg.Text) bool { return ts.Stroke == colors.Blue }},
			{"opacity", "opacity", "0.5", func() { ts.Opacity = 0.5 },
				func(txt *svg.Text) bool { return ts.Opacity == 0.5 }},
			{"not bold", "font-weight", "normal", func() { ts.Weight = rich.Normal },
				func(txt *svg.Text) bool { return ts.Weight == rich.Normal && txt.Paint.Font.Weight == rich.Normal }},
			{"not italic", "font-style", "normal", func() { ts.Slant = rich.SlantNormal },
				func(txt *svg.Text) bool { return ts.Slant == rich.SlantNormal }},
			{"no underline", "text-decoration", "none", func() { ts.Decoration = 0 },
				func(txt *svg.Text) bool { return !ts.Decoration.HasFlag(rich.Underline) }},
			{"no stroke", "stroke", "none", func() { ts.Stroke = colors.Transparent },
				func(txt *svg.Text) bool { return ts.Stroke == colors.Transparent }},
			{"start", "text-anchor", "start", func() { ts.Align = text.Start },
				func(txt *svg.Text) bool { return ts.Align == text.Start && txt.Paint.Text.Align == text.Start }},
		}
		for _, name := range []string{"text500", "text100"} {
			for _, tt := range tests {
				selectText(t, cv, name)
				before := ts.TextProperties()
				tt.set()
				ts.Update()
				txt := selectText(t, cv, name) // shown again
				assert.Equal(t, tt.value, prop(t, cv, name, tt.key), "%s: %s", name, tt.name)
				assert.True(t, tt.check(txt), "%s: %s: shown again", name, tt.name)
				after := ts.TextProperties()
				for k, v := range before {
					if k != tt.key {
						assert.Equal(t, v, after[k], "%s: %s: %s kept", name, tt.name, k)
					}
				}
				for _, sp := range textSpans(txt) {
					assert.Nil(t, sp.Property(tt.key), "%s: %s: not on its spans", name, tt.name)
				}
			}
		}
		// bold, and then not, for all of the text, as its bold run was
		assert.Equal(t, "first bold word\nsecond\n\nfourth", TextHTML(node(t, cv, "text100").(*svg.Text)), "its lines kept")
	})
}

// TestTextHTML tests the HTML of texts read from a file, with lines (and
// an empty one) and a bold run, the style that its lines have being that
// of the text, by its line spacing, and setting it.
func TestTextHTML(t *testing.T) {
	runCanvas(t, "texts.svg", func(cv *Canvas) {
		es := &cv.EditState
		lines := node(t, cv, "text100").(*svg.Text)
		assert.True(t, textNeedsUpdate(lines), "the size of its lines")
		selectText(t, cv, "text100")
		assert.False(t, textNeedsUpdate(lines))
		assert.Equal(t, "20px", prop(t, cv, "text100", "font-size"))
		assert.Equal(t, "1.25", prop(t, cv, "text100", "line-height"))
		assert.Equal(t, "first <b>bold</b> word\nsecond\n\nfourth", es.Text.String)
		assert.True(t, cv.EditState.Changed, "changed")
		for _, sp := range textSpans(lines) {
			assert.Nil(t, sp.Property("font-size"), sp.Name)
		}
		cv.SVG.Undo()
		cv.SVG.UpdateView()
		assert.True(t, textNeedsUpdate(node(t, cv, "text100").(*svg.Text)), "undone")

		centered := node(t, cv, "text200").(*svg.Text)
		assert.False(t, textNeedsUpdate(centered), "it fits")
		es.ResetSelected()
		selectText(t, cv, "text200")
		assert.Equal(t, "one\ntwo <i>three</i>", es.Text.String)

		cv.SVG.SVG.Style() // after the undo
		cv.SVG.UpdateView()
		cx := centered.BBox.Center().X
		es.Text.String = "<b>A</b> b\n\n<u>c</u> <i>d</i>"
		es.Text.Update()
		centered = node(t, cv, "text200").(*svg.Text)
		assert.Equal(t, es.Text.String, TextHTML(centered))
		lns, starts := textLines(centered)
		require.Len(t, lns, 2)
		assert.Equal(t, math32.Vec2(400, 100), starts[0])
		assert.InDelta(t, 100+2*26, starts[1].Y, 0.01, "an empty line between")
		cv.SVG.UpdateView()
		assert.InDelta(t, cx, centered.BBox.Center().X, 2, "centered")

		es.Text.String = "x<sup>2</sup> + y<sub>i</sub>"
		es.Text.Update()
		assert.Equal(t, es.Text.String, TextHTML(centered))
		var sup *svg.Text
		for _, sp := range textSpans(centered) {
			if sp.Text == "2" {
				sup = sp
			}
		}
		require.NotNil(t, sup)
		assert.Equal(t, "super", prop(t, cv, sup.Name, "baseline-shift"))
		cv.SVG.UpdateView()
		assert.Less(t, sup.Pos.Y, float32(100), "raised")

		es.Text.String = "One line"
		es.Text.Update()
		centered = node(t, cv, "text200").(*svg.Text)
		assert.Equal(t, "One line", centered.Text, "its own text")
		assert.False(t, centered.HasChildren())
		es.Text.String = "<b>All bold</b>"
		es.Text.Update()
		assert.Equal(t, "All bold", centered.Text)
		assert.Equal(t, "bold", prop(t, cv, "text200", "font-weight"))
		assert.Equal(t, "All bold", es.Text.String, "the text is bold")
		assert.Equal(t, rich.Bold, es.Text.Weight)
	})
}

// TestTextScripts tests that the superscript and subscript spans of a text,
// as Inkscape makes them, are in its HTML, as <sup> and <sub>.
func TestTextScripts(t *testing.T) {
	runCanvas(t, "texts.svg", func(cv *Canvas) {
		n := len(texts(cv))
		selectText(t, cv, "text600")
		assert.Equal(t, n, len(texts(cv)), "not split")
		assert.Equal(t, "US<sup>-</sup> x<sub>i</sub>", cv.EditState.Text.String)
		assert.Equal(t, "30px", prop(t, cv, "text600", "font-size"))
		for _, sp := range textSpans(node(t, cv, "text600").(*svg.Text)) {
			if sp.Text == "-" {
				assert.Equal(t, "64.99999762%", prop(t, cv, sp.Name, "font-size"), "its own")
			}
		}
	})
}

// TestTextSplit tests that a text with a span in a style that HTML does not
// have, and one with lines that are not evenly spaced (or in another size),
// are split into texts that fit, where they were.
func TestTextSplit(t *testing.T) {
	runCanvas(t, "texts.svg", func(cv *Canvas) {
		red := node(t, cv, "tspan320").(*svg.Text).BBox
		before := texts(cv)
		colored := selectText(t, cv, "text300")
		after := texts(cv)
		assert.Equal(t, len(before)+3, len(after), "plain | red | after | next line")
		var redTxt *svg.Text
		for _, tx := range after {
			if tx.Text == "red" {
				redTxt = tx
			}
		}
		require.NotNil(t, redTxt)
		assert.Equal(t, "#ff0000", prop(t, cv, redTxt.Name, "fill"))
		cv.SVG.UpdateView()
		assert.InDelta(t, red.Min.X, redTxt.BBox.Min.X, 0.5, "where it was")
		assert.InDelta(t, red.Min.Y, redTxt.BBox.Min.Y, 0.5)
		assert.NotEqual(t, "", TextHTML(colored))
		for nm, tx := range after {
			if before[nm] == nil || nm == "text300" { // the texts of it
				assert.False(t, textNeedsUpdate(tx), tx.Name)
			}
		}

		uneven := node(t, cv, "text400").(*svg.Text)
		ebox := uneven.Children[4].(*svg.Text).BBox
		n := len(texts(cv))
		selectText(t, cv, "text400")
		got := texts(cv)
		assert.Equal(t, n+2, len(got), "a b | c d | e")
		assert.Equal(t, "a\nb", TextHTML(uneven))
		var e *svg.Text
		for _, tx := range got {
			switch TextHTML(tx) {
			case "c\nd":
				_, starts := textLines(tx)
				assert.Equal(t, math32.Vec2(400, 390), starts[0])
			case "e":
				e = tx
			}
		}
		require.NotNil(t, e)
		assert.Equal(t, "30px", prop(t, cv, e.Name, "font-size"))
		cv.SVG.UpdateView()
		assert.InDelta(t, ebox.Min.Y, e.BBox.Min.Y, 0.5, "where it was")
		cv.SVG.Undo()
		cv.SVG.Undo()
		assert.Equal(t, len(before), len(texts(cv)), "undone")
	})
}

// TestTextToolbar tests the text toolbar: a text field for a text of one
// line, and a button that edits a text of more lines in the Text panel.
func TestTextToolbar(t *testing.T) {
	runCanvas(t, "texts.svg", func(cv *Canvas) {
		assert.Equal(t, core.StandardTabs, cv.tabs.Type, "not closable")
		es := &cv.EditState
		cv.tabs.SelectTabIndex(0)
		selectText(t, cv, "text500")
		_, idx := cv.tabs.CurrentTab()
		assert.Equal(t, 2, idx, "the Text panel, when a text is selected")
		cv.SetTool(TextTool)
		cv.UpdateModalToolbar()
		tf := tree.ChildByType[*core.TextField](cv.modalTools)
		require.NotNil(t, tf, "the text field")
		assert.False(t, tf.Styles.Text.WhiteSpace.HasWordWrap(), "on one line")
		es.Text.String = "World"
		tf.Update()
		tf.SendChange()
		assert.Equal(t, "World", node(t, cv, "text500").(*svg.Text).Text)
		sp := tree.ChildByType[*core.Spinner](cv.modalTools)
		sp.SetValue(30)
		sp.SendChange()
		assert.Equal(t, "30px", prop(t, cv, "text500", "font-size"))

		es.Text.String = "two\nlines"
		tf.Update()
		tf.SendChange()
		assert.Equal(t, "two\nlines", TextHTML(node(t, cv, "text500").(*svg.Text)))
		assert.Nil(t, tree.ChildByType[*core.TextField](cv.modalTools), "no text field")
		bt := tree.ChildByType[*core.Button](cv.modalTools)
		require.NotNil(t, bt, "the Edit text button")
		cv.tabs.SelectTabIndex(0)
		bt.Send(events.Click)
		_, idx = cv.tabs.CurrentTab()
		assert.Equal(t, 2, idx, "the Text panel")

		form := tree.ChildByType[*core.Form](cv.Tab("Text"))
		require.NotNil(t, form, "the Text panel")
		es.Text.Weight = rich.Bold
		form.SendChange()
		assert.Equal(t, "bold", prop(t, cv, "text500", "font-weight"), "set from the panel")

		selectNodes(t, cv, "text500", "text100")
		cv.SetText("several") // only one
		assert.Equal(t, "two\nlines", TextHTML(node(t, cv, "text500").(*svg.Text)))
	})
}

// TestTextAngles tests that a "<" or "&" in a text is shown in the Text
// panel as it is, unless it would be read as a tag or entity, and that the
// text read back from it is the same.
func TestTextAngles(t *testing.T) {
	runCanvas(t, "texts.svg", func(cv *Canvas) {
		txt := selectText(t, cv, "text500")
		cv.SetText("w = <xy> - <xy> & <b>b</b>")
		assert.Equal(t, "w = <xy> - <xy> & <b>b</b>", TextHTML(txt))
		cv.SetText("w = <xy> + <xy>_2")
		assert.Equal(t, "w = <xy> + <xy>_2", txt.Text, "direct text")
		assert.Equal(t, "w = <xy> + <xy>_2", TextHTML(txt))
		cv.SetText("&lt;b> is bold, &amp;lt; is &lt; &#60;")
		assert.Equal(t, "<b> is bold, &lt; is < <", txt.Text)
		assert.Equal(t, "&lt;b> is bold, &amp;lt; is < <", TextHTML(txt))
	})
}

// TestTextHTMLRoundTrip tests that the text of random runs reads back from
// its HTML as it was, whatever markup-like characters it has.
func TestTextHTMLRoundTrip(t *testing.T) {
	parts := []string{"<", ">", "&", ";", "#", "b", "i", "sup", "/", "lt", "amp", "x", " ", "<b>", "</i>", "&lt;", "&#60;", "&amp;", "&foo;", "é"}
	rnd := rand.New(rand.NewPCG(1, 2))
	for range 2000 {
		var sb strings.Builder
		for range rnd.IntN(12) + 1 {
			sb.WriteString(parts[rnd.IntN(len(parts))])
		}
		s := sb.String()
		rl := htmlRuns(escapeText(s))
		if assert.Len(t, rl, 1, s) && assert.Len(t, rl[0], 1, "%q -> %q", s, escapeText(s)) {
			assert.Equal(t, s, rl[0][0].text, "%q -> %q", s, escapeText(s))
			assert.False(t, rl[0][0].bold || rl[0][0].italic || rl[0][0].shift != "", s)
		}
	}
}
