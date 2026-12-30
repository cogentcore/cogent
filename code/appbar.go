// Copyright (c) 2023, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package code

import (
	"html"
	"image"
	"strings"

	"cogentcore.org/core/core"
	"cogentcore.org/core/events"
	"cogentcore.org/core/filetree"
	"cogentcore.org/core/icons"
	"cogentcore.org/core/keymap"
	"cogentcore.org/core/styles"
	"cogentcore.org/core/styles/units"
	"cogentcore.org/core/text/rich"
	"cogentcore.org/core/tree"
)

// MakeToolbar makes the toolbar: the name of the project, the menus, which
// have all of the actions, and buttons with only icons for those that are
// most used with the mouse.
func (cv *Code) MakeToolbar(p *tree.Plan) {
	tree.AddAt(p, "project-name", func(w *core.Text) {
		cv.projectName = w
		w.SetType(core.TextTitleMedium)
		w.Styler(func(s *styles.Style) {
			s.SetTextWrap(false)
			s.Font.Weight = rich.Bold
			s.Text.Ellipsis = true
			s.Max.X.Em(16) // leaves room for the menus
			s.Margin.SetRight(units.Dp(8))
			if cv.IsEmpty() {
				s.Display = styles.DisplayNone
			}
		})
		w.Updater(func() {
			w.SetText(html.EscapeString(cv.Name))
			w.SetTooltip(string(cv.ProjectRoot))
		})
	})

	menu := func(name string, fun func(m *core.Scene)) {
		tree.AddAt(p, strings.ToLower(name)+"-menu", func(w *core.Button) {
			w.SetText(name).SetMenu(func(m *core.Scene, pos image.Point) { fun(m) })
		})
	}
	menu("File", cv.fileMenu)
	menu("Edit", cv.editMenu)
	menu("View", cv.viewMenu)
	menu("Tools", cv.toolsMenu)

	tree.Add(p, func(w *core.Separator) {})

	tree.Add(p, func(w *core.FuncButton) {
		w.SetFunc(cv.CursorToHistPrev).SetText("").SetKey(keymap.HistPrev).
			SetIcon(icons.KeyboardArrowLeft)
	})
	tree.Add(p, func(w *core.FuncButton) {
		w.SetFunc(cv.CursorToHistNext).SetText("").SetKey(keymap.HistNext).
			SetIcon(icons.KeyboardArrowRight)
	})

	tree.Add(p, func(w *core.Separator) {})

	// these are also in the Tools menu
	tree.Add(p, func(w *core.FuncButton) {
		w.SetFunc(cv.RunBuild).SetText("Build").SetIcon(icons.Build).
			SetShortcut(KeyBuildProject.Chord())
	})
	tree.Add(p, func(w *core.FuncButton) {
		w.SetFunc(cv.Run).SetText("Run").SetIcon(icons.PlayArrow).
			SetShortcut(KeyRunProject.Chord())
	})
	tree.Add(p, func(w *core.FuncButton) {
		w.SetFunc(cv.Commit).SetIcon(icons.Star)
	})

	// at the end, as the first to go in the overflow menu of a narrow window
	tree.AddAt(p, "command-menu", func(w *core.Button) {
		w.SetText("Command").SetShortcut(KeyExecCmd.Chord())
		w.SetMenu(func(m *core.Scene, pos image.Point) { cv.commandsMenu(m) })
	})
}

// OverflowMenu adds the help to the overflow menu of the toolbar, which
// otherwise has only the standard items of all apps, and the items of the
// toolbar that do not fit.
func (cv *Code) OverflowMenu(m *core.Scene, pos image.Point) {
	core.NewFuncButton(m).SetFunc(cv.HelpWiki).SetText("Help").SetIcon(icons.Help)
}

