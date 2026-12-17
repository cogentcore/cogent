// Copyright (c) 2021, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package canvas

import (
	"fmt"
	"image"
	"slices"

	"cogentcore.org/cogent/canvas/cicons"
	"cogentcore.org/core/core"
	"cogentcore.org/core/cursors"
	"cogentcore.org/core/events"
	"cogentcore.org/core/events/key"
	"cogentcore.org/core/math32"
	"cogentcore.org/core/paint/ppath"
	"cogentcore.org/core/styles"
	"cogentcore.org/core/svg"
	"cogentcore.org/core/tree"
)

// PathNode is info about each node in a path that is being edited
type PathNode struct {
	// path command using sprite encoding
	Cmd Sprites

	// CmdPath command using ppath float32 encoding
	CmdPath float32

	// index of start of command in path
	Index int

	// logical index of point within current command (0 = first point, etc)
	PtIndex int

	// original data points:
	Start, End, Cp1, Cp2 math32.Vector2

	// transformed to scene coordinates:
	TStart, TEnd, TCp1, TCp2 math32.Vector2

	// Arc is the arc of an arc segment (SpArcTo), whose middle is Cp1.
	Arc arcSeg
}

// EndIndex returns the exclusive index for the end of this command:
// Index + CmdLen for this command.
func (pn *PathNode) EndIndex() int {
	return pn.Index + ppath.CmdLen(pn.CmdPath)
}

// PathNodes returns the PathNode data for given svg.Path.
func (sv *SVG) PathNodes(path *svg.Path) []*PathNode {
	xf := path.ParentTransform(true) // include self
	pts := path.Data
	pns := make([]*PathNode, 0)
	pti := 0
	for scan := pts.Scanner(); scan.Scan(); {
		cmd := scan.Cmd()
		end := scan.End()
		start := scan.Start()
		tend := xf.MulPoint(end)
		tstart := xf.MulPoint(start)

		pn := &PathNode{CmdPath: cmd, Index: scan.Index(), PtIndex: pti, Start: start, End: end, TStart: tstart, TEnd: tend}
		pns = append(pns, pn)
		pti++

		switch cmd {
		case ppath.MoveTo:
			pn.Cmd = SpMoveTo
		case ppath.LineTo:
			pn.Cmd = SpLineTo
		case ppath.QuadTo:
			pn.Cmd = SpQuadTo
			pn.Cp1 = scan.CP1()
			pn.TCp1 = xf.MulPoint(pn.Cp1)
		case ppath.CubeTo:
			pn.Cmd = SpCubeTo
			pn.Cp1 = scan.CP1()
			pn.Cp2 = scan.CP2()
			pn.TCp1 = xf.MulPoint(pn.Cp1)
			pn.TCp2 = xf.MulPoint(pn.Cp2)
		case ppath.ArcTo:
			pn.Cmd = SpArcTo
			rx, ry, phi, large, sweep := scan.Arc()
			pn.Arc = arcSeg{Start: start, End: end, Rx: rx, Ry: ry, Phi: phi, Large: large, Sweep: sweep}
			pn.Cp1 = pn.Arc.mid()
			pn.TCp1 = xf.MulPoint(pn.Cp1)
		case ppath.Close:
			pn.Cmd = SpClose
		}
		// fmt.Println(pti-1, pn.Cmd, end)
	}
	return pns
}

