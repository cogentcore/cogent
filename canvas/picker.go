// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package canvas

import (
	"fmt"
	"html"
	"image"
	"image/color"
	"strings"

	"cogentcore.org/core/base/reflectx"
	"cogentcore.org/core/colors"
	"cogentcore.org/core/colors/gradient"
	"cogentcore.org/core/math32"
	"cogentcore.org/core/svg"
	"cogentcore.org/core/tree"
)

// PickedPaint is the paint that the color picker tool picked last, which it
// applies as a fill or a stroke, until another is picked.
type PickedPaint struct {

	// Type is the type of paint: solid, or a linear or radial gradient.
	Type PaintTypes

	// Color is the color of a solid paint, without its opacity.
	Color color.RGBA

	// Stops is the name of the gradient stops of a gradient.
	Stops string

	// Opacity is the opacity of the paint.
	Opacity float32
}

// String returns a description of the paint for the status bar: a swatch
// and the hex value of a color, with its opacity, or the gradient.
func (pp *PickedPaint) String() string {
	op := ""
	if pp.Opacity < 1 {
		op = fmt.Sprintf(" at %d%%", int(math32.Round(pp.Opacity*100)))
	}
	switch pp.Type {
	case PaintLinear, PaintRadial:
		return fmt.Sprintf("%s gradient %s%s", strings.ToLower(pp.Type.String()), html.EscapeString(pp.Stops), op)
	}
	hex := colors.AsHex(pp.Color)
	return fmt.Sprintf(`<span style="color:%s">■</span> %s%s`, hex, hex, op)
}

// pickNodeAt returns the item that paints the given point, which the color
// picker picks a color from or applies one to: the topmost shape, image or
// text that contains it, within any groups, not in a hidden layer (nor in a
// locked one, if unlocked), or nil if none.
func (sv *SVG) pickNodeAt(pt math32.Vector2, unlocked bool) svg.Node {
	var hit svg.Node
	svg.SVGWalkDownNoDefs(sv.Root(), func(n svg.Node, nb *svg.NodeBase) bool {
		if n == sv.Root().This {
			return tree.Continue
		}
		if NodeIsLayer(n) {
			if !LayerIsVisible(n) || (unlocked && LayerIsLocked(n)) {
				return tree.Break
			}
			return tree.Continue
		}
		if !svg.ContainsPoint(n, pt, SelectTolerance) {
			return tree.Break // nor do its children
		}
		if _, isText := n.(*svg.Text); isText || !nb.HasChildren() {
			hit = n // later (topmost) items replace earlier ones
			return tree.Break
		}
		return tree.Continue
	})
	return hit
}

// PickPaint picks the paint at the given point of the drawing, for the
// color picker tool: the stroke of the item there, if the point is on its
// stroke, otherwise its fill, or the color of the pixel of an image. The
// status bar says what was picked. It returns whether it picked a paint.
func (cv *Canvas) PickPaint(pos image.Point) bool {
	sv := cv.SVG
	pt := math32.FromPoint(pos)
	n := sv.pickNodeAt(pt, false)
	if n == nil {
		cv.SetStatus("Nothing here to pick a color from")
		return false
	}
	name := "<b>" + html.EscapeString(n.AsTree().Name) + "</b>"
	if im, ok := n.(*svg.Image); ok {
		c, ok := im.ColorAt(pt)
		if !ok {
			cv.SetStatus("No pixel of the image " + name + " here")
			return false
		}
		rgba := color.NRGBAModel.Convert(c).(color.NRGBA)
		cv.picked = &PickedPaint{Type: PaintSolid, Color: color.RGBA{rgba.R, rgba.G, rgba.B, 255}, Opacity: float32(rgba.A) / 255}
		cv.SetStatus("Picked " + cv.picked.String() + " from the image " + name + pickerApplyHelp)
		return true
	}
	prop := "fill"
	if svg.StrokeContainsPoint(n, pt, SelectTolerance) {
		prop = "stroke"
	}
	pp, ok := cv.paintOf(n, prop)
	if !ok {
		cv.SetStatus(name + " has no " + prop + " to pick")
		return false
	}
	cv.picked = pp
	cv.SetStatus(fmt.Sprintf("Picked the %s of %s: %s%s", prop, name, pp.String(), pickerApplyHelp))
	return true
}

// pickerApplyHelp says how to apply the picked paint.
const pickerApplyHelp = ". <b>Alt</b>+click applies it as a fill, <b>Shift</b>+click as a stroke"

