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
	return defaultKeys(km, false)
}

// defaultKeys returns [DefaultKeys], with all of them if all, including
// those whose chords the key map uses.
func defaultKeys(km *keymap.Map, all bool) KeyMap {
	keys := KeyMap{}
	add := func(c key.Chord, f KeyFunctions) {
		if _, used := (*km)[c]; all || !used {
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

// syncKeys updates the keyboard shortcuts of Code, [SettingsData.Keys],
// as the [DefaultKeys] of the active key map with the changes from them
// that are saved, [SettingsData.KeyChanges] and [SettingsData.KeysRemoved],
// so that new and changed defaults apply to the keys that were not
// changed. The changes are first updated from the keys, as edited in the
// settings, and the key sequences of the changes are moved to the
// chords of the active key map if it is not the one that they are for
// ([SettingsData.KeysMap]).
func (se *SettingsData) syncKeys() {
	if keymap.ActiveMap == nil {
		return
	}
	if se.OldKeys != nil {
		se.migrateKeys()
	} else if se.Keys != nil && se.keysDefaults != nil {
		se.KeyChanges, se.KeysRemoved = keymap.KeyChanges(se.Keys, se.keysDefaults)
	}
	if am := keymap.ActiveMapName; se.KeysMap != am {
		if old := availableMap(se.KeysMap); old != nil {
			remap := remapKeySequences(old, keymap.ActiveMap)
			changes := KeyMap{}
			for c, f := range se.KeyChanges {
				changes[remap(c)] = f
			}
			for i, c := range se.KeysRemoved {
				se.KeysRemoved[i] = remap(c)
			}
			se.KeyChanges = changes
		}
		se.KeysMap = am
	}
	se.keysDefaults = DefaultKeys(keymap.ActiveMap)
	se.Keys = keymap.ApplyKeyChanges(se.keysDefaults, se.KeyChanges, se.KeysRemoved)
}

// availableMap returns the available key map of the given name, or nil if
// there is none, or if the name is empty, as it is before it is first set.
func availableMap(name keymap.MapName) *keymap.Map {
	if name == "" {
		return nil
	}
	km, _, _ := keymap.AvailableMaps.MapByName(name)
	return km
}

// migrateKeys converts the keyboard shortcuts saved by earlier versions,
// which saved all of them ([SettingsData.OldKeys]), to the changes from the
// defaults: a key with any default function of its chord, for any key map,
// is a default one (as Control+/ for comment out, which earlier versions
// added for the Emacs key maps too, where it is Undo), and the default keys
// of the commands then known ([SettingsData.KeysKnown]) that are not there
// were removed.
func (se *SettingsData) migrateKeys() {
	km := availableMap(se.KeysMap)
	if km == nil {
		km = keymap.ActiveMap
		se.KeysMap = keymap.ActiveMapName
	}
	all := defaultKeys(km, true)
	se.KeyChanges, se.KeysRemoved = nil, nil
	for c, f := range se.OldKeys {
		if df, ok := all[c]; !ok || df != f {
			if se.KeyChanges == nil {
				se.KeyChanges = KeyMap{}
			}
			se.KeyChanges[c] = f
		}
	}
	for c, f := range DefaultKeys(km) {
		if _, ok := se.OldKeys[c]; !ok && slices.Contains(se.KeysKnown, f) {
			se.KeysRemoved = append(se.KeysRemoved, c)
		}
	}
	slices.Sort(se.KeysRemoved)
	se.OldKeys, se.KeysKnown = nil, nil
}

// keys returns the keyboard shortcuts of Code (see [SettingsData.syncKeys]),
// for the active key map.
func (se *SettingsData) keys() KeyMap {
	if se.Keys == nil || se.KeysMap != keymap.ActiveMapName {
		se.syncKeys()
	}
	return se.Keys
}

// remapKeySequences returns a function that returns the given chord with
// a first chord of [keymap.MultiA] or [keymap.MultiB] of the old key map
// replaced by the first chord of the same function of the new one, as
// Control+X on the Mac and Control+E elsewhere, so that key sequences keep
// working when the key map is changed.
func remapKeySequences(old, km *keymap.Map) func(c key.Chord) key.Chord {
	prefix := map[key.Chord]key.Chord{} // old first chord -> new
	for _, kf := range []keymap.Functions{keymap.MultiA, keymap.MultiB} {
		if cs := km.ChordFor(kf); cs != "" {
			nc := key.Chord(strings.Split(string(cs), "\n")[0])
			for c, f := range *old {
				if f == kf {
					prefix[c] = nc
				}
			}
		}
	}
	return func(c key.Chord) key.Chord {
		if first, rest, seq := strings.Cut(string(c), " "); seq {
			if nc, has := prefix[key.Chord(first)]; has {
				return nc + " " + key.Chord(rest)
			}
		}
		return c
	}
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