func (sv *SVG) UpdateNodeSprites() {
	es := sv.EditState()
	path := es.ActivePath
	if path == nil || tree.IsNil(path) {
		sv.RemoveNodeSprites()
		return
	}

	prvn := es.NNodeSprites
	sprites := sv.SpritesLock()

	es.PathNodes = sv.PathNodes(path)
	es.NodeTypes = pathNodeTypes(path, es.PathNodes)
	es.NNodeSprites = len(es.PathNodes)
	es.ActivePath = path

	for i, pn := range es.PathNodes {
		if pn.Cmd == SpClose { // at the start of its subpath: moved with it
			InactivateNodePoint(sprites, i)
			continue
		}
		// a node that closes its subpath on its start is the same node as
		// the start, which has the handle, and selects it
		selIdx := i
		if st := closingStart(es.PathNodes, i); st >= 0 {
			selIdx = st
			sprites.InactivateSpriteNoLock(SpriteName(SpNodePoint, SpNone, i))
		}
		ept := pn.TEnd.ToPoint()
		if selIdx == i {
			sp := sv.Sprite(SpNodePoint, pn.Cmd, i, image.Point{}, func(sp *core.Sprite) {
				sp.On(events.MouseEnter, func(e events.Event) {
					es.NodeHover = i
					e.SetHandled()
					sv.NeedsRender()
				})
				sp.On(events.MouseLeave, func(e events.Event) {
					es.NodeHover = -1
					e.SetHandled()
					sv.NeedsRender()
				})
				sp.OnClick(func(e events.Event) {
					e.SetHandled()
					if es.Tool == BezierTool {
						if i == 0 {
							sv.CloseActivePath(e.HasAnyModifier(key.Alt))
						} else if i == len(es.PathNodes)-1 {
							sv.EndActivePath()
						}
						return
					}
					es.NodeSelectAction(i, e.SelectMode())
					sv.UpdateView()
				})
				sp.OnSlideStart(func(e events.Event) {
					if es.Tool == BezierTool {
						e.SetHandled()
						return
					}
					if len(es.NodeSelect) == 0 {
						es.SelectNode(i)
					} else if !e.HasAnyModifier(key.Shift, key.Meta) && len(es.NodeSelect) == 1 && !es.NodeIsSelected(i) {
						es.ResetSelectedNodes()
						es.SelectNode(i)
					}
					es.DragNodeStart(e.Pos())
					es.PathNodesOrig = sv.PathNodes(es.ActivePath)
					sv.Styles.Cursor = cursors.Move
					sv.NeedsRender()
					e.SetHandled()
				})
				sp.OnSlideMove(func(e events.Event) {
					if es.Tool == BezierTool {
						e.SetHandled()
						return
					}
					sv.SpriteNodeDrag(i, e)
					sv.Styles.Cursor = cursors.Move
					e.SetHandled()
				})
				sp.OnSlideStop(func(e events.Event) {
					if es.Tool == BezierTool {
						sv.InactivateAlignSprites()
						e.SetHandled()
						return
					}
					sv.ManipDone()
					e.SetHandled()
				})
			})
			sv.SetSpritePos(sp, ept.X, ept.Y)
		}

		ctrlEvents := func(sp *core.Sprite, i int, ctyp Sprites) {
			sp.On(events.MouseEnter, func(e events.Event) {
				es.CtrlHover = i
				es.CtrlHoverType = ctyp
				e.SetHandled()
				sv.NeedsRender()
			})
			sp.On(events.MouseLeave, func(e events.Event) {
				es.CtrlHover = -1
				e.SetHandled()
				sv.NeedsRender()
			})
			sp.OnSlideStart(func(e events.Event) {
				es.DragCtrlStart(e.Pos(), i, ctyp)
				es.PathNodesOrig = sv.PathNodes(es.ActivePath)
				sv.NeedsRender()
				sv.Styles.Cursor = cursors.Move
				e.SetHandled()
			})
			sp.OnSlideMove(func(e events.Event) {
				sv.SpriteCtrlDrag(i, ctyp, e)
				sv.Styles.Cursor = cursors.Move
				e.SetHandled()
			})
			sp.OnSlideStop(func(e events.Event) {
				es.CtrlDragIndex = -1
				sv.ManipDone()
				e.SetHandled()
			})
		}

		InactivateNodeCtrls(sprites, i)
		if es.Tool == BezierTool {
			if i == len(es.PathNodes)-1 {
				sv.UpdateLineAddSprite()
			}
		} else {
			// the handles of a curve are shown when its end is selected, and
			// its first handle when its start is too: the handle after it
			_, isSel := es.NodeSelect[selIdx]
			startSel := false
			if i > 0 {
				prev := i - 1
				if st := closingStart(es.PathNodes, prev); st >= 0 {
					prev = st
				}
				_, startSel = es.NodeSelect[prev]
			}
			if isSel || (startSel && (pn.Cmd == SpCubeTo || pn.Cmd == SpQuadTo)) {
				switch pn.Cmd {
				case SpQuadTo:
					sp1 := sv.Sprite(SpNodeCtrl, SpQuad1, i, ept, func(sp *core.Sprite) {
						ctrlEvents(sp, i, SpQuad1)
					})
					sp1.Properties["nodePoint"] = ept
					sv.SetSpritePos(sp1, int(pn.TCp1.X), int(pn.TCp1.Y))
				case SpCubeTo:
					spt := pn.TStart.ToPoint()
					sp1 := sv.Sprite(SpNodeCtrl, SpCube1, i, spt, func(sp *core.Sprite) {
						ctrlEvents(sp, i, SpCube1)
					})
					sp1.Properties["nodePoint"] = spt
					sv.SetSpritePos(sp1, int(pn.TCp1.X), int(pn.TCp1.Y))
					if !isSel {
						break
					}
					sp2 := sv.Sprite(SpNodeCtrl, SpCube2, i, ept, func(sp *core.Sprite) {
						ctrlEvents(sp, i, SpCube2)
					})
					sp2.Properties["nodePoint"] = ept
					sv.SetSpritePos(sp2, int(pn.TCp2.X), int(pn.TCp2.Y))
				case SpArcTo: // its middle, which bends it
					mpt := pn.TCp1.ToPoint()
					sp1 := sv.Sprite(SpNodeCtrl, SpArc1, i, mpt, func(sp *core.Sprite) {
						ctrlEvents(sp, i, SpArc1)
					})
					sp1.Properties["nodePoint"] = mpt
					sv.SetSpritePos(sp1, mpt.X, mpt.Y)
				}
			}
		}
	}

	// remove extra
	for i := es.NNodeSprites; i < prvn; i++ {
		InactivateNodePoint(sprites, i)
	}
	sprites.Unlock()
	sv.restyleNodeToolbar()
}

// restyleNodeToolbar restyles the toolbar of the node tool when the
// selection of nodes changed, which enables its buttons for them.
func (sv *SVG) restyleNodeToolbar() {
	es := sv.EditState()
	sel := fmt.Sprint(es.NodeSelectedList())
	if sel == es.nodeSelShown || sv.Canvas.modalTools == nil {
		return
	}
	es.nodeSelShown = sel
	sv.Canvas.modalTools.Restyle()
}

func (sv *SVG) UpdateLineAddSprite() {
	es := sv.EditState()
	np := len(es.PathNodes)
	if np == 0 {
		return
	}
	pn := es.PathNodes[np-1]
	ept := pn.TEnd.ToPoint()
	sp := sv.Sprite(SpLineAdd, SpNone, 0, ept, nil)
	sp.Properties["lastPoint"] = ept
	sv.SetSpritePos(sp, es.DrawSnapPos.X, es.DrawSnapPos.Y)
}

