// Copyright (c) 2023, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// Package code provides the main Cogent Code GUI.
package code

//go:generate core generate

import (
	"fmt"
	"image"
	"io/fs"
	"log"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "cogentcore.org/cogent/site/translations" // of the text of the apps

	_ "cogentcore.org/core/text/parse/supportedlanguages"

	"cogentcore.org/core/base/errors"
	"cogentcore.org/core/base/fileinfo"
	"cogentcore.org/core/base/translate"
	"cogentcore.org/core/base/vcs"
	"cogentcore.org/core/core"
	"cogentcore.org/core/events"
	"cogentcore.org/core/events/key"
	"cogentcore.org/core/filetree"
	"cogentcore.org/core/styles"
	"cogentcore.org/core/styles/abilities"
	"cogentcore.org/core/styles/units"
	"cogentcore.org/core/system"
	"cogentcore.org/core/text/highlighting"
	"cogentcore.org/core/text/lines"
	"cogentcore.org/core/text/spell"
	"cogentcore.org/core/text/terminal"
	"cogentcore.org/core/tree"
	"cogentcore.org/core/types"
)

// Code is the core editor and tab viewer widget for the Code system. The
// default view has a tree browser of files on the left, editor panels in the
// middle, and a tabbed viewer on the right.
type Code struct {
	core.Frame

	// root directory for the project -- all projects must be organized within a top-level root directory, with all the files therein constituting the scope of the project -- by default it is the path for ProjectFilename
	ProjectRoot core.Filename

	// current project filename for saving / loading specific Code configuration information in a .code file (optional)
	ProjectFilename core.Filename `extension:".code"`

	// filename of the currently active texteditor
	ActiveFilename core.Filename `set:"-"`

	// language for current active filename
	ActiveLang fileinfo.Known

	// VCS repo for current active filename
	ActiveVCS vcs.Repo `set:"-"`

	// VCS info for current active filename (typically branch or revision) -- for status
	ActiveVCSInfo string `set:"-"`

	// has the root changed?  we receive update signals from root for changes
	Changed bool `set:"-" json:"-"`

	// the last status update message
	StatusMessage string

	// statusTime is when StatusMessage was last set; it remains in the
	// regenerated status line for a short interval before the routine
	// cursor-movement updates take over again.
	statusTime time.Time

	// timestamp for when a file was last saved -- provides dirty state for various updates including rebuilding in debugger
	LastSaveTStamp time.Time `set:"-" json:"-"`

	// all the files in the project directory and subdirectories
	Files *filetree.Tree `set:"-" json:"-"`

	// index of the currently active texteditor -- new files will be viewed in other views if available
	ActiveEditorIndex int `set:"-" json:"-"`

	// list of open files, most recent first
	OpenFiles OpenFiles `json:"-"`

	// the command buffers for commands run in this project
	CmdBufs map[string]*lines.Lines `set:"-" json:"-"`

	// currently running commands in this project
	RunningCmds CmdRuns `set:"-" json:"-" xml:"-"`

	// settings for this project -- this is what is saved in a .code project file
	Settings ProjectSettings `set:"-"`

	// current debug view
	CurDbg *DebugPanel `set:"-"`

	// language service backends (LSP / parse) for this window
	langSvc *LangService `set:"-" json:"-" xml:"-"`

	// projectName is the name of the project in the toolbar, if it has one.
	projectName *core.Text

	// lastTerminal is the last terminal used, for terminal commands.
	lastTerminal *terminal.Terminal

	// deletedAsked records the open files that the user has been
	// prompted about being deleted on disk, while they are deleted.
	deletedAsked map[*lines.Lines]bool

	// first key in sequence if needs2 key pressed
	KeySeq1 key.Chord `set:"-"`

	// mutex for protecting overall updates to Code
	UpdateMu sync.Mutex `set:"-"`
}

func init() {
	highlighting.UseParse = true // with supportedlanguages imported
}