// paintOf returns the paint of the given property (fill or stroke) of the
// given node, and whether it has one: a color or a gradient.
func (cv *Canvas) paintOf(n svg.Node, prop string) (*PickedPaint, bool) {
	pc := &n.AsNodeBase().Paint
	clr, op := pc.Fill.Color, pc.Fill.Opacity
	if prop == "stroke" {
		clr, op = pc.Stroke.Color, pc.Stroke.Opacity
	}
	typ, stops := cv.PaintSetter().GetPaintType(n, clr, prop)
	switch typ {
	case PaintSolid:
		u := colors.ToUniform(clr)
		return &PickedPaint{Type: PaintSolid, Color: colors.WithA(u, 255), Opacity: op * float32(u.A) / 255}, true
	case PaintLinear, PaintRadial:
		return &PickedPaint{Type: typ, Stops: stops, Opacity: op}, true
	}
	return nil, false
}

// ApplyPicked applies the paint that the color picker picked last as the
// given property (fill or stroke), to the selected items if the given point
// of the drawing is within the selection, or else to the item there, saving
// one undo state. The Paint panel takes the paint, so that new items have
// it. The status bar says what was done. It returns the number of items
// whose paint was set (the items of groups, not the groups).
func (cv *Canvas) ApplyPicked(prop string, pos image.Point) int {
	sv := cv.SVG
	es := &cv.EditState
	pp := cv.picked
	if pp == nil {
		cv.SetStatus("Click an item first to pick its color")
		return 0
	}
	pt := math32.FromPoint(pos)
	var items []svg.Node
	if es.HasSelected() && es.SelectBBox.ContainsPoint(pt) {
		items = es.SelectedList(reflectx.Ascending)
	} else if n := sv.pickNodeAt(pt, true); n != nil {
		items = []svg.Node{n}
	}
	if len(items) == 0 {
		cv.SetStatus("Nothing here to apply the " + prop + " to")
		return 0
	}
	sv.UndoSave("Apply "+prop, pp.String())
	count := 0
	for _, n := range items {
		setPropsNode(n, func(nd svg.Node) {
			cv.setPaint(nd, prop, pp)
			count++
		})
	}
	cv.paintSetterTake(prop, pp)
	cv.ChangeMade()
	cv.UpdateTree()
	sv.UpdateView()
	what := fmt.Sprintf("%d items", count)
	if count == 1 && len(items) == 1 {
		what = "<b>" + html.EscapeString(items[0].AsTree().Name) + "</b>"
	}
	cv.SetStatus(fmt.Sprintf("Applied %s as the %s of %s", pp.String(), prop, what))
	return count
}

// setPaint sets the given property (fill or stroke) of the given node to
// the given paint, with a gradient of its own for a gradient.
func (cv *Canvas) setPaint(nd svg.Node, prop string, pp *PickedPaint) {
	ssv := cv.SSVG()
	nb := nd.AsNodeBase()
	switch pp.Type {
	case PaintLinear, PaintRadial:
		ssv.GradientUpdateNodeProp(nd, prop, pp.Type == PaintRadial, pp.Stops)
	default:
		if prev := reflectx.ToString(nb.Properties[prop]); strings.HasPrefix(prev, "url(") {
			ssv.GradientDeleteForNode(nd, prev)
		}
		nb.SetColorProperties(prop, colors.AsHex(pp.Color))
	}
	nb.SetProperty(prop+"-opacity", pp.Opacity)
	cv.UpdateMarkerColors(nd)
}

// paintSetterTake makes the given paint the fill or stroke of the Paint
// panel, which new items get.
func (cv *Canvas) paintSetterTake(prop string, pp *PickedPaint) {
	pv := cv.PaintSetter()
	if pv == nil {
		return
	}
	ps := &pv.PaintStyle
	if prop == "fill" {
		pv.FillType = pp.Type
		pv.SetFillStack(pp.Type)
		if pp.Type == PaintSolid {
			ps.Fill.Color = gradient.ApplyOpacity(colors.Uniform(pp.Color), pp.Opacity)
		} else {
			pv.FillStops = pp.Stops
			pv.SelectFillGrad()
		}
		ps.Fill.Opacity = pp.Opacity
	} else {
		pv.StrokeType = pp.Type
		pv.SetStrokeStack(pp.Type)
		if pp.Type == PaintSolid {
			ps.Stroke.Color = gradient.ApplyOpacity(colors.Uniform(pp.Color), pp.Opacity)
		} else {
			pv.StrokeStops = pp.Stops
			pv.SelectStrokeGrad()
		}
		ps.Stroke.Opacity = pp.Opacity
	}
	pv.Update()
}