func InactivateNodePoint(sprites *core.Sprites, i int) {
	sprites.InactivateSpriteNoLock(SpriteName(SpNodePoint, SpNone, i))
	InactivateNodeCtrls(sprites, i)
}

func InactivateNodeCtrls(sprites *core.Sprites, i int) {
	sprites.InactivateSpriteNoLock(SpriteName(SpNodeCtrl, SpQuad1, i))
	sprites.InactivateSpriteNoLock(SpriteName(SpNodeCtrl, SpCube1, i))
	sprites.InactivateSpriteNoLock(SpriteName(SpNodeCtrl, SpCube2, i))
	sprites.InactivateSpriteNoLock(SpriteName(SpNodeCtrl, SpArc1, i))
	sprites.InactivateSpriteNoLock(SpriteName(SpLineAdd, SpNone, 0))
}

func (sv *SVG) RemoveNodeSprites() {
	es := sv.EditState()
	sprites := sv.SpritesLock()
	for i := 0; i < es.NNodeSprites; i++ {
		InactivateNodePoint(sprites, i)
	}
	es.NNodeSprites = 0
	es.PathNodes = nil
	es.NodeTypes = nil
	es.ActivePath = nil
	es.PathNodesOrig = nil
	es.CtrlDragIndex = -1
	es.NodeHover = -1
	es.CtrlHover = -1
	sprites.Unlock()
}

// DrawPoint updates the DrawPos and DrawSnapPos from event position.
// Returns the DrawSnapPos, which is the point to use for drawing.
func (sv *SVG) DrawPoint(e events.Event) image.Point {
	es := sv.EditState()
	spt := math32.FromPoint(es.DrawStartPos)
	mpt := math32.FromPoint(e.Pos())
	if e.HasAnyModifier(key.Control) {
		mpt, _ = sv.ConstrainPoint(spt, mpt)
	}
	es.DrawPos = mpt.ToPointRound()
	es.DrawSnapPos = es.DrawPos
	if Settings.SnapNodes {
		sprites := sv.SpritesLock()
		sv.InactivateSprites(SpAlignMatch)
		es.DrawSnapPos = sv.SnapPoint(mpt).ToPointRound()
		sprites.Unlock()
	}
	return es.DrawSnapPos
}

// SpriteNodeDrag processes a mouse node drag event on a path node sprite
func (sv *SVG) SpriteNodeDrag(idx int, e events.Event) {
	es := sv.EditState()
	sprites := sv.SpritesLock()
	sv.ManipStartInDrag(NodeMove, es.ActivePath.Name)
	es.ConstrainPoint = true
	spt, _, dv := sv.DragDelta(e, true)

	pointOnly := e.HasAnyModifier(key.Alt)
	dxf := es.ActivePath.DeltaTransform(dv, math32.Vector2{X: 1, Y: 1}, 0, spt)

	for i := range es.NodeSelect {
		sv.PathNodeMove(i, pointOnly, dv, dxf)
	}
	fitArcRadii(es.ActivePath.Data, es.PathNodesOrig)
	for i := range es.NodeSelect {
		pn := es.PathNodes[i]
		nwc := pn.TEnd.Add(dv).ToPoint()
		spnm := SpriteName(SpNodePoint, SpNone, i)
		sp, _ := sprites.SpriteByNameNoLock(spnm)
		sv.SetSpritePos(sp, nwc.X, nwc.Y)

		switch pn.Cmd {
		case SpQuadTo:
			if sp1, ok := sprites.SpriteByNameNoLock(SpriteName(SpNodeCtrl, SpQuad1, i)); ok {
				sp1.Properties["nodePoint"] = nwc
			}
		case SpCubeTo:
			if sp2, ok := sprites.SpriteByNameNoLock(SpriteName(SpNodeCtrl, SpCube2, i)); ok {
				sp2.Properties["nodePoint"] = nwc
			}
		}
		// next node is using us as a start
		if sp1, ok := sprites.SpriteByNameNoLock(SpriteName(SpNodeCtrl, SpCube1, i+1)); ok {
			sp1.Properties["nodePoint"] = nwc
		}
	}

	sprites.Unlock()
	sv.UpdateView()
}

// SpriteCtrlDrag processes a mouse node drag event on a path control sprite
func (sv *SVG) SpriteCtrlDrag(idx int, ctyp Sprites, e events.Event) {
	es := sv.EditState()
	sprites := sv.SpritesLock()
	sv.ManipStartInDrag(CtrlMove, es.ActivePath.Name)

	es.ConstrainPoint = true
	spt, _, dv := sv.DragDelta(e, true)
	dxf := es.ActivePath.DeltaTransform(dv, math32.Vector2{X: 1, Y: 1}, 0, spt)

	pos := sv.PathCtrlMove(idx, ctyp, dxf)
	nwc := pos.Add(dv)
	opp, moved := sv.alignOppositeHandle(idx, ctyp) // of a smooth node
	if ctyp == SpCube1 || ctyp == SpCube2 {         // where it is (on a line)
		xf := es.ActivePath.ParentTransform(true)
		nwc = xf.MulPoint(handlePos(es.ActivePath, es.PathNodesOrig, handleRef{node: idx, typ: ctyp}))
		if moved {
			if osp, ok := sprites.SpriteByNameNoLock(SpriteName(SpNodeCtrl, opp.typ, opp.node)); ok {
				op := xf.MulPoint(opp.pos)
				sv.SetSpritePos(osp, int(op.X), int(op.Y))
			}
		}
	}
	spnm := SpriteName(SpNodeCtrl, ctyp, idx)
	sp, _ := sprites.SpriteByNameNoLock(spnm)
	sv.SetSpritePos(sp, int(nwc.X), int(nwc.Y))

	sprites.Unlock()
	sv.UpdateView()
}

