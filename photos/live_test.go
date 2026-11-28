// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package photos

import (
	"os"
	"path/filepath"
	"testing"

	"cogentcore.org/core/core"
	"cogentcore.org/core/styles"
	"cogentcore.org/core/styles/units"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestPlayLive tests playing the video of a Live Photo in the viewer, in
// place of the photo, which is shown again at its end, and the Live
// button, which is there for Live Photos only.
func TestPlayLive(t *testing.T) {
	home, _ := os.UserHomeDir()
	mov := filepath.Join(home, "Pictures", "CogentPhotos", "All", "vid_2015_08_10_18_55_34_n0.mov")
	if _, err := os.Stat(mov); err != nil {
		t.Skip("no real videos")
	}
	lib := smallLibrary(t, 2)
	phs := lib.Photos(nil)
	live := phs[0]
	tmp := filepath.Join(t.TempDir(), "IMG_0001.MOV")
	require.NoError(t, copyFile(tmp, mov))
	require.NoError(t, lib.addLive(live, tmp))
	b := core.NewBody()
	a := NewApp(b)
	a.Styler(func(s *styles.Style) {
		s.Min.Set(units.Dp(1200), units.Dp(600))
	})
	a.shown = allKey
	core.RenderImage(b, func() {
		b.AsyncLock()
		a.lib = lib
		a.grid.lib = lib
		a.refresh()
		b.AsyncUnlock()
	}, func() {
		has := func(name string) bool {
			for _, c := range a.viewer.Children {
				if c.AsTree().Name == name {
					return true
				}
			}
			return false
		}
		b.AsyncLock()
		a.viewer.SetPhoto(phs[1])
		assert.False(t, has("live"), "not a Live Photo")
		a.viewer.SetPhoto(live)
		assert.True(t, has("live"))
		assert.Contains(t, a.viewer.infoText(), "Live Photo")
		a.PlayLive()
		vp := a.viewer.player
		require.NotNil(t, vp)
		b.AsyncUnlock()
		waitFor(t, b, func() bool { return vp.IsPlaying() })
		b.AsyncLock()
		assert.True(t, vp.IsPlaying(), "playing")
		b.AsyncUnlock()
		vp.playback().Seek(vp.playback().Media.Duration - 50e6) // near its end
		waitFor(t, b, func() bool { return a.viewer.player == nil })
		b.AsyncLock()
		assert.Nil(t, a.viewer.player, "the photo again")
		assert.Equal(t, live, a.viewer.Photo)
		b.AsyncUnlock()
	})
}
