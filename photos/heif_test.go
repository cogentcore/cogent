// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package photos

import (
	"os"
	"path/filepath"
	"testing"

	"cogentcore.org/core/base/imagex/heic"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// heifRotation returns the angle of the irot property of the primary
// image of the given HEIF data, -1 if it has none.
func heifRotation(t *testing.T, data []byte) int {
	top, err := heifBoxes(data, 0, len(data))
	require.NoError(t, err)
	meta, _ := findBox(top, "meta")
	mb, err := heifBoxes(data, meta.body+4, meta.end)
	require.NoError(t, err)
	iprp, _ := findBox(mb, "iprp")
	pb, err := heifBoxes(data, iprp.body, iprp.end)
	require.NoError(t, err)
	ipco, _ := findBox(pb, "ipco")
	props, err := heifBoxes(data, ipco.body, ipco.end)
	require.NoError(t, err)
	for _, p := range props {
		if p.typ == "irot" {
			return int(data[p.body])
		}
	}
	return -1
}

// TestRotateHEIC tests rotating HEIC photos of an iPhone, which writes
// their orientation into their metadata and into the irot property of
// their container, which is added to those that are upright, without
// changing the image.
func TestRotateHEIC(t *testing.T) {
	home, _ := os.UserHomeDir()
	src := filepath.Join(home, "Pictures", "CogentPhotos", "All")
	// one upright, without irot, and one turned, with it
	for _, name := range []string{"img_2026_11_21_19_46_15_n0.heic", "img_2026_10_15_08_33_33_n0.heic"} {
		if _, err := os.Stat(filepath.Join(src, name)); err != nil {
			t.Skip("no real photos")
		}
		fn := filepath.Join(t.TempDir(), name)
		require.NoError(t, copyFile(fn, filepath.Join(src, name)))
		ph := &Photo{}
		require.NoError(t, ph.readExif(fn))
		size, err := heic.Size(fn)
		require.NoError(t, err)
		start := ph.Orient
		for i := 1; i <= 4; i++ {
			ph.Rotation = 90
			require.NoError(t, writeExif(ph, fn))
			data, err := os.ReadFile(fn)
			require.NoError(t, err)
			angle, err := irotAngle(ph.Orient)
			require.NoError(t, err)
			assert.Equal(t, angle, max(0, heifRotation(t, data)), "rotation %d", i)
			fp := &Photo{}
			require.NoError(t, fp.readExif(fn))
			assert.Equal(t, ph.Orient, fp.Orient)
			sz, err := heic.Size(fn)
			require.NoError(t, err)
			assert.Equal(t, size, sz)
			img, err := openPhoto(fp, fn, 200)
			require.NoError(t, err)
			b := img.Bounds()
			if i%2 == 1 {
				assert.Equal(t, size.X > size.Y == (start == Rotated0 || start == Rotated180), b.Dx() < b.Dy(), "turned")
			}
		}
		assert.Equal(t, start, ph.Orient, "around")
	}
}