// PathNodeMove moves given node index by given delta transform.
// pointOnly = true moves just the end point, otherwise all move.
func (sv *SVG) PathNodeMove(pidx int, pointOnly bool, dv math32.Vector2, dxf math32.Matrix2) {
	es := sv.EditState()
	sprites := sv.SpritesNoLock()
	path := es.ActivePath
	pn := es.PathNodesOrig[pidx]
	_, isSel := es.NodeSelect[pidx]
	end := dxf.MulPoint(pn.End)
	switch pn.Cmd {
	case SpMoveTo:
		path.Data[pn.Index+1] = end.X
		path.Data[pn.Index+2] = end.Y
		// the close of its subpath, if any, ends at its start
		for _, cn := range es.PathNodesOrig[pidx+1:] {
			if cn.Cmd == SpMoveTo {
				break
			}
			if cn.Cmd == SpClose {
				path.Data[cn.Index+1] = end.X
				path.Data[cn.Index+2] = end.Y
				break
			}
		}
		if j := closingNode(es.PathNodesOrig, pidx); j >= 0 { // the same node
			sv.moveClosingNode(j, pointOnly, isSel, dv, dxf)
		}
	case SpLineTo:
		path.Data[pn.Index+1] = end.X
		path.Data[pn.Index+2] = end.Y
	case SpArcTo: // its ellipse is kept, as far as it reaches
		path.Data[pn.Index+5] = end.X
		path.Data[pn.Index+6] = end.Y
	case SpClose: // moved with the start of its subpath
	case SpQuadTo:
		path.Data[pn.Index+3] = end.X
		path.Data[pn.Index+4] = end.Y
		if !pointOnly && isSel {
			cp1 := dxf.MulPoint(pn.Cp1)
			path.Data[pn.Index+1] = cp1.X
			path.Data[pn.Index+2] = cp1.Y
			if sp1, ok := sprites.SpriteByNameNoLock(SpriteName(SpNodeCtrl, SpQuad1, pidx)); ok {
				sv.SetSpritePos(sp1, int(pn.TCp1.X+dv.X), int(pn.TCp1.Y+dv.Y))
			}
		}
	case SpCubeTo:
		path.Data[pn.Index+5] = end.X
		path.Data[pn.Index+6] = end.Y
		if !pointOnly && isSel {
			cp2 := dxf.MulPoint(pn.Cp2)
			path.Data[pn.Index+3] = cp2.X
			path.Data[pn.Index+4] = cp2.Y
			if sp2, ok := sprites.SpriteByNameNoLock(SpriteName(SpNodeCtrl, SpCube2, pidx)); ok {
				sv.SetSpritePos(sp2, int(pn.TCp2.X+dv.X), int(pn.TCp2.Y+dv.Y))
			}
		}
	}
	if pointOnly || !isSel || pidx+1 >= len(es.PathNodes) {
		return
	}
	// update next node control point b/c it uses start which is this guy
	pidx++
	pn = es.PathNodesOrig[pidx]
	if pn.Cmd != SpCubeTo {
		return
	}
	cp1 := dxf.MulPoint(pn.Cp1)
	path.Data[pn.Index+1] = cp1.X
	path.Data[pn.Index+2] = cp1.Y
	sp1, ok := sprites.SpriteByNameNoLock(SpriteName(SpNodeCtrl, SpCube1, pidx))
	if ok {
		sv.SetSpritePos(sp1, int(pn.TCp1.X+dv.X), int(pn.TCp1.Y+dv.Y))
	}
}

// fitArcRadii sets the radii of the arcs of the given path data, whose
// nodes have been moved from orig, to their radii in orig, scaled up as
// needed to reach from their start to their end, as SVG does for arcs
// that do not reach. The data of a path must have arcs that reach (as
// [ppath.Path.ArcTo] makes them), or they are drawn wrongly.
func fitArcRadii(p ppath.Path, orig []*PathNode) {
	for _, pn := range orig {
		if pn.Cmd != SpArcTo || pn.Index < 3 {
			continue
		}
		i := pn.Index
		start := math32.Vec2(p[i-3], p[i-2]) // the end of the previous command
		end := math32.Vec2(p[i+5], p[i+6])
		rx, ry := pn.Arc.Rx, pn.Arc.Ry
		if lambda := ppath.EllipseRadiiCorrection(start, rx, ry, pn.Arc.Phi, end); lambda > 1 {
			rx *= lambda
			ry *= lambda
		}
		p[i+1], p[i+2] = rx, ry
	}
}