func (cv *Code) Init() {
	cv.Frame.Init()
	cv.Styler(func(s *styles.Style) {
		s.SetAbilities(true, abilities.Droppable) // external drop
		s.Direction = styles.Column
		s.Grow.Set(1, 1)
	})

	cv.AddCloseDialog()
	cv.OnFirst(events.KeyChord, cv.codeKeys)
	cv.OnShow(func(e events.Event) {
		cv.OpenConsoleTab()
		cv.recycleTerminal(TerminalTabName)
		cv.UpdateFiles()
	})
	cv.OnWindowFocus(func(e events.Event) {
		// the branch may have been switched outside of the app (in a
		// terminal) without changing any of the files that are watched
		if cv.updateVCSInfo() {
			cv.UpdateStatusText()
		}
	})
	cv.On(events.Drop, func(e events.Event) {
		for _, path := range core.DroppedFiles(e.(*events.DragDrop)) {
			if info, err := os.Stat(path); err == nil && !info.IsDir() {
				cv.ViewFile(core.Filename(path))
			}
		}
		e.SetHandled()
	})
	cv.Updater(func() {
		if cv.NeedsRebuild() {
			highlighting.UpdateFromTheme()
			cv.OpenFiles.ReMarkup()
			cv.CmdBuffsReMarkup()
		}
	})

	tree.AddChildAt(cv, "splits", func(w *core.Splits) {
		cv.configSplits(w)
		tree.AddChildAt(w, "filetree", func(w *core.Frame) {
			w.Styler(func(s *styles.Style) {
				s.Direction = styles.Column
				s.Overflow.Set(styles.OverflowAuto)
			})
			tree.AddChildAt(w, "filetree", func(w *filetree.Tree) {
				w.OpenDepth = 4
				cv.Files = w
				w.FilterFunc = func(path string, info fs.FileInfo) bool {
					return info.Name() != ".DS_Store"
				}
				w.FileNodeType = types.For[FileNode]()
				w.WatchFunc = cv.filesChanged

				w.OnSelect(func(e events.Event) {
					e.SetHandled()
					sn := cv.SelectedFileNode()
					if sn != nil {
						cv.FileNodeSelected(sn)
					}
				})
			})
		})
		w.Maker(func(p *tree.Plan) {
			for i := range NTextEditors {
				cv.makeTextEditor(p, i)
			}
		})
		tree.AddChildAt(w, "tabs", func(w *core.Tabs) {
			w.SetType(core.FunctionalTabs)
			w.Styler(func(s *styles.Style) {
				s.Overflow.Set(styles.OverflowHidden)
				s.Grow.Set(1, 1)
			})
		})
	})
	tree.AddChildAt(cv, "statusbar", func(w *core.Frame) {
		w.Styler(func(s *styles.Style) {
			s.Grow.Set(1, 0)
			s.Min.Y.Em(1.0)
			s.Padding.Set(units.Dp(4))
		})
		tree.AddChildAt(w, "sb-text", func(w *core.Text) {
			w.SetText(translate.Text("Welcome to Cogent Code!") + strings.Repeat(" ", 40))
			w.Styler(func(s *styles.Style) {
				s.Min.X.Pw(90)
				s.Min.Y.Em(1.0)
				s.Text.TabSize = 4
			})
		})
	})
	// todo: need this still:
	// mtab.OnChange(func(e events.Event) {
	// todo: need to monitor deleted
	// gee.TabDeleted(data.(string))
	// if data == "Find" {
	// 	ge.ActiveEditor().HighlightsReset()
	// }
	// })
}

