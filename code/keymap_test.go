// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package code

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cogentcore.org/core/base/iox/tomlx"
	"github.com/stretchr/testify/require"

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
	saveKeySettings(t)
	keymap.SetActiveMapName("LinuxStandard") // Control+E for MultiB
	Settings.syncKeys()
	f, ok := keyOf("Control+E o")
	assert.True(t, ok)
	assert.Equal(t, KeyNextPanel, f)
	delete(Settings.Keys, "Control+E r")
	Settings.Keys["Control+E z"] = KeyRunProject // a change
	Settings.syncKeys()                          // (as when the settings are applied)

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

// TestAvailableMap tests that an empty key map name, as before it is first
// set, is not looked up, which logs an error.
func TestAvailableMap(t *testing.T) {
	assert.Nil(t, availableMap(""))
	assert.NotNil(t, availableMap("MacEmacs"))
}

// saveKeySettings saves the key map and the key settings, restoring them
// at the end of the test, and resets the key settings.
func saveKeySettings(t *testing.T) {
	prevMap := keymap.ActiveMapName
	prev := *Settings
	t.Cleanup(func() {
		keymap.SetActiveMapName(prevMap)
		*Settings = prev
	})
	Settings.Keys, Settings.KeyChanges, Settings.KeysRemoved, Settings.KeysMap = nil, nil, nil, ""
	Settings.OldKeys, Settings.KeysKnown, Settings.keysDefaults = nil, nil, nil
}

// TestKeyChangesSaved tests that only the changes of the keyboard shortcuts
// from the defaults are saved, so that new and changed defaults apply to
// the others.
func TestKeyChangesSaved(t *testing.T) {
	saveKeySettings(t)
	keymap.SetActiveMapName("MacEmacs")
	Settings.syncKeys()
	assert.Empty(t, Settings.KeyChanges)
	assert.Empty(t, Settings.KeysRemoved)
	delete(Settings.Keys, "Control+X r")
	Settings.Keys["Control+X z"] = KeyRunProject
	Settings.Keys["Control+X o"] = KeyBufClose
	Settings.syncKeys()
	assert.Equal(t, KeyMap{"Control+X z": KeyRunProject, "Control+X o": KeyBufClose}, Settings.KeyChanges)
	assert.Equal(t, []key.Chord{"Control+X r"}, Settings.KeysRemoved)

	fnm := filepath.Join(t.TempDir(), "settings.toml")
	require.NoError(t, tomlx.Save(Settings, fnm))
	b, err := os.ReadFile(fnm)
	require.NoError(t, err)
	assert.NotContains(t, string(b), "'Control+X f'", "a default key is not saved")
	assert.Contains(t, string(b), "'Control+X z'")

	// a new default key of a chord that is not changed applies
	sd := &SettingsData{}
	require.NoError(t, tomlx.Open(sd, fnm))
	defaultMultiBKeys["Control+Q"] = KeyJump
	defer delete(defaultMultiBKeys, "Control+Q")
	sd.syncKeys()
	assert.Equal(t, KeyJump, sd.Keys["Control+X Control+Q"], "a new default")
	assert.Equal(t, KeyBufClose, sd.Keys["Control+X o"], "a change")
	_, ok := sd.Keys["Control+X r"]
	assert.False(t, ok, "removed")
}

// TestMigrateKeys tests that the keyboard shortcuts saved by earlier
// versions, all of them, are converted to their changes from the defaults.
func TestMigrateKeys(t *testing.T) {
	saveKeySettings(t)
	keymap.SetActiveMapName("MacEmacs")
	old := defaultKeys(keymap.ActiveMap, true) // (with Control+/, as the earlier versions added)
	delete(old, "Control+X r")
	old["Control+X z"] = KeyRunProject
	fnm := filepath.Join(t.TempDir(), "settings.toml")
	require.NoError(t, tomlx.Save(map[string]any{"Keys": old, "KeysKnown": KeyFunctionsValues(), "KeysMap": "MacEmacs"}, fnm))
	sd := &SettingsData{}
	require.NoError(t, tomlx.Open(sd, fnm))
	require.NotEmpty(t, sd.OldKeys)
	sd.syncKeys()
	assert.Equal(t, KeyMap{"Control+X z": KeyRunProject}, sd.KeyChanges)
	assert.Equal(t, []key.Chord{"Control+X r"}, sd.KeysRemoved)
	assert.Nil(t, sd.OldKeys)
	_, ok := sd.Keys["Control+/"]
	assert.False(t, ok, "Control+/ is Undo in the Emacs key maps")
}
