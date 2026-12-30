// Copyright (c) 2021, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package canvas

import (
	"image"
	"slices"
	"sort"
	"strings"
	"sync"

	"cogentcore.org/core/base/reflectx"
	"cogentcore.org/core/events"
	"cogentcore.org/core/math32"
	"cogentcore.org/core/svg"
	"cogentcore.org/core/tree"
	"cogentcore.org/core/undo"
)

// EditState has all the current edit state information
type EditState struct {

	// current tool in use
	Tool Tools

	// current action being performed, for undo labeling
	Action Actions

	// action data set at start of action
	ActData string

	// list of layers
	Layers Layers

	// current layer -- where new objects are inserted
	CurLayer string

	// current shared gradients, referenced by obj-specific gradients
	Gradients []*Gradient

	// current text styling info
	Text TextStyle

	// the undo manager
	Undos undo.Stack

	// contents have changed
	Changed bool `display:"inactive"`

	// action mutex, protecting start / end of actions
	ActMu sync.Mutex `copier:"-" json:"-" xml:"-" display:"-"`

	// selected item(s)
	Selected map[svg.Node]*SelectedState `copier:"-" json:"-" xml:"-" display:"-"`

	// selection just happened on press, and no drag happened in between
	SelectNoDrag bool

	// MouseDownSel is selected object from the mouse down event,
	// which is carried over to the mouse up event to adjudicate between drag and select.
	MouseDownSel svg.Node

	// BoxExtend is set when the mouse went down on nothing with a select tool
	// and an extend-selection modifier: the selection is kept, and a drag
	// then box-selects, adding to it.
	BoxExtend bool

	// true if a new text item was made while dragging
	NewTextMade bool

	// point where dragging started
	DragStartPos image.Point

	// current dragging position
	DragPos image.Point

	// current dragging position, which is snapped if SnapNodes is on.
	DragSnapPos math32.Vector2

	// whether to constrain the current point if ctrl key is down.
	ConstrainPoint bool

	// current selection bounding box
	SelectBBox math32.Box2

	// number of current selectbox sprites
	NSelectSprites int

	// last select action position -- continued clicks in same area lead to deeper selection
	LastSelectPos image.Point

	// recently selected item(s) -- within the same selection position
	RecentlySelected map[svg.Node]*SelectedState `copier:"-" json:"-" xml:"-" display:"-"`

	// SelectIsText is true if the current selection is a single text item
	SelectIsText bool

	// bbox at start of dragging
	DragStartBBox math32.Box2

	// current bbox during dragging -- non-snapped version
	DragBBox math32.Box2

	// current effective bbox during dragging -- snapped version
	DragSnapBBox math32.Box2

	// potential points of alignment for dragging
	AlignPoints [BBoxPointsN][]math32.Vector2

	// number of current node sprites in use
	NNodeSprites int

	// currently manipulating path object
	ActivePath *svg.Path

	// current path node points
	PathNodes []*PathNode

	// original, pre-manipulation copy of current path node points
	PathNodesOrig []*PathNode

	// NodeTypes are the types of the nodes of the active path, one for
	// each of PathNodes.
	NodeTypes []NodeTypes

	// nodeBox is whether a press with the node tool off the nodes of the
	// active path may start a box selecting nodes (see [SVG.nodeBoxPress]).
	nodeBox bool

	// nodeSelShown is the selection of nodes for which the node toolbar
	// was styled last, whose buttons are enabled by it.
	nodeSelShown string

	// selected path nodes
	NodeSelect map[int]struct{}

	// current hover targets
	NodeHover, CtrlHover int
	CtrlHoverType        Sprites

	// Current control being dragged
	CtrlDragIndex int
	CtrlDrag      Sprites

	// Current position while drawing
	DrawPos image.Point

	// Current position while drawing, snapped
	DrawSnapPos image.Point

	// Starting position for drawing: first point in line
	DrawStartPos image.Point

	// treeUndo is the state of the drawing before an edit in the tree that
	// may be made next, for undoing it (see [Canvas.treeEditStart]).
	treeUndo []string

	// the parent [Canvas]
	Canvas *Canvas `copier:"-" json:"-" xml:"-" display:"-"`
}

// Init initializes the edit state -- e.g. after opening a new file
func (es *EditState) Init(cv *Canvas) {
	es.Action = NoAction
	es.ActData = ""
	es.CurLayer = ""
	es.ActivePath = nil
	es.PathNodes = nil
	es.PathNodesOrig = nil
	es.Gradients = nil
	es.Undos.Reset()
	es.treeUndo = nil
	es.Changed = false
	es.Text.Defaults()
	es.Text.Canvas = cv
	es.Canvas = cv
	es.NewSelected()
	es.NewRecents()
	es.ResetSelectedNodes()
	es.NodeHover = -1
	es.CtrlHover = -1
}