// PathCtrlMove moves given node control point index by given delta transform.
// returns scene position of given point.
func (sv *SVG) PathCtrlMove(pidx int, ctyp Sprites, dxf math32.Matrix2) math32.Vector2 {
	es := sv.EditState()
	path := es.ActivePath
	pn := es.PathNodesOrig[pidx]
	switch ctyp {
	case SpQuad1, SpCube1:
		cp1 := dxf.MulPoint(pn.Cp1)
		path.Data[pn.Index+1] = cp1.X
		path.Data[pn.Index+2] = cp1.Y
		return pn.TCp1
	case SpCube2:
		cp2 := dxf.MulPoint(pn.Cp2)
		path.Data[pn.Index+3] = cp2.X
		path.Data[pn.Index+4] = cp2.Y
		return pn.TCp2
	case SpArc1: // the arc through the moved middle, of the same proportions
		if na, ok := pn.Arc.through(dxf.MulPoint(pn.Cp1)); ok {
			na.setData(path.Data, pn.Index)
		}
		return pn.TCp1
	}
	return math32.Vector2{}
}

// nodeEnabledStyler sets the given widget to only be enabled when
// in NodeTool mode.
func (cv *Canvas) nodeEnabledStyler(w core.Widget) {
	es := &cv.EditState
	w.AsWidget().FirstStyler(func(s *styles.Style) {
		s.SetEnabled(es.Tool == NodeTool)
	})
}

// nodeSelectEnabledStyler sets the given widget to only be enabled when
// there is a node selected.
func (cv *Canvas) nodeSelectEnabledStyler(w core.Widget) {
	es := &cv.EditState
	w.AsWidget().FirstStyler(func(s *styles.Style) {
		s.SetEnabled(es.Tool == NodeTool && es.HasNodeSelected())
	})
}

func (cv *Canvas) MakeNodeToolbar(p *tree.Plan) {
	es := &cv.EditState
	tree.Add(p, func(w *core.Switch) {
		core.Bind(&Settings.SnapNodes, w)
		w.SetText("Snap nodes").SetTooltip("Snap movement and sizing of nodes, using overall snap settings")
	})
	tree.Add(p, func(w *core.Separator) {})

	tree.Add(p, func(w *core.FuncButton) {
		cv.nodeEnabledStyler(w)
		w.SetFunc(cv.InsertLineNode).SetIcon(cicons.NodeAdd).SetText("Line")
	})
	tree.Add(p, func(w *core.FuncButton) {
		cv.nodeEnabledStyler(w)
		w.SetFunc(cv.InsertCubicNode).SetIcon(cicons.NodeAdd).SetText("Curve")
	})
	tree.Add(p, func(w *core.FuncButton) {
		cv.nodeSelectEnabledStyler(w)
		w.SetFunc(cv.InsertBreak).SetIcon(cicons.NodeBreak).SetText("Break")
	})
	tree.Add(p, func(w *core.FuncButton) {
		cv.nodeSelectEnabledStyler(w)
		w.SetFunc(cv.NodeDelete).SetIcon(cicons.NodeDelete).SetText("Delete")
	})
	tree.Add(p, func(w *core.FuncButton) {
		cv.nodeSelectEnabledStyler(w)
		w.SetFunc(cv.NodeToLine).SetIcon(cicons.NodeAdd).SetText("To line")
		w.SetTooltip("Make the segments to the selected nodes lines")
	})
	tree.Add(p, func(w *core.FuncButton) {
		cv.nodeSelectEnabledStyler(w)
		w.SetFunc(cv.NodeReplaceCubic).SetIcon(cicons.NodeAdd).SetText("To curve")
		w.SetTooltip("Make the segments to the selected nodes curves (of the same shape, for arcs)")
	})
	tree.Add(p, func(w *core.FuncButton) {
		w.FirstStyler(func(s *styles.Style) {
			s.SetEnabled(es.Tool == NodeTool && cv.joinEnabled())
		})
		w.SetFunc(cv.JoinNodes).SetIcon(cicons.NodeJoin).SetText("Join")
		w.SetTooltip("Join the two selected end nodes into one, halfway between them: the ends of one subpath close it")
	})
	tree.Add(p, func(w *core.FuncButton) {
		w.FirstStyler(func(s *styles.Style) {
			s.SetEnabled(es.Tool == NodeTool && cv.joinEnabled())
		})
		w.SetFunc(cv.JoinWithSegment).SetIcon(cicons.NodeJoin).SetText("Join with line")
		w.SetTooltip("Join the two selected end nodes with a line: the ends of one subpath close it")
	})
	tree.Add(p, func(w *core.Separator) {})
	tree.Add(p, func(w *core.FuncButton) {
		cv.nodeSelectEnabledStyler(w)
		w.SetFunc(cv.NodeCusp).SetIcon(cicons.NodeCusp).SetText("Cusp")
		w.SetTooltip("Make the selected nodes corners, whose handles move apart")
	})
	tree.Add(p, func(w *core.FuncButton) {
		cv.nodeSelectEnabledStyler(w)
		w.SetFunc(cv.NodeSmooth).SetIcon(cicons.NodeSmooth).SetText("Smooth")
		w.SetTooltip("Make the selected nodes smooth: their handles are on a line through them, which moving one of them keeps")
	})
	tree.Add(p, func(w *core.FuncButton) {
		cv.nodeSelectEnabledStyler(w)
		w.SetFunc(cv.NodeSymmetric).SetIcon(cicons.NodeSymmetric).SetText("Symmetric")
		w.SetTooltip("Make the selected nodes smooth, with handles of the same length, which moving one of them keeps")
	})
}

////////  Actions

// InsertLineNode inserts a LineTo node into current active path:
// If no selection: at end, otherwise after first selected node.
func (cv *Canvas) InsertLineNode() { //types:add
	cv.NodeInsert(SpLineTo)
}