func (cv *Code) makeTextEditor(p *tree.Plan, i int) {
	txnm := fmt.Sprintf("%d", i)
	tree.AddAt(p, "textframe-"+txnm, func(w *core.Frame) {
		w.Styler(func(s *styles.Style) {
			s.Direction = styles.Column
			s.Grow.Set(1, 1)
			// critical to not add additional scrollbars: texteditor does it
			s.Overflow.Set(styles.OverflowHidden)
		})
		tree.AddChildAt(w, "textbut-"+txnm, func(w *core.Button) {
			w.SetText(translate.Sprintf("texteditor: %s", txnm))
			w.Type = core.ButtonAction
			w.Styler(func(s *styles.Style) {
				s.Grow.Set(1, 0)
			})
			w.Menu = func(m *core.Scene, pos image.Point) {
				cv.EditorButtonMenu(i, m)
			}
			w.OnClick(func(e events.Event) {
				cv.SetActiveEditorIndex(i)
			})
			// todo: update
			// ge.UpdateTextButtons()
		})
		tree.AddChildAt(w, "texteditor-"+txnm, func(w *TextEditor) {
			w.Code = cv
			// before the stylers of the editor, which make it focusable
			// (editable) depending on whether it is read-only
			w.FirstStyler(func(s *styles.Style) {
				if w.Lines != nil {
					w.SetReadOnly(w.Lines.FileInfo().Generated)
				}
			})
			w.Styler(func(s *styles.Style) {
				s.Grow.Set(1, 1)
				s.Min.X.Ch(20)
				s.Min.Y.Em(5)
				s.SetAbilities(true, abilities.ScrollableUnattended)
			})
			w.OnFocus(func(e events.Event) {
				cv.ActiveEditorIndex = i
				cv.updatePreviewPanel()
				if w.Complete != nil {
					w.Complete.LookupFunc = cv.LookupFun
				}
			})
			// get updates on cursor movement and qreplace
			w.OnInput(func(e events.Event) {
				cv.UpdateTextButtons()
				cv.UpdateStatusText()
				cv.LangSvc().EditorInput(w)
			})
			w.OnChange(func(e events.Event) {
				cv.updatePreviewPanel()
			})
		})
	})
}

// ParentCode returns the Code parent of given node
func ParentCode(tn tree.Node) (*Code, bool) {
	var res *Code
	tn.AsTree().WalkUp(func(n tree.Node) bool {
		if c, ok := n.(*Code); ok {
			res = c
			return false
		}
		return true
	})
	return res, res != nil
}

// NTextEditors is the number of text views to create -- to keep things simple
// and consistent (e.g., splitter settings always have the same number of
// values), we fix this degree of freedom, and have flexibility in the
// splitter settings for what to actually show.
const NTextEditors = 2

// These are then the fixed indices of the different elements in the splitview
const (
	FileTreeIndex = iota
	TextEditor1Index
	TextEditor2Index
	TabsIndex
)

// Splits returns the main Splits, nil if the tree has not been built
func (cv *Code) Splits() *core.Splits {
	sp, _ := cv.ChildByName("splits", 2).(*core.Splits)
	return sp
}

// EditorButtonByIndex returns the top texteditor menu button by index (0 or 1)
func (cv *Code) EditorButtonByIndex(idx int) *core.Button {
	return cv.Splits().Child(TextEditor1Index + idx).AsTree().Child(0).(*core.Button)
}

// EditorByIndex returns the TextEditor by index (0 or 1), nil if not found
func (cv *Code) EditorByIndex(idx int) *TextEditor {
	sp := cv.Splits()
	if sp == nil {
		return nil
	}
	ch := sp.Child(TextEditor1Index + idx)
	if ch == nil {
		return nil
	}
	tv, ok := ch.AsTree().Child(1).(*TextEditor)
	if !ok {
		return nil
	}
	return tv
}

// Tabs returns the main TabView
func (cv *Code) Tabs() *core.Tabs {
	sp := cv.Splits()
	if sp == nil {
		return nil
	}
	tv, _ := sp.Child(TabsIndex).(*core.Tabs)
	return tv
}

// StatusBar returns the statusbar widget
func (cv *Code) StatusBar() *core.Frame {
	if cv.This == nil || !cv.HasChildren() {
		return nil
	}
	return cv.ChildByName("statusbar", 2).(*core.Frame)
}

// StatusText returns the status bar text widget
func (cv *Code) StatusText() *core.Text {
	return cv.StatusBar().Child(0).(*core.Text)
}

// SelectedFileNode returns currently selected file tree node as a *filetree.Node
// could be nil.
func (cv *Code) SelectedFileNode() *filetree.Node {
	n := len(cv.Files.SelectedNodes)
	if n == 0 {
		return nil
	}
	return filetree.AsNode(cv.Files.SelectedNodes[n-1])
}

// VersionControl returns the version control system in effect,
// using the file tree detected version or whatever is set in project settings.
func (cv *Code) VersionControl() vcs.Types {
	return cv.Settings.VersionControl
}

func (cv *Code) FocusOnTabs() bool {
	return cv.FocusOnPanel(TabsIndex)
}

////////  Main project API