// InAction reports whether we currently doing an action
func (es *EditState) InAction() bool {
	es.ActMu.Lock()
	defer es.ActMu.Unlock()
	return es.Action != NoAction
}

// ActStart starts an action, locking the mutex so only one can start
func (es *EditState) ActStart(act Actions, data string) {
	es.ActMu.Lock()
	es.Action = act
	es.ActData = data
}

// ActUnlock unlocks the action mutex -- after done doing all action starting steps
func (es *EditState) ActUnlock() {
	es.ActMu.Unlock()
}

// ActDone finishes an action, resetting action
func (es *EditState) ActDone() {
	es.ActMu.Lock()
	es.Action = NoAction
	es.ActData = ""
	es.ActMu.Unlock()
}

// HasSelected returns true if there are selected items
func (es *EditState) HasSelected() bool {
	return len(es.Selected) > 0
}

// HasSelectedGroup returns whether a group (not a layer) is selected,
// which can be ungrouped.
func (es *EditState) HasSelectedGroup() bool {
	for n := range es.Selected {
		if _, isgp := n.(*svg.Group); isgp && !NodeIsLayer(n) {
			return true
		}
	}
	return false
}

// IsSelected returns the selected status of given slice index
func (es *EditState) IsSelected(itm svg.Node) bool {
	if _, ok := es.Selected[itm]; ok {
		return true
	}
	return false
}

// ResetSelected resets the selection list, including recents
func (es *EditState) ResetSelected() {
	es.NewSelected()
	es.StartRecents(image.ZP)
}

// NewSelected makes a new Selected list
func (es *EditState) NewSelected() {
	es.Selected = make(map[svg.Node]*SelectedState)
}

// SelectedList returns list of selected items, sorted either ascending or descending
// according to order of selection
func (es *EditState) SelectedList(order reflectx.SortOrder) []svg.Node {
	sls := make([]svg.Node, 0, len(es.Selected))
	for it := range es.Selected {
		if it == nil || it.AsTree().This == nil {
			delete(es.Selected, it)
			continue
		}
		sls = append(sls, it)
	}
	if order == reflectx.Descending {
		sort.Slice(sls, func(i, j int) bool {
			return es.Selected[sls[i]].Order > es.Selected[sls[j]].Order
		})
	} else {
		sort.Slice(sls, func(i, j int) bool {
			return es.Selected[sls[i]].Order < es.Selected[sls[j]].Order
		})
	}
	return sls
}

// DepthMap returns a map of all nodes and their associated depth count
// counting up from 0 as the deepest, first drawn node.
func (sv *SVG) DepthMap() map[tree.Node]int {
	m := make(map[tree.Node]int)
	depth := 0
	sv.Root().WalkDown(func(n tree.Node) bool { // the nodes of the drawing
		m[n] = depth
		depth++
		return tree.Continue
	})
	return m
}

// SelectedListDepth returns list of selected items, sorted either
// ascending or descending according to depth:
// ascending = deepest first, descending = highest first
func (es *EditState) SelectedListDepth(sv *SVG, order reflectx.SortOrder) []svg.Node {
	dm := sv.DepthMap()
	sls := make([]svg.Node, 0, len(es.Selected))
	for it := range es.Selected {
		if it == nil || it.AsTree().This == nil {
			delete(es.Selected, it)
			continue
		}
		sls = append(sls, it)
	}
	if order == reflectx.Descending {
		sort.Slice(sls, func(i, j int) bool { // TODO: use slices.SortFunc
			return dm[sls[i]] > dm[sls[j]]
		})
	} else {
		sort.Slice(sls, func(i, j int) bool {
			return dm[sls[i]] < dm[sls[j]]
		})
	}
	return sls
}

// FirstSelected returns the first selected node of any type.
func (es *EditState) FirstSelected() svg.Node {
	if (es.Tool == NodeTool || es.Tool == BezierTool) && es.ActivePath != nil {
		return es.ActivePath
	}
	if !es.HasSelected() {
		return nil
	}
	sls := es.SelectedList(reflectx.Descending)
	return sls[0]
}

// FirstSelectedNode returns the first selected node, that is not a Group
// (recurses into groups)
func (es *EditState) FirstSelectedNode() svg.Node {
	if (es.Tool == NodeTool || es.Tool == BezierTool) && es.ActivePath != nil {
		return es.ActivePath
	}
	if !es.HasSelected() {
		return nil
	}
	sls := es.SelectedList(reflectx.Descending)
	for _, sl := range sls {
		fsl := svg.FirstNonGroupNode(sl)
		if fsl != nil {
			return fsl
		}
	}
	return nil
}