// InsertCubicNode inserts a cubic node into current active path:
// If no selection: at end, otherwise after first selected node.
func (cv *Canvas) InsertCubicNode() { //types:add
	cv.NodeInsert(SpCubeTo)
}

// InsertBreak inserts a break (move) into current active path:
// If no selection: at end, otherwise after first selected node.
func (cv *Canvas) InsertBreak() { //types:add
	cv.NodeInsert(SpMoveTo)
}

// NodeReplaceCubic replaces selected non-cubic nodes with cubic ones
// into current active path
func (cv *Canvas) NodeReplaceCubic() { //types:add
	cv.NodeReplace(SpCubeTo)
}

// NodeDelete deletes the selected node(s) from current active path.
func (cv *Canvas) NodeDelete() { //types:add
	es := &cv.EditState
	sv := cv.SVG
	sls := es.NodeSelectedList()
	n := len(sls)
	if n == 0 {
		return
	}
	sv.UndoSave("NodeDelete", "")
	for i := n - 1; i >= 0; i-- {
		idx := sls[i]
		sv.NodeDelete(idx)
	}
	es.ResetSelectedNodes()
	if sv.pathNodeCount(es.ActivePath) < 2 { // it would draw nothing
		sv.EndActivePath()
		return
	}
	sv.UpdateView()
}

// NodeInsert inserts a node of given type into current active path:
// If no selection: at end, otherwise after first selected node.
func (cv *Canvas) NodeInsert(ntyp Sprites) {
	es := &cv.EditState
	sv := cv.SVG
	if es.ActivePath == nil {
		return
	}
	sv.UndoSave("NodeInsert", ntyp.String())
	sls := es.NodeSelectedList()
	nsel := len(sls)
	if nsel == 0 {
		sv.NodeAppend(ntyp)
		return
	}
	sv.NodeInsert(ntyp, sls[0])
	sv.UpdateView()
}

// NodeReplace replaces current node with new one of given type
// into current active path.
func (cv *Canvas) NodeReplace(ntyp Sprites) {
	es := &cv.EditState
	sv := cv.SVG
	if es.ActivePath == nil {
		return
	}
	sls := es.NodeSelectedList()
	n := len(sls)
	if n == 0 {
		return
	}
	sv.UndoSave("NodeReplace", ntyp.String())
	for i := n - 1; i >= 0; i-- {
		idx := sls[i]
		sv.NodeReplace(ntyp, idx)
	}
	sv.UpdateView()
}

func (sv *SVG) NodeAdd(ntyp Sprites, p ppath.Path, end, start math32.Vector2) ppath.Path {
	es := sv.EditState()
	path := es.ActivePath
	xf := path.ParentTransform(true).Inverse()
	lend := xf.MulPoint(end)
	lstart := xf.MulPoint(start)
	del := lend.Sub(lstart)
	switch ntyp {
	case SpClose:
		p.Close()
	case SpMoveTo:
		p.MoveTo(lend.X, lend.Y)
	case SpLineTo:
		p.LineTo(lend.X, lend.Y)
	case SpQuadTo:
		cp1 := lend.Add(del.MulScalar(0.25))
		p.QuadTo(cp1.X, cp1.Y, lend.X, lend.Y)
	case SpCubeTo:
		p = smoothCubeTo(p, lstart, lend)
	}
	return p
}

// smoothCubeTo adds a cubic Bezier curve from start, the end of the path,
// to end, with a smooth node at start: its control points there are on
// the line through it parallel to the one from the node before it to end
// (as in a Catmull-Rom spline), a third of the length of the curve on each
// side away from it, and the control point of the curve before it is set
// to match. After a line, the curve continues it. The control point at
// end points to start, until a curve after it is added.
func smoothCubeTo(p ppath.Path, start, end math32.Vector2) ppath.Path {
	del := end.Sub(start)
	cp1 := start.Add(del.MulScalar(1.0 / 3))
	cp2 := end.Sub(del.MulScalar(1.0 / 3))
	n := len(p)
	if n == 0 {
		return cubeTo(p, cp1, cp2, end)
	}
	last := p[n-1]
	i := n - ppath.CmdLen(last) // the start of the last command
	if (last != ppath.CubeTo && last != ppath.LineTo) || i < 3 {
		return cubeTo(p, cp1, cp2, end)
	}
	prev := math32.Vec2(p[i-3], p[i-2]) // the node before start
	dir := end.Sub(prev)
	if last == ppath.LineTo {
		dir = start.Sub(prev)
	}
	if dir.Length() == 0 {
		return cubeTo(p, cp1, cp2, end)
	}
	dir = dir.Normal()
	cp1 = start.Add(dir.MulScalar(del.Length() / 3))
	if last == ppath.CubeTo {
		pcp2 := start.Sub(dir.MulScalar(start.Sub(prev).Length() / 3))
		p[n-5], p[n-4] = pcp2.X, pcp2.Y
	}
	return cubeTo(p, cp1, cp2, end)
}

// cubeTo adds a cubic Bezier curve to the path, which stays one even when
// its control points are on the line between its ends, so that they can be
// moved: [ppath.Path.CubeTo] makes a line of it then.
func cubeTo(p ppath.Path, cp1, cp2, end math32.Vector2) ppath.Path {
	return append(p, ppath.CubeTo, cp1.X, cp1.Y, cp2.X, cp2.Y, end.X, end.Y, ppath.CubeTo)
}