// fileMenu adds the items of the File menu: files, projects, and the
// settings of the project.
func (cv *Code) fileMenu(m *core.Scene) {
	core.NewButton(m).SetText("Open recent").SetIcon(icons.History).SetMenu(cv.recentMenu)
	cv.ConfigOpenFilename(core.NewFuncButton(m).SetFunc(cv.OpenPath)).
		SetText("Open").SetIcon(icons.Open).SetKey(keymap.Open)
	core.NewFuncButton(m).SetFunc(cv.OpenProject).SetIcon(icons.Open)
	core.NewFuncButton(m).SetFunc(cv.NewFile).SetText("New file").SetIcon(icons.NewWindow)
	np := core.NewFuncButton(m).SetFunc(cv.NewProject)
	np.SetIcon(icons.NewWindow).SetKey(keymap.New)
	np.Args[0].SetTag(`filepicker:"folder"`) // the folder in which to make the project

	core.NewSeparator(m)

	core.NewFuncButton(m).SetFunc(cv.SaveActiveView).SetText("Save").
		SetIcon(icons.Save).SetKey(keymap.Save)
	cv.ConfigActiveFilename(core.NewFuncButton(m).SetFunc(cv.SaveActiveViewAs)).
		SetText("Save as").SetIcon(icons.SaveAs).SetKey(keymap.SaveAs)
	core.NewFuncButton(m).SetFunc(cv.SaveAll).SetIcon(icons.Save)
	core.NewFuncButton(m).SetFunc(cv.RevertActiveView).SetText("Revert file").
		SetIcon(icons.Undo)
	core.NewFuncButton(m).SetFunc(cv.CloseActiveView).SetText("Close file").SetIcon(icons.Close).
		SetShortcut(KeyBufClose.Chord())

	core.NewSeparator(m)

	core.NewFuncButton(m).SetFunc(cv.SaveProject).SetIcon(icons.Save)
	cv.ConfigActiveFilename(core.NewFuncButton(m).SetFunc(cv.SaveProjectAs)).SetIcon(icons.SaveAs)
	core.NewFuncButton(m).SetFunc(cv.EditProjectSettings).SetText("Project settings").SetIcon(icons.Settings)
}

// recentMenu adds the [RecentPaths] to the given menu.
func (cv *Code) recentMenu(m *core.Scene, pos image.Point) {
	for _, rp := range RecentPaths {
		core.NewButton(m).SetText(rp).OnClick(func(e events.Event) {
			cv.OpenRecent(core.Filename(rp))
		})
	}
	core.NewSeparator(m)
	core.NewButton(m).SetText("Clear recent paths").OnClick(func(e events.Event) {
		RecentPaths = nil
	})
	core.NewButton(m).SetText("Edit recent paths").OnClick(func(e events.Event) {
		cv.EditRecentPaths()
	})
}

// editMenu adds the items of the Edit menu, for editing the text and
// finding things in it.
func (cv *Code) editMenu(m *core.Scene) {
	core.NewButton(m).SetText("Undo").SetIcon(icons.Undo).SetKey(keymap.Undo)
	core.NewButton(m).SetText("Redo").SetIcon(icons.Redo).SetKey(keymap.Redo)

	core.NewSeparator(m)

	// todo: this does not work to apply project defaults!
	cv.ConfigFindButton(core.NewFuncButton(m).SetFunc(cv.Find)).SetIcon(icons.FindReplace).SetKey(keymap.Find)
	core.NewFuncButton(m).SetFunc(cv.ReplaceInActive).SetText("Replace in file").
		SetIcon(icons.FindReplace).SetKey(keymap.Replace)
	core.NewButton(m).SetText("Jump to line").SetIcon(icons.GoToLine).SetKey(keymap.Jump)

	core.NewSeparator(m)

	core.NewButton(m).SetText("Paste history").SetIcon(icons.Paste).
		SetKey(keymap.PasteHist)
	core.NewFuncButton(m).SetFunc(cv.RegisterPaste).SetIcon(icons.Paste).
		SetShortcut(KeyRegPaste.Chord())
	core.NewFuncButton(m).SetFunc(cv.RegisterCopy).SetIcon(icons.Copy).
		SetShortcut(KeyRegCopy.Chord())
	core.NewFuncButton(m).SetFunc(cv.CopyRect).SetIcon(icons.Copy).
		SetShortcut(KeyRectCopy.Chord())
	core.NewFuncButton(m).SetFunc(cv.CutRect).SetIcon(icons.Cut).
		SetShortcut(KeyRectCut.Chord())
	core.NewFuncButton(m).SetFunc(cv.PasteRect).SetIcon(icons.Paste).
		SetShortcut(KeyRectPaste.Chord())

	core.NewSeparator(m)

	core.NewFuncButton(m).SetFunc(cv.CommentOut).SetText("Comment region").
		SetIcon(icons.Comment).SetShortcut(KeyCommentOut.Chord())
	core.NewFuncButton(m).SetFunc(cv.Indent).SetIcon(icons.FormatIndentIncrease).
		SetShortcut(KeyIndent.Chord())
	core.NewFuncButton(m).SetFunc(cv.ReCase).SetIcon(icons.MatchCase)
	core.NewFuncButton(m).SetFunc(cv.JoinParaLines).SetIcon(icons.Join)
	core.NewFuncButton(m).SetFunc(cv.TabsToSpaces).SetIcon(icons.TabMove)
	core.NewFuncButton(m).SetFunc(cv.SpacesToTabs).SetIcon(icons.TabMove)
}