// UpdateFiles updates the list of files saved in project. The main language
// and version control system, if not set, are guessed from them, as they are
// not read when a project is first opened (see [Code.GuessMainLang]).
func (cv *Code) UpdateFiles() { //types:add
	if cv.Files != nil && cv.ProjectRoot != "" {
		cv.Files.OpenPath(string(cv.ProjectRoot))
		cv.Files.Open()
		if cv.Settings.MainLang == fileinfo.Unknown {
			cv.GuessMainLang()
		}
		cv.guessVersionControl()
	}
}

func (cv *Code) IsEmpty() bool {
	return cv.ProjectRoot == ""
}

// OpenRecent opens a recently used file
func (cv *Code) OpenRecent(filename core.Filename) { //types:add
	empty := cv.IsEmpty()
	ext := strings.ToLower(filepath.Ext(string(filename)))
	if ext == ".code" {
		cv.openProject(filename)
	} else {
		cv.openPath(filename)
	}
	if empty {
		cv.UpdateFiles()
	}
}

// EditRecentPaths opens a dialog editor for editing the recent project paths list
func (cv *Code) EditRecentPaths() {
	d := core.NewBody("Recent project paths")
	core.NewText(d).SetType(core.TextSupporting).SetText("You can delete paths you no longer use")
	core.NewList(d).SetSlice(&RecentPaths)
	d.AddOKOnly().RunDialog(cv)
}

// OpenFile opens file in an open project if it has the same path as the file
// or in a new window.
func (cv *Code) OpenFile(fnm string) { //types:add
	abfn, _ := filepath.Abs(fnm)
	if strings.HasPrefix(abfn, string(cv.ProjectRoot)) {
		cv.ViewFile(core.Filename(abfn))
		return
	}
	for _, win := range core.AllRenderWindows.Windows() {
		msc := win.MainScene()
		cis := CodeInScene(msc)
		if cis == nil {
			continue
		}
		if strings.HasPrefix(abfn, string(cis.ProjectRoot)) {
			cis.ViewFile(core.Filename(abfn))
			return
		}
	}
	// fmt.Printf("open path: %s\n", ge.ProjectRoot)
	cv.openPath(core.Filename(abfn))
}

// SetWindowNameTitle sets the window name and title based on current project
// name, which is also shown at the start of the toolbar.
func (cv *Code) SetWindowNameTitle() {
	title := "Cogent Code • " + cv.Name
	cv.Scene.Body.SetTitle(title)
	if cv.projectName != nil && cv.projectName.This != nil {
		cv.projectName.Update()
	}
}

// OpenPath creates a new project by opening given path, which can either be a
// specific file or a folder containing multiple files of interest -- opens in
// current Code object if it is empty, changing the directory of its terminal
// to the project root, or otherwise opens a new window.
func (cv *Code) OpenPath(path core.Filename) *Code { //types:add
	core.SetWorkingDir(string(path))
	empty := cv.IsEmpty()
	ncv := cv.openPath(path)
	if empty {
		cv.UpdateFiles()
	}
	return ncv
}

// openPath creates a new project by opening given path, which can either be a
// specific file or a folder containing multiple files of interest -- opens in
// current Code object if it is empty, changing the directory of its terminal
// to the project root, or otherwise opens a new window.
func (cv *Code) openPath(path core.Filename) *Code { //types:add
	if gproj, has := CheckForProjectAtPath(string(path)); has {
		return cv.openProject(core.Filename(gproj))
	}
	if !cv.IsEmpty() {
		return NewCodeProjectPath(string(path))
	}
	cv.Defaults()
	root, pnm, fnm, ok := ProjectPathParse(string(path))
	if ok {
		os.Chdir(root)
		RecentPaths.AddPath(root, core.SystemSettings.SavedPathsMax)
		SavePaths()
		cv.ProjectRoot = core.Filename(root)
		cv.SetName(pnm)
		cv.Scene.SetName(pnm)
		cv.Settings.ProjectFilename = core.Filename(filepath.Join(root, pnm+".code"))
		cv.ProjectFilename = cv.Settings.ProjectFilename
		cv.Settings.ProjectRoot = cv.ProjectRoot
		cv.SetWindowNameTitle()
		// cv.UpdateFiles()
		cv.GuessMainLang()
		cv.LangDefaults()
		if fnm != "" {
			cv.NextViewFile(fnm)
		}
		cv.cdDefaultTerminal()
	}
	return cv
}