func (sv *SVG) NodeAppend(ntyp Sprites) {
	es := sv.EditState()
	var end, start math32.Vector2
	np := len(es.PathNodes)
	ctr := math32.FromPoint(sv.SVG.Geom.Size).MulScalar(0.5)
	switch np {
	case 0:
		end = math32.FromPoint(sv.SVG.Geom.Pos).Add(ctr)
		start = end.Add(ctr.MulScalar(0.1))
	case 1:
		start = es.PathNodes[np-1].TEnd
		end = start.Add(ctr.MulScalar(0.1))
	default:
		start = es.PathNodes[np-1].TEnd
		del := start.Sub(es.PathNodes[np-2].TEnd)
		end = start.Add(del)
	}
	path := es.ActivePath
	path.Data = sv.NodeAdd(ntyp, path.Data, end, start)
}

func (sv *SVG) NodeInsert(ntyp Sprites, idx int) {
	es := sv.EditState()
	np := len(es.PathNodes)
	if idx >= np-1 {
		sv.NodeAppend(ntyp)
		return
	}
	snd := es.PathNodes[idx]
	nnd := es.PathNodes[idx+1]
	path := es.ActivePath
	if nnd.Cmd == SpArcTo { // the arc in two, at its middle: the same shape
		h1, h2 := nnd.Arc.split()
		rest := path.Data[nnd.EndIndex():].Clone()
		sp := h2.appendTo(h1.appendTo(path.Data[:nnd.Index]))
		path.Data = append(sp, rest...)
		return
	}
	start := snd.TEnd
	end := nnd.TEnd
	del := end.Sub(start)
	mid := start.Add(del.MulScalar(0.5))
	sp := path.Data[:nnd.Index]
	rest := path.Data[nnd.Index:].Clone()
	sp = sv.NodeAdd(ntyp, sp, mid, start)
	path.Data = append(sp, rest...)
}

func (sv *SVG) NodeReplace(ntyp Sprites, idx int) {
	es := sv.EditState()
	path := es.ActivePath
	snd := es.PathNodes[idx]
	if snd.Cmd == ntyp {
		return
	}
	if snd.Cmd == SpArcTo && ntyp == SpCubeTo { // curves of the same shape
		rest := path.Data[snd.EndIndex():].Clone()
		sp := append(path.Data[:snd.Index], snd.Arc.cubics()...)
		path.Data = append(sp, rest...)
		return
	}
	start := snd.TStart
	end := snd.TEnd
	sp := path.Data[:snd.Index]
	rest := path.Data[snd.EndIndex():].Clone()
	sp = sv.NodeAdd(ntyp, sp, end, start)
	path.Data = append(sp, rest...)
}

// NodeDelete deletes node from active path at given index.
// The node after a deleted MoveTo starts its subpath instead.
func (sv *SVG) NodeDelete(idx int) {
	es := sv.EditState()
	pns := es.PathNodes
	if j := closingNode(pns, idx); j >= 0 { // the same node as the start
		es.ActivePath.Data = slices.Delete(es.ActivePath.Data, pns[j].Index, pns[j].EndIndex())
		pns = sv.PathNodes(es.ActivePath)
	}
	pn := pns[idx]
	p := es.ActivePath.Data
	end := pn.EndIndex()
	if pn.Cmd == SpMoveTo && idx+1 < len(pns) {
		switch nx := pns[idx+1]; nx.Cmd {
		case SpClose: // nothing left of the subpath
			end = nx.EndIndex()
		case SpMoveTo:
		default: // the next node starts the subpath
			move := []float32{ppath.MoveTo, nx.End.X, nx.End.Y, ppath.MoveTo}
			p = slices.Replace(p, nx.Index, nx.EndIndex(), move...)
		}
	}
	es.ActivePath.Data = slices.Delete(p, pn.Index, end)
	es.PathNodes = sv.PathNodes(es.ActivePath)
}

// closingNode returns the index of the node that ends the subpath started
// by the node at index i on its start, just before the close of the
// subpath, which is the same node as the start, or -1 if there is none.
func closingNode(pns []*PathNode, i int) int {
	if i >= len(pns) || pns[i].Cmd != SpMoveTo {
		return -1
	}
	for j := i + 1; j < len(pns); j++ {
		switch pns[j].Cmd {
		case SpMoveTo:
			return -1
		case SpClose:
			if j-1 > i && pns[j-1].End.Sub(pns[i].End).Length() < 1.0e-3 {
				return j - 1
			}
			return -1
		}
	}
	return -1
}

// closingStart returns the index of the start of the subpath that the node
// at index j closes on its start, as the same node, or -1 if it does not.
func closingStart(pns []*PathNode, j int) int {
	if j+1 >= len(pns) || pns[j+1].Cmd != SpClose {
		return -1
	}
	for i := j - 1; i >= 0; i-- {
		if pns[i].Cmd == SpMoveTo {
			if closingNode(pns, i) == j {
				return i
			}
			return -1
		}
	}
	return -1
}

