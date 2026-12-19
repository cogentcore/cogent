// Copyright (c) 2018, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package code

import (
	"slices"
	"strings"

	"cogentcore.org/core/events/key"
	"cogentcore.org/core/keymap"
)

// KeyFunctions are the commands of Cogent Code that have keyboard
// shortcuts of its own, in [SettingsData.Keys], which can be key sequences
// of two chords (as Control+X o), in addition to the standard
// [keymap.Functions] of the key map in the core settings, which Code uses
// as they are (as [keymap.Complete] for [Code.Lookup]) and does not change.
type KeyFunctions int32 //enums:enum -trim-prefix Key

const (
	// move to next panel to the right
	KeyNextPanel KeyFunctions = iota

	// move to prev panel to the left
	KeyPrevPanel

	// open a new file in active texteditor
	KeyFileOpen

	// select an open buffer to edit in active texteditor
	KeyBufSelect

	// open active file in other view
	KeyBufClone

	// save active texteditor buffer to its file
	KeyBufSave

	// save as active texteditor buffer to its file
	KeyBufSaveAs

	// close active texteditor buffer
	KeyBufClose

	// execute a command on active texteditor buffer
	KeyExecCmd

	// copy rectangle
	KeyRectCopy

	// cut rectangle
	KeyRectCut

	// paste rectangle
	KeyRectPaste

	// copy selection to named register
	KeyRegCopy

	// paste selection from named register
	KeyRegPaste

	// comment out region
	KeyCommentOut

	// indent region
	KeyIndent

	// jump to line (as [keymap.Jump])
	KeyJump

	// set named splitter config
	KeySetSplit

	// build overall project
	KeyBuildProject

	// run overall project
	KeyRunProject

	// report problems with open files.
	KeyProblems

	// move to next problem (if problems tab open).
	KeyNextProblem

	// show signature help for the callable at the cursor
	KeySignatureHelp

	// expand the selection to the next larger syntactic element
	KeyExpandSelection

	// shrink the selection to the next smaller syntactic element
	KeyShrinkSelection
)

// KeyMap is a map of the keyboard shortcuts of the commands of Cogent
// Code, by their chords, which can be key sequences of two chords
// (as Control+X o).
type KeyMap map[key.Chord]KeyFunctions

// defaultSingleKeys are the default keyboard shortcuts of single chords
// (see [DefaultKeys]).
var defaultSingleKeys = KeyMap{
	"Control+Tab":             KeyNextPanel,
	"Control+Shift+Tab":       KeyPrevPanel,
	"Control+/":               KeyCommentOut,
	"Control+Shift+Space":     KeySignatureHelp,
	"Control+Shift+UpArrow":   KeyExpandSelection,
	"Control+Shift+DownArrow": KeyShrinkSelection,
}

// defaultMultiBKeys are the default second chords of the key sequences
// that start with a chord of [keymap.MultiB] (as Control+X on the Mac),
// as in emacs (see [DefaultKeys]).
var defaultMultiBKeys = KeyMap{
	"o":         KeyNextPanel,
	"Control+O": KeyNextPanel,
	"p":         KeyPrevPanel,
	"Control+P": KeyPrevPanel,
	"f":         KeyFileOpen,
	"Control+F": KeyFileOpen,
	"b":         KeyBufSelect,
	"Control+B": KeyBufSelect,
	"s":         KeyBufSave,
	"Control+S": KeyBufSave,
	"w":         KeyBufSaveAs,
	"Control+W": KeyBufSaveAs,
	"k":         KeyBufClose,
	"Control+K": KeyBufClose,
	"c":         KeyExecCmd,
	"Control+C": KeyExecCmd,
	"x":         KeyRegCopy,
	"g":         KeyRegPaste,
	"Control+X": KeyRectCut,
	"Control+Y": KeyRectPaste,
	"Alt+∑":     KeyRectCopy,
	"i":         KeyIndent,
	"Control+I": KeyIndent,
	"j":         KeyJump,
	"Control+J": KeyJump,
	"v":         KeySetSplit,
	"Control+V": KeySetSplit,
	"m":         KeyBuildProject,
	"Control+M": KeyBuildProject,
	"r":         KeyRunProject,
	"Control+R": KeyRunProject,
}

// defaultMultiAKeys are the default second chords of the key sequences
// that start with a chord of [keymap.MultiA] (as Control+C on the Mac)
// (see [DefaultKeys]).
var defaultMultiAKeys = KeyMap{
	"c":         KeyExecCmd,
	"Control+C": KeyExecCmd,
	"o":         KeyBufClone,
	"Control+O": KeyBufClone,
	"p":         KeyProblems,
	"Control+P": KeyProblems,
	"n":         KeyNextProblem,
	"Control+N": KeyNextProblem,
	"k":         KeyCommentOut,
	"Control+K": KeyCommentOut,
}