// viewMenu adds the items of the View menu, for what is shown where in
// the window: its splits, panels, tabs, and terminals.
func (cv *Code) viewMenu(m *core.Scene) {
	core.NewButton(m).SetText("Splits").SetIcon(icons.ViewColumn).SetMenu(cv.splitsMenu)
	core.NewFuncButton(m).SetFunc(cv.FocusPrevPanel).SetText("Focus prev").SetIcon(icons.KeyboardArrowLeft).
		SetShortcut(KeyPrevPanel.Chord())
	core.NewFuncButton(m).SetFunc(cv.FocusNextPanel).SetText("Focus next").SetIcon(icons.KeyboardArrowRight).
		SetShortcut(KeyNextPanel.Chord())
	core.NewFuncButton(m).SetFunc(cv.CloneActiveView).SetText("Clone active").SetIcon(icons.Copy).
		SetShortcut(KeyBufClone.Chord())
	core.NewFuncButton(m).SetFunc(cv.PrevTab).SetText("Previous tab").SetIcon(icons.ArrowBack)
	core.NewFuncButton(m).SetFunc(cv.NextTab).SetText("Next tab").SetIcon(icons.ArrowForward)

	core.NewSeparator(m)

	core.NewFuncButton(m).SetFunc(cv.UpdateFiles).SetIcon(icons.Refresh).SetShortcut("Command+U")

	core.NewSeparator(m)

	core.NewFuncButton(m).SetFunc(cv.OpenConsoleTab).SetText("Open console").SetIcon(icons.Terminal)
	core.NewFuncButton(m).SetFunc(cv.OpenTerminal).SetText("Open terminal").SetIcon(icons.Terminal)
	core.NewFuncButton(m).SetFunc(cv.NewTerminal).SetText("New terminal").SetIcon(icons.Add)
	core.NewFuncButton(m).SetFunc(cv.TerminalCdToFile).SetText("Terminal cd to file").SetIcon(icons.Folder)
	core.NewFuncButton(m).SetFunc(cv.TerminalCdToProject).SetText("Terminal cd to project").SetIcon(icons.FolderOpen)
}

// splitsMenu adds the named layouts of the splits to the given menu.
func (cv *Code) splitsMenu(m *core.Scene, pos image.Point) {
	cur := ""
	if sv := cv.Splits(); sv != nil {
		cur = sv.LayoutName()
	}
	for _, l := range allSplits() {
		sn := SplitName(l.Name)
		core.NewButton(m).SetText(l.Name).SetSelected(l.Name == cur).OnClick(func(e events.Event) {
			cv.SplitsSetView(sn)
		})
	}
	core.NewSeparator(m)
	core.NewFuncButton(m).SetFunc(cv.SplitsSaveAs).SetText("Save as").SetIcon(icons.SaveAs)
	core.NewFuncButton(m).SetFunc(cv.SplitsDelete).SetText("Delete").SetIcon(icons.Delete)
}