// OpenProject opens .code project file and its settings from given filename,
// in a standard toml-formatted file: in the current Code object if it is
// empty, changing the directory of its terminal to the project root.
func (cv *Code) OpenProject(filename core.Filename) *Code { //types:add
	core.SetWorkingDir(string(filename))
	empty := cv.IsEmpty()
	ncv := cv.openProject(filename)
	if empty {
		cv.UpdateFiles()
	}
	return ncv
}

// openProject opens .code project file and its settings from given filename,
// in a standard toml-formatted file: in the current Code object if it is
// empty, changing the directory of its terminal to the project root.
func (cv *Code) openProject(filename core.Filename) *Code { //types:add
	if !cv.IsEmpty() {
		return OpenCodeProject(string(filename))
	}
	cv.Defaults()
	if err := cv.Settings.Open(filename); err != nil {
		slog.Error("Project Settings had a loading error", "error", err)
	}
	root, pnm, _, ok := ProjectPathParse(string(filename))
	cv.Settings.ProjectRoot = core.Filename(root)
	cv.Settings.ProjectFilename = filename // should already be set but..
	if ok {
		os.Chdir(string(cv.Settings.ProjectRoot))
		cv.ProjectRoot = core.Filename(cv.Settings.ProjectRoot)
		RecentPaths.AddPath(string(filename), core.SystemSettings.SavedPathsMax)
		SavePaths()
		cv.SetName(pnm)
		cv.Scene.SetName(pnm)
		cv.ApplySettings()
		// cv.UpdateFiles()
		if cv.Settings.MainLang == fileinfo.Unknown {
			cv.GuessMainLang()
			cv.LangDefaults()
		}
		cv.guessVersionControl()
		cv.SetWindowNameTitle()
		cv.cdDefaultTerminal()
	}
	return cv
}

// NewProject creates a new project at given path, making a new folder in that
// path -- all Code projects are essentially defined by a path to a folder
// containing files.  If the folder already exists, then use OpenPath.
// Can also specify main language and version control type.
func (cv *Code) NewProject(path core.Filename, folder string, mainLang fileinfo.Known, versionControl vcs.Types) *Code { //types:add
	np := filepath.Join(string(path), folder)
	err := os.MkdirAll(np, 0775)
	if err != nil {
		core.MessageDialog(cv, translate.Sprintf("Could not make folder for project at: %v, err: %v", np, err), "Could not Make Folder")
		return nil
	}
	core.SetWorkingDir(np)
	nge := cv.openPath(core.Filename(np))
	nge.Settings.MainLang = mainLang
	nge.Settings.VersionControl = versionControl
	return nge
}

// NewFile creates a new file in the project
func (cv *Code) NewFile(filename string, addToVcs bool) { //types:add
	np := filepath.Join(string(cv.ProjectRoot), filename)
	f, err := os.OpenFile(np, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0666) // not truncating an existing file
	if err == nil {
		err = f.Close()
	}
	if err != nil {
		core.MessageDialog(cv, translate.Sprintf("Could not make new file at: %v, err: %v", np, err), "Could not Make File")
		return
	}
	cv.Files.UpdatePath(np)
	if addToVcs {
		nfn, ok := cv.Files.FindFile(np)
		if ok {
			nfn.AddToVCS()
		}
	}
}

// SaveProject saves project file containing custom project settings, in a
// standard toml-formatted file
func (cv *Code) SaveProject() { //types:add
	if cv.Settings.ProjectFilename == "" {
		return
	}
	cv.SaveProjectAs(cv.Settings.ProjectFilename)
	cv.SaveAllCheck(false, nil) // false = no cancel option
}

// SaveProjectIfExists saves project file containing custom project settings, in a
// standard toml-formatted file, only if it already exists -- returns true if saved
// saveAllFiles indicates if user should be prompted for saving all files
func (cv *Code) SaveProjectIfExists(saveAllFiles bool) bool {
	spell.Spell.SaveUserIfLearn()
	if cv.Settings.ProjectFilename == "" {
		return false
	}
	if _, err := os.Stat(string(cv.Settings.ProjectFilename)); os.IsNotExist(err) {
		return false // does not exist
	}
	cv.SaveProjectAs(cv.Settings.ProjectFilename)
	if saveAllFiles {
		cv.SaveAllCheck(false, nil)
	}
	return true
}

