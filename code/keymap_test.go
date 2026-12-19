// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package code

import (
	"strings"
	"testing"

	"cogentcore.org/core/events/key"
	"cogentcore.org/core/keymap"
	"github.com/stretchr/testify/assert"
)

// TestDefaultKeys tests that the default keyboard shortcuts of Code, for
// each standard key map, do not use the chords of its key functions, so
// that they keep their standard functions (as Control+. for Complete), and
// that its key sequences start with its MultiA and MultiB chords.
func TestDefaultKeys(t *testing.T) {
	for _, m := range keymap.StandardMaps {
		keys := DefaultKeys(&m.Map)
		assert.NotEmpty(t, keys, m.Name)
		for c := range keys {
			_, used := m.Map[c]
			assert.False(t, used, "%s: %s is a standard key", m.Name, c)
			if first, _, seq := strings.Cut(string(c), " "); seq {
				kf := m.Map[key.Chord(first)]
				assert.True(t, kf == keymap.MultiA || kf == keymap.MultiB, "%s: %s starts with a key sequence", m.Name, c)
			}
		}
		for _, f := range []KeyFunctions{KeyNextPanel, KeyFileOpen, KeyBufSave, KeyRunProject, KeyProblems} {
			assert.NotEmpty(t, keys.chords(f), "%s: %v has a key", m.Name, f)
		}
	}
}

// TestKeysMapChange tests that the key sequences of the keyboard shortcuts
// of Code start with the chords of the active key map after it changes,
// with the changes made to them.
func TestKeysMapChange(t *testing.T) {
	prevMap, prevKeys, prevKnown, prevKeysMap := keymap.ActiveMapName, Settings.Keys, Settings.KeysKnown, Settings.KeysMap
	defer func() {
		keymap.SetActiveMapName(prevMap)
		Settings.Keys, Settings.KeysKnown, Settings.KeysMap = prevKeys, prevKnown, prevKeysMap
	}()
	keymap.SetActiveMapName("LinuxStandard") // Control+E for MultiB
	Settings.Keys, Settings.KeysKnown, Settings.KeysMap = nil, nil, ""
	Settings.addDefaultKeys()
	f, ok := keyOf("Control+E o")
	assert.True(t, ok)
	assert.Equal(t, KeyNextPanel, f)
	delete(Settings.Keys, "Control+E r")
	Settings.Keys["Control+E z"] = KeyRunProject // a change

	keymap.SetActiveMapName("MacEmacs") // Control+X for MultiB
	f, ok = keyOf("Control+X o")
	assert.True(t, ok)
	assert.Equal(t, KeyNextPanel, f)
	f, ok = keyOf("Control+X z")
	assert.True(t, ok, "the changed key")
	assert.Equal(t, KeyRunProject, f)
	_, ok = keyOf("Control+X r")
	assert.False(t, ok, "the removed key")
	_, ok = keyOf("Control+E o")
	assert.False(t, ok)
	assert.True(t, startsKeySequence("Control+X"))
}