// DefaultKeys returns the default keyboard shortcuts of the commands of
// Cogent Code for the given key map (the active one in the core
// settings): its key sequences start with the chords of the
// [keymap.MultiA] and [keymap.MultiB] key functions of the key map (as
// Control+C and Control+X on the Mac, and Control+B and Control+E
// elsewhere), and the chords of its other key functions are not used, so
// that they keep their standard functions.
func DefaultKeys(km *keymap.Map) KeyMap {
	keys := KeyMap{}
	add := func(c key.Chord, f KeyFunctions) {
		if _, used := (*km)[c]; !used {
			keys[c] = f
		}
	}
	for c, f := range defaultSingleKeys {
		add(c, f)
	}
	for c, kf := range *km {
		var seqs KeyMap
		switch kf {
		case keymap.MultiA:
			seqs = defaultMultiAKeys
		case keymap.MultiB:
			seqs = defaultMultiBKeys
		default:
			continue
		}
		for c2, f := range seqs {
			add(c+" "+c2, f)
		}
	}
	return keys
}

// addDefaultKeys adds the default keyboard shortcuts ([DefaultKeys]) of
// the commands that are not in [SettingsData.KeysKnown] to
// [SettingsData.Keys], for chords that are free: all of them at first, and
// those of new commands after, as in Cogent Mail.
func (se *SettingsData) addDefaultKeys() {
	if se.Keys == nil {
		se.Keys = KeyMap{}
	}
	se.updateKeysMap()
	for c, f := range DefaultKeys(keymap.ActiveMap) {
		if _, used := se.Keys[c]; !used && !slices.Contains(se.KeysKnown, f) {
			se.Keys[c] = f
		}
	}
	se.KeysKnown = KeyFunctionsValues()
	se.KeysMap = keymap.ActiveMapName
}

// keys returns the keyboard shortcuts of Code, [DefaultKeys] before they
// are set (see [SettingsData.addDefaultKeys]), with the key sequences for
// the active key map (see [SettingsData.updateKeysMap]).
func (se *SettingsData) keys() KeyMap {
	if se.Keys == nil {
		return DefaultKeys(keymap.ActiveMap)
	}
	se.updateKeysMap()
	return se.Keys
}

// updateKeysMap updates the key sequences of [SettingsData.Keys] for the
// active key map in the core settings, if it is not the one that they are
// for ([SettingsData.KeysMap]): those that start with a chord of
// [keymap.MultiA] or [keymap.MultiB] of that one start with the first
// chord of the same function in the active one, as Control+X on the Mac and
// Control+E elsewhere, so that they keep working when the key map is
// changed, with any changes made to them.
func (se *SettingsData) updateKeysMap() {
	am := keymap.ActiveMapName
	if se.KeysMap == am || keymap.ActiveMap == nil {
		return
	}
	defer func() { se.KeysMap = am }()
	old, _, ok := keymap.AvailableMaps.MapByName(se.KeysMap)
	if !ok || se.Keys == nil {
		return
	}
	prefix := map[key.Chord]key.Chord{} // old first chord -> new
	for _, kf := range []keymap.Functions{keymap.MultiA, keymap.MultiB} {
		if cs := keymap.ActiveMap.ChordFor(kf); cs != "" {
			nc := key.Chord(strings.Split(string(cs), "\n")[0])
			for c, f := range *old {
				if f == kf {
					prefix[c] = nc
				}
			}
		}
	}
	keys := KeyMap{}
	for c, f := range se.Keys {
		if first, rest, seq := strings.Cut(string(c), " "); seq {
			if nc, has := prefix[key.Chord(first)]; has {
				c = nc + " " + key.Chord(rest)
			}
		}
		keys[c] = f
	}
	se.Keys = keys
}

// keyOf returns the command of Code of the given chord, which can be a key
// sequence, if it has one in [SettingsData.Keys].
func keyOf(kc key.Chord) (KeyFunctions, bool) {
	for c, f := range Settings.keys() {
		if c == kc || c.PlatformChord() == kc {
			return f, true
		}
	}
	return 0, false
}

// startsKeySequence returns whether the given chord is the first of a key
// sequence of a command of Code in [SettingsData.Keys]: of one of the
// given commands, if any are given.
func startsKeySequence(kc key.Chord, of ...KeyFunctions) bool {
	for c, f := range Settings.keys() {
		first, _, seq := strings.Cut(string(c), " ")
		if !seq || (len(of) > 0 && !slices.Contains(of, f)) {
			continue
		}
		if fc := key.Chord(first); fc == kc || fc.PlatformChord() == kc {
			return true
		}
	}
	return false
}

// chords returns the chords of the given command in the key map, the
// shortest first.
func (km KeyMap) chords(kf KeyFunctions) []key.Chord {
	var res []key.Chord
	for c, f := range km {
		if f == kf {
			res = append(res, c)
		}
	}
	slices.SortFunc(res, func(a, b key.Chord) int {
		if len(a) != len(b) {
			return len(a) - len(b)
		}
		return strings.Compare(string(a), string(b))
	})
	return res
}

// Chord returns the shortest chord of the command in [SettingsData.Keys],
// as shown on its buttons, or "" if it has none.
func (kf KeyFunctions) Chord() key.Chord {
	if cs := Settings.keys().chords(kf); len(cs) > 0 {
		return cs[0]
	}
	return ""
}