// SaveProjectAs saves project custom settings to given filename, in a standard
// toml-formatted file
// saveAllFiles indicates if user should be prompted for saving all files
// returns true if the user was prompted, false otherwise
func (cv *Code) SaveProjectAs(filename core.Filename) bool { //types:add
	spell.Spell.SaveUserIfLearn()
	RecentPaths.AddPath(string(filename), core.SystemSettings.SavedPathsMax)
	SavePaths()
	cv.Settings.ProjectFilename = filename
	cv.ProjectFilename = cv.Settings.ProjectFilename
	cv.GrabSettings()
	cv.Settings.Save(filename)
	core.SetWorkingDir(string(filename))
	cv.Files.UpdatePath(string(filename))
	cv.Changed = false
	return false
}

// SaveAllCheck -- check if any files have not been saved, and prompt to save them
// returns true if there were unsaved files, false otherwise.
// cancelOpt presents an option to cancel current command, in which case function is not called.
// if function is passed, then it is called in all cases except if the user selects cancel.
func (cv *Code) SaveAllCheck(cancelOpt bool, fun func()) bool {
	nch := cv.NChangedFiles()
	if nch == 0 {
		if fun != nil {
			fun()
		}
		return false
	}
	d := core.NewBody("There are Unsaved Files")
	core.NewText(d).SetType(core.TextSupporting).SetText(translate.Plural(nch, "In Project: %[1]v There is <b>%[2]d</b> opened file with <b>unsaved changes</b> -- do you want to save it?", "In Project: %[1]v There are <b>%[2]d</b> opened files with <b>unsaved changes</b> -- do you want to save all?", cv.Name, nch))
	d.AddBottomBar(func(bar *core.Frame) {
		if cancelOpt {
			d.AddCancel(bar).SetText("Cancel Command")
		}
		core.NewButton(bar).SetText("Don't Save").OnClick(func(e events.Event) {
			d.Close()
			if fun != nil {
				fun()
			}
		})
		core.NewButton(bar).SetText("Save All").OnClick(func(e events.Event) {
			d.Close()
			cv.SaveAllOpenFiles()
			if fun != nil {
				fun()
			}
		})
	})
	d.RunDialog(cv)
	return true
}

// ProjectPathParse parses given project path into a root directory (which could
// be the path or just the directory portion of the path, depending in whether
// the path is a directory or not), and a bool if all is good (otherwise error
// message has been reported). projnm is always the last directory of the path.
func ProjectPathParse(path string) (root, projnm, fnm string, ok bool) {
	if path == "" {
		return "", "blank", "", false
	}
	effpath := errors.Log1(filepath.EvalSymlinks(path))
	info, err := os.Lstat(effpath)
	if err != nil {
		emsg := fmt.Errorf("ProjectPathParse: Cannot open at given path: %q: Error: %v", effpath, err)
		log.Println(emsg)
		return
	}
	path, _ = filepath.Abs(path)
	dir, fn := filepath.Split(path)
	pathIsDir := info.IsDir()
	if pathIsDir {
		root = path
		projnm = fn
	} else {
		root = filepath.Clean(dir)
		_, projnm = filepath.Split(root)
		fnm = fn
	}
	ok = true
	return
}

// CheckForProjectAtPath checks if there is a .code project at the given path
// returns project path and true if found, otherwise false
func CheckForProjectAtPath(path string) (string, bool) {
	root, pnm, _, ok := ProjectPathParse(path)
	if !ok {
		return "", false
	}
	gproj := filepath.Join(root, pnm+".code")
	if _, err := os.Stat(gproj); os.IsNotExist(err) {
		return "", false // does not exist
	}
	return gproj, true
}

////////   Close / Quit Req

// NChangedFiles returns number of opened files with unsaved changes
func (cv *Code) NChangedFiles() int {
	return cv.OpenFiles.NChanged()
}

