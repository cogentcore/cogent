// Copyright (c) 2023, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package code

import (
	"fmt"
	"log/slog"

	"cogentcore.org/core/core"
	"cogentcore.org/core/events"
	"cogentcore.org/core/keymap"
	"cogentcore.org/core/styles/states"
)

func (cv *Code) codeKeys(e events.Event) {
	if tv := cv.ActiveEditor(); tv != nil && tv.StateIs(states.Focused) {
		cv.LangSvc().ScheduleSigHelp(tv) // after the editor handles the key
	}
	kc := e.KeyChord()
	kf := keymap.Of(kc)
	if core.DebugSettings.KeyEventTrace {
		slog.Info("Code KeyInput", "widget", cv, "keyFunction", kf, "keyChord", kc)
	}
	if kft := keymap.OfFallback(kc); (kft == keymap.NextTab || kft == keymap.PrevTab) && cv.KeySeq1 == "" {
		// the keys for the tabs go to them (core.Tabs) in the read-only
		// editors in them (command output), as in terminals, rather
		// than selecting
		if ed := cv.focusedTabsEditor(); ed != nil && ed.IsReadOnly() {
			core.TabKeys(ed, e)
			if e.IsHandled() {
				return
			}
		}
	}
	if tm := cv.focusedTerminal(); tm != nil {
		cv.lastTerminal = tm
		cv.terminalKeys(tm, e, kc)
		return
	}
	// not in a key sequence (Control+X Control+K etc)
	if cv.KeySeq1 == "" && isKillKey(e) && cv.clearOutputTab() {
		e.SetHandled()
		return
	}
	if cv.KeySeq1 != "" {
		kc2 := cv.KeySeq1 + " " + kc
		if f, ok := keyOf(kc2); ok {
			e.SetHandled()
			cv.SetStatus(string(kc2))
			cv.KeySeq1 = ""
			cv.keyFunction(f)
			return
		}
		kf2 := keymap.Of(kc2)
		if kf2 == keymap.None || kf == keymap.CancelSelect || kc == "Escape" {
			if core.DebugSettings.KeyEventTrace {
				fmt.Printf("KeyMap sequence: %v aborted\n", cv.KeySeq1)
			}
			cv.SetStatus(string(cv.KeySeq1) + " -- aborted")
			e.SetHandled() // abort key sequence, don't send esc to anyone else
			cv.KeySeq1 = ""
			return
		}
		cv.SetStatus(string(kc2))
		cv.KeySeq1 = ""
		kf = kf2
	} else {
		if f, ok := keyOf(kc); ok {
			e.SetHandled()
			cv.keyFunction(f)
			return
		}
		if kf == keymap.MultiA || kf == keymap.MultiB || startsKeySequence(kc) {
			e.SetHandled()
			tv := cv.ActiveEditor()
			if tv != nil {
				tv.CancelComplete()
			}
			cv.KeySeq1 = e.KeyChord()
			cv.SetStatus(string(cv.KeySeq1))
			if core.DebugSettings.KeyEventTrace {
				fmt.Printf("KeyMap sequence needs 2 after: %v\n", cv.KeySeq1)
			}
			return
		} else if kf != keymap.None {
			if core.DebugSettings.KeyEventTrace {
				fmt.Printf("KeyMap got in one: %v = %v\n", cv.KeySeq1, kf)
			}
		}
	}

	atv := cv.ActiveEditor()
	switch kf {
	case keymap.Find:
		e.SetHandled()
		if atv != nil && atv.HasSelection() {
			cv.Settings.Find.Find = string(atv.Selection().ToBytes())
		}
		cv.CallFind(atv)
	case keymap.Complete:
		// the lookup at the cursor, which shows the completions, after the
		// quick fixes of an error there and go to definition
		e.SetHandled()
		cv.Lookup()
	}
}

// keyFunction does the given command of Code, of its keyboard shortcut
// in [SettingsData.Keys].
func (cv *Code) keyFunction(kf KeyFunctions) {
	atv := cv.ActiveEditor()
	switch kf {
	case KeyNextPanel:
		cv.FocusNextPanel()
	case KeyPrevPanel:
		cv.FocusPrevPanel()
	case KeyFileOpen:
		cv.CallViewFile(atv)
	case KeyBufSelect:
		cv.SelectOpenFile()
	case KeyBufClone:
		cv.CloneActiveView()
	case KeyBufSave:
		cv.SaveActiveView()
	case KeyBufSaveAs:
		cv.CallSaveActiveViewAs(atv)
	case KeyBufClose:
		cv.CloseActiveView()
	case KeyExecCmd:
		core.CallFunc(atv, cv.ExecCmd)
	case KeyRectCut:
		cv.CutRect()
	case KeyRectCopy:
		cv.CopyRect()
	case KeyRectPaste:
		cv.PasteRect()
	case KeyRegCopy:
		core.CallFunc(atv, cv.RegisterCopy)
	case KeyRegPaste:
		cv.RegisterPaste(atv)
	case KeyCommentOut:
		cv.CommentOut()
	case KeyIndent:
		cv.Indent()
	case KeyJump:
		tv := cv.ActiveEditor()
		if tv != nil {
			tv.JumpToLinePrompt()
		}
	case KeySetSplit:
		cv.CallSplitsSetView(atv)
	case KeyBuildProject:
		cv.RunBuild()
	case KeyRunProject:
		cv.Run()
	case KeyProblems:
		cv.ShowProblems(cv.Settings.ProblemsLoc)
	case KeyNextProblem:
		cv.NextProblem()
	case KeySignatureHelp:
		cv.ShowSignatureHelp()
	case KeyExpandSelection:
		cv.ExpandSelection()
	case KeyShrinkSelection:
		cv.ShrinkSelection()
	}
}