// moveClosingNode moves the node at index j, which closes its subpath on its
// start, with the start, by the given delta transform, as PathNodeMove.
func (sv *SVG) moveClosingNode(j int, pointOnly, isSel bool, dv math32.Vector2, dxf math32.Matrix2) {
	es := sv.EditState()
	path := es.ActivePath
	pn := es.PathNodesOrig[j]
	end := dxf.MulPoint(pn.End)
	switch pn.Cmd {
	case SpLineTo:
		path.Data[pn.Index+1] = end.X
		path.Data[pn.Index+2] = end.Y
	case SpArcTo:
		path.Data[pn.Index+5] = end.X
		path.Data[pn.Index+6] = end.Y
	case SpQuadTo:
		path.Data[pn.Index+3] = end.X
		path.Data[pn.Index+4] = end.Y
	case SpCubeTo:
		path.Data[pn.Index+5] = end.X
		path.Data[pn.Index+6] = end.Y
		if !pointOnly && isSel {
			cp2 := dxf.MulPoint(pn.Cp2)
			path.Data[pn.Index+3] = cp2.X
			path.Data[pn.Index+4] = cp2.Y
			if sp2, ok := sv.SpritesNoLock().SpriteByNameNoLock(SpriteName(SpNodeCtrl, SpCube2, j)); ok {
				sv.SetSpritePos(sp2, int(pn.TCp2.X+dv.X), int(pn.TCp2.Y+dv.Y))
			}
		}
	}
}

// pathNodeCount returns the number of nodes of the given path, other than
// closes and nodes that close a subpath on its start (the same node).
func (sv *SVG) pathNodeCount(path *svg.Path) int {
	n := 0
	pns := sv.PathNodes(path)
	for i, pn := range pns {
		if pn.Cmd != SpClose && closingStart(pns, i) < 0 {
			n++
		}
	}
	return n
}

// EndActivePath ends the drawing or editing of the active path, deleting
// it if it has fewer than 2 nodes, which would draw nothing.
func (sv *SVG) EndActivePath() {
	es := sv.EditState()
	ap := es.ActivePath
	if ap == nil {
		return
	}
	es.ActivePath = nil
	es.PathNodes = nil
	if sv.pathNodeCount(ap) < 2 {
		es.ResetSelected()
		ap.AsTree().Delete()
		sv.Canvas.UpdateTree()
	}
	sv.UpdateView()
}

// CancelActivePath deletes the active path being drawn with the bezier
// tool, which stays the tool, to draw another one.
func (sv *SVG) CancelActivePath() {
	es := sv.EditState()
	ap := es.ActivePath
	if ap == nil {
		return
	}
	sv.RemoveNodeSprites() // and the line to the next node
	es.ResetSelected()
	ap.AsTree().Delete()
	sv.Canvas.UpdateTree()
	sv.UpdateView()
}

// CloseActivePath closes the active path drawn with the bezier tool and
// ends its drawing. If smooth, it is closed by a curve, with smooth nodes
// at both of its ends, and otherwise by a line.
func (sv *SVG) CloseActivePath(smooth bool) {
	es := sv.EditState()
	ap := es.ActivePath
	if ap == nil {
		return
	}
	pns := sv.PathNodes(ap)
	np := len(pns)
	if smooth && np >= 2 && pns[np-1].Cmd != SpClose {
		first, last := pns[0].End, pns[np-1].End
		ap.Data = smoothCubeTo(ap.Data, last, first)
		if next := pns[1]; next.Cmd == SpCubeTo { // smooth at the first node too
			if dir := next.End.Sub(last); dir.Length() > 0 {
				dir = dir.Normal()
				cp1 := first.Add(dir.MulScalar(next.End.Sub(first).Length() / 3))
				cp2 := first.Sub(dir.MulScalar(first.Sub(last).Length() / 3))
				p := ap.Data
				n := len(p)
				p[next.Index+1], p[next.Index+2] = cp1.X, cp1.Y
				p[n-5], p[n-4] = cp2.X, cp2.Y
			}
		}
	}
	ap.Data.Close()
	sv.EndActivePath()
}

// NodeDeleteLast deletes the last node from ActivePath if n > 1.
func (sv *SVG) NodeDeleteLast() {
	es := sv.EditState()
	if es.ActivePath == nil {
		return
	}
	np := len(es.PathNodes)
	if np <= 1 {
		return
	}
	sv.NodeDelete(np - 1)
	sv.UpdateView()
}

// drawOnNode returns the index of the first or the last node of the
// active path being drawn, if the snapped draw point pt is on it, or the
// mouse position pos is within its handle, and -1 otherwise.
func (sv *SVG) drawOnNode(pt, pos image.Point) int {
	pns := sv.EditState().PathNodes
	np := len(pns)
	if np == 0 {
		return -1
	}
	bb, _ := sv.HandleSpriteSize(1, image.Point{})
	r := bb.Dx() / 2
	on := func(i int) bool {
		npt := pns[i].TEnd.ToPointRound()
		if npt == pt {
			return true
		}
		d := pos.Sub(npt)
		return max(d.X, -d.X) <= r && max(d.Y, -d.Y) <= r
	}
	switch {
	case on(0):
		return 0
	case on(np - 1):
		return np - 1
	}
	return -1
}

func (sv *SVG) DrawNodeAdd(ntyp Sprites, pos image.Point) {
	es := sv.EditState()
	np := len(es.PathNodes)
	var start math32.Vector2
	if ntyp != SpMoveTo && np > 0 {
		start = es.PathNodes[np-1].TEnd
	}
	end := math32.FromPoint(pos)
	path := es.ActivePath
	path.Data = sv.NodeAdd(ntyp, path.Data, end, start)
	sv.gradientsGeomDefault(path) // over all of its nodes
}