// AddCloseDialog adds the close dialog that automatically saves the project
// and prompts the user to save open files when they try to close the scene
// containing this code view.
func (cv *Code) AddCloseDialog() {
	cv.WidgetBase.AddCloseDialog(func(d *core.Body) bool {
		cv.SaveProjectIfExists(false) // don't prompt here, as we will do it now..
		nch := cv.NChangedFiles()
		if nch == 0 {
			cv.stopLangSvc()
			return false
		}
		d.SetTitle("Unsaved files")
		core.NewText(d).SetType(core.TextSupporting).SetText(translate.Plural(nch, "There is %d open file in %s with unsaved changes", "There are %d open files in %s with unsaved changes", nch, cv.Name))
		d.AddBottomBar(func(bar *core.Frame) {
			d.AddOK(bar).SetText("Close without saving").OnClick(func(e events.Event) {
				cv.stopLangSvc()
				cv.Scene.Close()
			})
			core.NewButton(bar).SetText("Save and close").OnClick(func(e events.Event) {
				cv.SaveAllOpenFiles()
				cv.stopLangSvc()
				cv.Scene.Close()
			})
		})
		return true
	})
}

// stopLangSvc stops the language service for this window, if any,
// shutting down its language servers, when the window is closing.
func (cv *Code) stopLangSvc() {
	if cv.langSvc != nil {
		cv.langSvc.Stop() // kept, stopped, in case of further calls
	}
}

////////   Project window

// NewCodeProjectPath creates a new Code window with a new Code project for given
// path, returning the window and the path
func NewCodeProjectPath(path string) *Code {
	root, projnm, _, _ := ProjectPathParse(path)
	return NewCodeWindow(path, projnm, root, true)
}

// OpenCodeProject creates a new Code window opened to given Code project,
// returning the window and the path
func OpenCodeProject(projfile string) *Code {
	pp := &ProjectSettings{}
	if err := pp.Open(core.Filename(projfile)); err != nil {
		slog.Debug("Project Settings had a loading error", "error", err)
	}
	path := string(pp.ProjectRoot)
	root, projnm, _, _ := ProjectPathParse(path)
	return NewCodeWindow(projfile, projnm, root, false)
}

// CodeInScene returns the Code in the given scene, or nil if there is
// none, including for a nil scene: a new window has no main scene until
// its stage is pushed.
func CodeInScene(sc *core.Scene) *Code {
	if sc == nil || sc.Body == nil {
		return nil
	}
	return tree.ChildByType[*Code](sc.Body)
}

var openFilesDone = false

// NewCodeWindow is common code for Open CodeWindow from Project or Path
func NewCodeWindow(path, projnm, root string, doPath bool) *Code {
	appnm := "Cogent Code • "
	winm := appnm + projnm
	if w := core.AllRenderWindows.FindName(winm); w != nil {
		sc := w.MainScene()
		cv := CodeInScene(sc)
		if cv != nil && string(cv.ProjectRoot) == root {
			w.Raise()
			return cv
		}
	}
	b := core.NewBody(winm).SetTitle(winm)
	cv := NewCode(b)
	cv.Defaults()
	b.AddTopBar(func(bar *core.Frame) {
		tb := core.NewToolbar(bar)
		tb.Maker(cv.MakeToolbar)
		tb.AddOverflowMenu(cv.OverflowMenu)
	})
	cv.Update() // get first pass so settings stick

	b.OnShow(func(e events.Event) {
		if openFilesDone || path != "" {
			return
		}
		ofn := system.TheApp.OpenFiles()
		if len(ofn) == 0 {
			return
		}
		openFilesDone = true
		path, _ = filepath.Abs(ofn[0])
		_, projnm, _, _ := ProjectPathParse(path)
		if projnm != "" {
			cv.openProject(core.Filename(path))
		} else {
			cv.openPath(core.Filename(path))
		}
	})
	b.Scene.On(events.OSOpenFiles, func(e events.Event) {
		of := e.(*events.OSFiles)
		for _, fn := range of.Files {
			cv.ViewFile(core.Filename(fn))
		}
	})

	if doPath {
		cv.openPath(core.Filename(path))
	} else {
		cv.openProject(core.Filename(path))
	}

	b.NewWindow().Run()
	return cv
}