// FirstSelectedPath returns the first selected Path, that is not a Group
// (recurses into groups)
func (es *EditState) FirstSelectedPath() *svg.Path {
	fsn := es.FirstSelectedNode()
	if fsn == nil {
		return nil
	}
	path, ok := fsn.(*svg.Path)
	if !ok {
		return nil
	}
	return path
}

// Select selects given item (if not already selected) -- updates select
// status of index text
func (es *EditState) Select(itm svg.Node) {
	idx := len(es.Selected)
	ss := &SelectedState{Order: idx}
	ss.InitState = svg.BitCloneNode(itm)
	if es.Selected == nil {
		es.NewSelected()
	}
	es.Selected[itm] = ss
	es.SanitizeSelected()
}

// Unselect unselects given idx (if selected)
func (es *EditState) Unselect(itm svg.Node) {
	if es.IsSelected(itm) {
		ss := es.Selected[itm]
		es.RecentlySelected[itm] = ss
		delete(es.Selected, itm)
	}
}

// SanitizeSelected ensures that the current selected list makes
// sense.  E.g., it prevents having a group and a child both in
// the selected list (removes the parent group).
func (es *EditState) SanitizeSelected() {
	for n := range es.Selected {
		if pg, has := n.AsTree().Parent.(*svg.Group); has {
			pgi := pg.This.(svg.Node)
			delete(es.Selected, pgi)
		}
	}
}

// updateDeleted updates the selected items and the active path after nodes of
// the given drawing were deleted, other than by the functions that reset the
// selection. A node that was moved in the tree is a new copy with the same
// name (and its source is deleted), which takes its place.
func (es *EditState) updateDeleted(sv *SVG) {
	es.NewRecents()
	moved := func(n svg.Node) svg.Node {
		for k := range sv.Root().All() {
			if sn, ok := k.(svg.Node); ok && k.AsTree().Name == n.AsTree().Name {
				return sn
			}
		}
		return nil
	}
	for itm, ss := range es.Selected {
		if itm.AsTree().This != nil {
			continue
		}
		delete(es.Selected, itm)
		if n := moved(itm); n != nil {
			ss.InitState = svg.BitCloneNode(n)
			es.Selected[n] = ss
		}
	}
	if es.ActivePath != nil && es.ActivePath.This == nil {
		path, _ := moved(es.ActivePath).(*svg.Path)
		es.ActivePath = path
		es.ResetSelectedNodes()
	}
}

// SelectedNames returns names of selected items, in order selected
func (es *EditState) SelectedNames() []string {
	sl := es.SelectedList(reflectx.Ascending)
	ns := len(sl)
	if ns == 0 {
		return nil
	}
	nm := make([]string, ns)
	for i := range sl {
		nm[i] = sl[i].AsTree().Name
	}
	return nm
}

// SelectedNamesString returns names of selected items as a
// space-separated single string.  If over 256 chars long, then
// truncated.
func (es *EditState) SelectedNamesString() string {
	sl := strings.Join(es.SelectedNames(), " ")
	if len(sl) >= 256 {
		sl = sl[:255]
	}
	return sl
}

// SelectAction is called when a select action has been received (e.g., a
// mouse click) -- translates into selection updates -- gets selection mode
// from mouse event (ExtendContinuous, ExtendOne)
func (es *EditState) SelectAction(n svg.Node, mode events.SelectModes, pos image.Point) {
	if mode == events.NoSelect {
		return
	}
	switch mode {
	case events.SelectOne:
		if es.IsSelected(n) {
			if len(es.Selected) > 1 {
				es.SelectedToRecents()
			}
			es.Select(n)
		} else {
			es.SelectedToRecents()
			es.Select(n)
		}
	case events.ExtendContinuous, events.ExtendOne:
		if es.IsSelected(n) {
			es.Unselect(n)
		} else {
			es.Select(n)
		}
	case events.Unselect:
		es.Unselect(n)
	case events.SelectQuiet:
		es.Select(n)
	case events.UnselectQuiet:
		es.Unselect(n)
	}
}

// UpdateSelectIsText updates the SelectIsText state.
func (es *EditState) UpdateSelectIsText() {
	es.SelectIsText = false
	fsel := es.FirstSelectedNode()
	if fsel == nil {
		return
	}
	if _, ok := fsel.(*svg.Text); ok {
		es.SelectIsText = true
	}
}