// toolsMenu adds the items of the Tools menu: language features, building,
// running, and debugging, and version control.
func (cv *Code) toolsMenu(m *core.Scene) {
	core.NewFuncButton(m).SetFunc(cv.Lookup).SetIcon(icons.Bolt).SetKey(keymap.Complete)
	core.NewButton(m).SetText("Lookup symbol").SetIcon(icons.Search).SetKey(keymap.Lookup)
	core.NewFuncButton(m).SetFunc(cv.Symbols).SetIcon(icons.List)
	pb := core.NewFuncButton(m).SetFunc(cv.ShowProblems)
	pb.SetText("Problems").SetIcon(icons.BugReport).SetShortcut(KeyProblems.Chord())
	pb.OnFirst(events.Click, func(e events.Event) {
		pb.Args[0].SetValue(cv.Settings.ProblemsLoc) // prompt with the saved scope
	})
	core.NewFuncButton(m).SetFunc(cv.Spell).SetIcon(icons.Spellcheck)

	core.NewSeparator(m)

	core.NewFuncButton(m).SetFunc(cv.RunBuild).SetText("Build").SetIcon(icons.Build).
		SetShortcut(KeyBuildProject.Chord())
	core.NewFuncButton(m).SetFunc(cv.Run).SetIcon(icons.PlayArrow).
		SetShortcut(KeyRunProject.Chord())
	core.NewFuncButton(m).SetFunc(cv.Debug).SetIcon(icons.Debug)
	dt := core.NewFuncButton(m).SetFunc(cv.DebugTest)
	dt.SetIcon(icons.Debug)
	dt.Args[0].SetValue(cv.Settings.Debug.TestName)
	core.NewFuncButton(m).SetFunc(cv.DebugAttach).SetText("Debug attach").SetIcon(icons.Debug)

	core.NewSeparator(m)

	core.NewFuncButton(m).SetFunc(cv.Commit).SetIcon(icons.Star)
	core.NewFuncButton(m).SetFunc(cv.VCSLog).SetText("VCS log").SetIcon(icons.List)
	core.NewFuncButton(m).SetFunc(cv.VCSUpdateAll).SetText("VCS update all").SetIcon(icons.Update)

	core.NewSeparator(m)

	core.NewFuncButton(m).SetFunc(cv.CountWords).SetText("Count words all").SetIcon(icons.Counter5)
	core.NewFuncButton(m).SetFunc(cv.CountWordsRegion).SetText("Count words region").SetIcon(icons.Counter3)
}

func (cv *Code) MenuSearch(items *[]core.ChooserItem) {
	cv.addSearchFiles(items)
	cv.addSearchSymbols(items)
}

func (cv *Code) addSearchFiles(items *[]core.ChooserItem) {
	if cv.Files == nil {
		return
	}
	for cw := range cv.Files.AllWidgets() {
		fn := filetree.AsNode(cw)
		if fn == nil || fn.IsIrregular() {
			continue
		}
		rpath := fn.RelativePath()
		nmpath := fn.Name + ":" + rpath
		switch {
		case fn.IsDir():
			*items = append(*items, core.ChooserItem{
				Text: nmpath,
				Icon: icons.Folder,
				Func: func() {
					fn.Open()
					fn.ScrollToThis()
				},
			})
		case fn.IsExec():
			*items = append(*items, core.ChooserItem{
				Text: nmpath,
				Icon: icons.FileExe,
				Func: func() {
					cv.FileNodeRunExe(fn)
				},
			})
		default:
			*items = append(*items, core.ChooserItem{
				Text: nmpath,
				Icon: fn.Info.Ic,
				Func: func() {
					cv.NextViewFile(string(fn.Filepath))
				},
			})
		}
	}
}

func (cv *Code) addSearchSymbols(items *[]core.ChooserItem) {
	tv := cv.ActiveEditor()
	if tv == nil || tv.Lines == nil {
		return
	}
	if cv.LangSvc().LSPActive(tv.Lines) {
		sl := flattenSymbols(nestMethods(cv.LangSvc().menuSymbols(tv.Lines)), "")
		*items = append(*items, langSymItems(cv, sl)...)
		return
	}
	if !tv.Lines.Highlighter.UsingParse() {
		return
	}
	_, ps := tv.Lines.ParseState()
	if ps == nil {
		return
	}
	pfs := ps.Done()
	if len(pfs.ParseState.Scopes) == 0 {
		return
	}
	pkg := pfs.ParseState.Scopes[0] // first scope of parse state is the full set of package symbols
	syms := NewSymNode()
	syms.SetName("syms")
	syms.OpenSyms(pkg, "", "")
	for k := range syms.All() {
		sn := k.(*SymNode)
		*items = append(*items, core.ChooserItem{
			Text: sn.Symbol.Label(),
			Icon: sn.GetIcon(),
			Func: func() {
				SelectSymbol(cv, sn.Symbol)
			},
		})
	}
}
