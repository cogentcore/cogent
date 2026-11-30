// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package photos

import (
	"archive/zip"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// writeTakeoutJSON writes the JSON file of a photo of a Takeout export.
func writeTakeoutJSON(t *testing.T, fn, title string, taken time.Time, desc string, lat, long float64) {
	t.Helper()
	m := map[string]any{"title": title, "description": desc,
		"photoTakenTime": map[string]string{"timestamp": strconv.FormatInt(taken.Unix(), 10)},
		"geoData":        map[string]float64{"latitude": lat, "longitude": long}}
	b, err := json.Marshal(m)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(fn, b, 0o644))
}

// TestTakeout tests comparing a Google Takeout export with the photos
// here, and importing those not here, with the metadata of the export.
func TestTakeout(t *testing.T) {
	lib := smallLibrary(t, 0)
	src := t.TempDir()
	zone := time.FixedZone("CEST", 2*3600) // where they were taken
	at := func(d int) time.Time { return time.Date(2024, 5, d, 12, 0, 0, 0, zone) }

	// here: IMG_1001, taken at the local time of 2024-05-01 12:00 there,
	// and one renamed here, taken on 2024-05-07
	have := func(name string, c uint8, local time.Time) *Photo {
		fn := filepath.Join(src, name)
		writeJPEG(t, fn, c, 64, 48, local)
		ph, err := lib.importFile(fn, false)
		require.NoError(t, err)
		return ph
	}
	wall := func(tm time.Time) time.Time { // its local time, in the zone of this computer
		return time.Date(tm.Year(), tm.Month(), tm.Day(), tm.Hour(), tm.Minute(), tm.Second(), 0, time.Local)
	}
	h1 := have("IMG_1001.JPG", 10, wall(at(1)))
	renamed := have("renamed_here.JPG", 20, at(7).In(time.Local))

	root := t.TempDir()
	year := filepath.Join(root, "Takeout", "Google Photos", "Photos from 2024")
	require.NoError(t, os.MkdirAll(year, 0o755))
	photo := func(dir, name string, c uint8, w int, taken time.Time) string {
		fn := filepath.Join(dir, name)
		writeJPEG(t, fn, c, w, 48, taken.In(time.Local))
		return fn
	}
	// here: by its name, taken at the same time in another time zone
	photo(year, "IMG_1001.JPG", 11, 64, at(1))
	writeTakeoutJSON(t, filepath.Join(year, "IMG_1001.JPG.supplemental-metadata.json"), "IMG_1001.JPG", at(1), "", 0, 0)
	// not here: with a place and description, in the older form of JSON
	photo(year, "IMG_2002.JPG", 30, 64, at(2))
	writeTakeoutJSON(t, filepath.Join(year, "IMG_2002.JPG.json"), "IMG_2002.JPG", at(2), "the Colosseum", 41.89, 12.49)
	// not here: edited in Google Photos
	photo(year, "IMG_3003.JPG", 40, 64, at(3))
	photo(year, "IMG_3003-edited.JPG", 50, 64, at(3))
	writeTakeoutJSON(t, filepath.Join(year, "IMG_3003.JPG.supplemental-metadata.json"), "IMG_3003.JPG", at(3), "", 0, 0)
	// not here: a Live Photo
	photo(year, "IMG_4004.JPG", 60, 64, at(4))
	require.NoError(t, os.WriteFile(filepath.Join(year, "IMG_4004.MP4"), []byte("motion"), 0o644))
	writeTakeoutJSON(t, filepath.Join(year, "IMG_4004.JPG.supplemental-metadata.json"), "IMG_4004.JPG", at(4), "", 0, 0)
	// not here: another with the name of one in the folder
	photo(year, "IMG_5005(1).JPG", 70, 64, at(5))
	writeTakeoutJSON(t, filepath.Join(year, "IMG_5005.JPG.supplemental-metadata(1).json"), "IMG_5005.JPG", at(5), "", 0, 0)
	// not here: a long name, whose JSON name is cut to 51 characters
	long := "PXL_20240506_120000123.MP.PORTRAIT.ORIGINAL.jpg"
	photo(year, long, 80, 64, at(6))
	cut := (long + ".supplemental-metadata")[:51-len(".json")] + ".json"
	writeTakeoutJSON(t, filepath.Join(year, cut), long, at(6), "", 0, 0)
	// here, named otherwise: by the date in its metadata
	photo(year, "DSC_0007.JPG", 21, 64, at(7))
	writeTakeoutJSON(t, filepath.Join(year, "DSC_0007.JPG.supplemental-metadata.json"), "DSC_0007.JPG", at(7), "", 0, 0)

	// an album, in a zip file, with one of the photos of the year
	zfn := filepath.Join(root, "takeout-002.zip")
	require.NoError(t, os.WriteFile(filepath.Join(root, "other.zip"), []byte("not a takeout"), 0o644))
	writeJPEG(t, filepath.Join(root, "unrelated.jpg"), 1, 8, 8, at(1)) // not in Takeout
	zf, err := os.Create(zfn)
	require.NoError(t, err)
	zw := zip.NewWriter(zf)
	addZip := func(name string, data []byte) {
		w, err := zw.Create("Takeout/Google Photos/Rome Trip/" + name)
		require.NoError(t, err)
		w.Write(data)
	}
	b, _ := os.ReadFile(filepath.Join(year, "IMG_2002.JPG"))
	addZip("IMG_2002.JPG", b)
	b, _ = os.ReadFile(filepath.Join(year, "IMG_2002.JPG.json"))
	addZip("IMG_2002.JPG.supplemental-metadata.json", b)
	addZip("metadata.json", []byte(`{"title": "Rome Trip"}`))
	require.NoError(t, zw.Close())
	require.NoError(t, zf.Close())

	to, err := readTakeout(root)
	require.NoError(t, err)
	defer to.close()
	assert.Len(t, to.items, 7, "each once, without the edit and the Live Photo video")
	assert.Equal(t, []string{"Rome Trip"}, to.albums)
	byTitle := map[string]*takeoutItem{}
	for _, it := range to.items {
		byTitle[it.title()] = it
		assert.NotNil(t, it.meta, it.file.name)
	}
	assert.Equal(t, []string{"Rome Trip"}, byTitle["IMG_2002.JPG"].albums)
	assert.NotNil(t, byTitle["IMG_3003.JPG"].edited)
	assert.NotNil(t, byTitle["IMG_4004.JPG"].live)

	tmp := t.TempDir()
	res := lib.matchTakeout(to, tmp, nil)
	t.Log(res)
	assert.Equal(t, 7, res.Items)
	assert.Equal(t, 2, res.Here)
	assert.Equal(t, h1, byTitle["IMG_1001.JPG"].ph)
	assert.Equal(t, renamed, byTitle["DSC_0007.JPG"].ph)
	require.Len(t, res.Missing, 5)
	assert.Contains(t, res.String(), "2024: 5")
	assert.Contains(t, res.missingList(), "IMG_5005.JPG (IMG_5005(1).JPG)")

	n := lib.Len()
	require.NoError(t, lib.importTakeout(context.Background(), res, tmp, true, nil))
	assert.Equal(t, 5, res.Imported)
	assert.Equal(t, n+5+1, lib.Len(), "with the original of the edit")
	rome := byTitle["IMG_2002.JPG"].ph
	assert.Equal(t, "the Colosseum", rome.Desc)
	assert.InDelta(t, 41.89, rome.GPS.Lat, 1e-6)
	assert.True(t, rome.HasTag("Rome Trip"))
	// with no date in its file, it is dated by the time of the export, in
	// the time zone here, since the zone where it was taken is not known
	assert.Equal(t, at(2).In(time.Local).Format(time.DateTime), rome.DateTaken.Format(time.DateTime), "the time of the export, here")
	edited := byTitle["IMG_3003.JPG"].ph
	assert.True(t, strings.HasSuffix(edited.OrigName, "-edited"))
	require.NotEmpty(t, edited.Original)
	assert.True(t, lib.Photo(edited.Original).IsOriginal)
	live := byTitle["IMG_4004.JPG"].ph
	assert.Equal(t, ".mp4", live.LiveExt)
	assert.FileExists(t, lib.LiveFile(live))

	// again: all here
	res = lib.matchTakeout(to, tmp, nil)
	assert.Equal(t, 7, res.Here)
	assert.Empty(t, res.Missing)
}

// TestSameTime tests that the date of a photo here, its local time, is
// the same as a time in a time zone.
func TestSameTime(t *testing.T) {
	utc := time.Date(2024, 5, 1, 10, 0, 0, 0, time.UTC)
	local := func(h, m, s int) time.Time { return time.Date(2024, 5, 1, h, m, s, 0, time.UTC) }
	assert.True(t, sameTime(local(12, 0, 0), utc), "UTC+2")
	assert.True(t, sameTime(local(15, 30, 0), utc), "India")
	assert.True(t, sameTime(local(2, 0, 0), utc), "California")
	assert.False(t, sameTime(local(12, 0, 7), utc), "other seconds")
	assert.False(t, sameTime(local(12, 7, 0), utc), "not a time zone")
	assert.False(t, sameTime(local(10, 0, 0).AddDate(0, 0, 1), utc), "another day")
}