func (es *EditState) SelectedToRecents() {
	for k, v := range es.Selected {
		es.RecentlySelected[k] = v
		delete(es.Selected, k)
	}
}

func (es *EditState) NewRecents() {
	es.RecentlySelected = make(map[svg.Node]*SelectedState)
}

// StartRecents starts a new list of recently selected items
func (es *EditState) StartRecents(pos image.Point) {
	es.NewRecents()
	es.LastSelectPos = pos
}

// PosInLastSelect returns true if position is within tolerance of
// last selection point
func (es *EditState) PosInLastSelect(pos image.Point) bool {
	tol := image.Point{Settings.SnapZone, Settings.SnapZone}
	bb := image.Rectangle{Min: es.LastSelectPos.Sub(tol), Max: es.LastSelectPos.Add(tol)}
	return pos.In(bb)
}

////////

// UpdateSelectBBox updates the current selection bbox surrounding all selected items
func (es *EditState) UpdateSelectBBox() {
	es.SelectBBox.SetEmpty()
	if len(es.Selected) == 0 {
		return
	}
	bbox := math32.Box2{}
	bbox.SetEmpty()
	for _, itm := range es.SelectedList(reflectx.Ascending) { // without deleted items
		g := itm.AsNodeBase()
		bb := g.BBox
		bbox.ExpandByBox(bb)
	}
	es.SelectBBox = bbox
}

// DragReset resets drag state information
func (es *EditState) DragReset() {
	es.DragStartPos = image.ZP
}

// DragSelStart captures the current state at start of dragging manipulation
// with selected items. position is starting position.
func (es *EditState) DragSelStart(pos image.Point) {
	es.DragStartPos = pos
	if len(es.Selected) == 0 {
		return
	}
	es.UpdateSelectBBox()
	es.DragStartBBox = es.SelectBBox
	es.DragBBox = es.SelectBBox
	es.DragSnapBBox = es.SelectBBox
	for itm, ss := range es.Selected {
		ss.InitState = svg.BitCloneNode(itm)
	}
}

////////  Nodes

// DragNodeStart captures the current state at start of node dragging.
// position is starting position.
func (es *EditState) DragNodeStart(pos image.Point) {
	es.DragStartPos = pos
}

func (es *EditState) HasNodeSelected() bool {
	return len(es.NodeSelect) > 0
}

func (es *EditState) NodeIsSelected(i int) bool {
	_, ok := es.NodeSelect[i]
	return ok
}

func (es *EditState) SelectNode(i int) {
	es.NodeSelect[i] = struct{}{}
}

func (es *EditState) UnselectNode(i int) {
	delete(es.NodeSelect, i)
}

func (es *EditState) ResetSelectedNodes() {
	es.NodeSelect = make(map[int]struct{})
}

// NodeSelectedList returns list of selected nodes in ascending index order.
func (es *EditState) NodeSelectedList() []int {
	sls := make([]int, len(es.NodeSelect))
	idx := 0
	for i := range es.NodeSelect {
		sls[idx] = i
		idx++
	}
	slices.Sort(sls)
	return sls
}

// NodeSelectAction is called when a select action has been received (e.g., a
// mouse click) -- translates into selection updates -- gets selection mode
// from mouse event (ExtendContinuous, ExtendOne)
func (es *EditState) NodeSelectAction(idx int, mode events.SelectModes) {
	if mode == events.NoSelect {
		return
	}
	if es.NodeSelect == nil {
		es.ResetSelectedNodes()
	}
	switch mode {
	case events.SelectOne:
		if len(es.NodeSelect) > 0 {
			es.ResetSelectedNodes()
		}
		es.SelectNode(idx)
	case events.ExtendContinuous, events.ExtendOne:
		if es.NodeIsSelected(idx) {
			es.UnselectNode(idx)
		} else {
			es.SelectNode(idx)
		}
	case events.Unselect:
		es.UnselectNode(idx)
	case events.SelectQuiet:
		es.SelectNode(idx)
	case events.UnselectQuiet:
		es.UnselectNode(idx)
	}
}

////////  NodeCtrl points

// DragCtrlStart captures the current state at start of control point dragging.
// position is starting position.
func (es *EditState) DragCtrlStart(pos image.Point, idx int, ptyp Sprites) {
	es.DragStartPos = pos
	es.CtrlDragIndex = idx
	es.CtrlDrag = ptyp
}

////////  SelectedState

// SelectedState is state for selected nodes
type SelectedState struct {

	// order item was selected
	Order int

	// Initial state of the node: copy of node struct.
	InitState svg.Node
}
