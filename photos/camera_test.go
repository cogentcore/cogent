// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package photos

import (
	"context"
	"fmt"
	"image"
	"image/jpeg"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cogentcore.org/cogent/photos/imagecapture"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeDevice is a device whose files are the given files, by their names.
type fakeDevice struct {
	files map[string]string
}

func (fd *fakeDevice) Download(f *imagecapture.File, dir, name string) (string, error) {
	to := filepath.Join(dir, name)
	return to, copyFile(to, fd.files[f.Name])
}

func (fd *fakeDevice) Close() {}

// TestImportDevice tests importing from a device: new photos and videos
// are imported, those of Live Photos are not, those here already are
// not, and those imported are not imported again.
func TestImportDevice(t *testing.T) {
	lib := smallLibrary(t, 2)
	home, _ := os.UserHomeDir()
	src := filepath.Join(home, "Pictures", "CogentPhotos", "All")
	heic := filepath.Join(src, "img_2023_05_08_00_21_26_n0.heic")
	mov := filepath.Join(src, "vid_2015_08_10_18_55_34_n0.mov")
	for _, f := range []string{heic, mov} {
		if _, err := os.Stat(f); err != nil {
			t.Skip("no real photos")
		}
	}
	existing := lib.Photos(nil)[0]
	est, err := os.Stat(lib.PhotoFile(existing))
	require.NoError(t, err)
	fd := &fakeDevice{files: map[string]string{"IMG_0001.HEIC": heic, "IMG_0002.MOV": mov,
		"IMG_0001.MOV": mov, "IMG_0003.JPG": lib.PhotoFile(existing)}}
	files := []*imagecapture.File{
		{Name: "IMG_0001.HEIC", Size: 1, Date: time.Date(2023, 5, 8, 0, 21, 26, 0, time.Local), Width: 4032, Height: 3024},
		{Name: "IMG_0001.MOV", Size: 2, Movie: true, Date: time.Date(2023, 5, 8, 0, 21, 25, 0, time.Local), Duration: 2 * time.Second}, // its Live Photo
		{Name: "IMG_0002.MOV", Size: 3, Movie: true, Date: time.Date(2015, 8, 10, 18, 55, 34, 0, time.Local)},
		{Name: "IMG_0003.JPG", Size: est.Size(), Date: existing.DateTaken, Width: existing.Size.X, Height: existing.Size.Y}, // here already
		{Name: "IMG_0003.AAE", Size: 5}, // not a photo
	}
	di := lib.newOnDevice(fd, "Test iPhone", files)
	assert.Equal(t, 1, di.photos)
	assert.Equal(t, 1, di.videos)
	assert.Equal(t, 1, di.lives, "the video of the Live Photo")
	assert.Equal(t, 1, di.already, "the photo here already")
	// canceled after the first file
	ctx, cancel := context.WithCancel(context.Background())
	first, err := lib.importDevice(ctx, di, []string{"2026_Phone"}, func(i, n int) {
		if i == 1 {
			cancel()
		}
	})
	require.NoError(t, err)
	require.Len(t, first, 1, "imported before it was canceled")
	di = lib.newOnDevice(fd, "Test iPhone", files)
	require.Len(t, di.files, 2, "the rest, with the video of the Live Photo")
	phs, err := lib.importDevice(context.Background(), di, []string{"2026_Phone"}, nil)
	require.NoError(t, err)
	require.Len(t, phs, 1)
	phs = append(first, phs...)
	assert.Equal(t, 4, lib.Len())
	assert.Equal(t, 2, lib.Tags()["2026/Phone"])
	live := phs[0]
	require.Equal(t, ".mov", live.LiveExt)
	assert.Equal(t, filepath.Join(lib.Dir, liveDir, "liv_"+strings.TrimPrefix(live.Name, "img_")+".mov"), lib.LiveFile(live))
	assert.FileExists(t, lib.LiveFile(live))
	// trashed and restored with its photo
	require.NoError(t, lib.Trash(live))
	assert.Equal(t, filepath.Join(lib.Dir, trashDir), filepath.Dir(lib.LiveFile(live)))
	assert.FileExists(t, lib.LiveFile(live))
	assert.NoFileExists(t, filepath.Join(lib.Dir, liveDir, filepath.Base(lib.LiveFile(live))))
	require.NoError(t, lib.Restore(live))
	assert.FileExists(t, lib.LiveFile(live))
	// and renamed with it
	require.NoError(t, lib.SetDate(live, live.DateTaken.Add(time.Hour)))
	assert.FileExists(t, lib.LiveFile(live))
	assert.Contains(t, lib.LiveFile(live), strings.TrimPrefix(live.Name, "img_"))
	for _, ph := range phs {
		assert.FileExists(t, lib.PhotoFile(ph))
		assert.NotEqual(t, image.Point{}, ph.Size)
		t.Log(ph.Name, ph.OrigName, ph.GPS)
	}

	// again: nothing new, as they were imported
	di = lib.newOnDevice(fd, "Test iPhone", files)
	assert.Empty(t, di.files)
	assert.Equal(t, 3, di.already)
	// even when they are deleted here
	require.NoError(t, lib.Delete(phs...))
	di = lib.newOnDevice(fd, "Test iPhone", files)
	assert.Empty(t, di.files, "imported before")
}

// writeJPEG writes a small JPEG image of the given color, with noise, and
// size, taken
// (by its modification time, without metadata) at the given date.
func writeJPEG(t *testing.T, fn string, c uint8, w, h int, date time.Time) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	rnd := rand.New(rand.NewPCG(uint64(c), uint64(w))) // noise, for files of different sizes
	for i := range img.Pix {
		img.Pix[i] = c + uint8(rnd.IntN(int(c)/4+8))
	}
	f, err := os.Create(fn)
	require.NoError(t, err)
	require.NoError(t, jpeg.Encode(f, img, nil))
	require.NoError(t, f.Close())
	require.NoError(t, os.Chtimes(fn, date, date))
}

// TestImportEdits tests importing photos edited in an iPhone, with their
// edits as IMG_E files: the edits are imported, with their originals put
// in Originals, and newer edits replace them, as do edits of photos
// imported before as their originals.
func TestImportEdits(t *testing.T) {
	lib := smallLibrary(t, 2)
	n := lib.Len()
	src := t.TempDir()
	d1 := time.Date(2026, 11, 21, 19, 46, 22, 0, time.Local)
	d3 := d1.Add(time.Hour)
	d4 := d1.Add(2 * time.Hour)
	fd := &fakeDevice{files: map[string]string{}}
	file := func(name string, c uint8, w int, date time.Time) *imagecapture.File {
		fn := filepath.Join(src, fmt.Sprintf("%s-%d-%d.jpg", name, c, w))
		writeJPEG(t, fn, c, w, 48, date)
		fd.files[name] = fn
		return &imagecapture.File{Name: name, Size: int64(c)*1000 + int64(w), Date: date, Width: w, Height: 48}
	}
	content := func(ph *Photo) []byte {
		b, err := os.ReadFile(lib.PhotoFile(ph))
		require.NoError(t, err)
		return b
	}
	imp := func(files ...*imagecapture.File) (*deviceImport, []*Photo) {
		t.Helper()
		di := lib.newOnDevice(fd, "Test iPhone", files)
		phs, err := lib.importDevice(context.Background(), di, []string{"Phone"}, nil)
		require.NoError(t, err)
		return di, phs
	}
	byOrig := func(name string) *Photo {
		phs := lib.Photos(func(ph *Photo) bool { return ph.OrigName == name })
		require.Len(t, phs, 1, name)
		return phs[0]
	}

	// a photo with its edit, and one without
	o1, e1, p2 := file("IMG_0001.JPG", 10, 64, d1), file("IMG_E0001.JPG", 20, 64, d1), file("IMG_0002.JPG", 30, 64, d1.Add(time.Minute))
	di, phs := imp(o1, e1, p2)
	assert.Equal(t, 2, di.photos)
	assert.Equal(t, 1, di.originals)
	assert.Len(t, phs, 2)
	assert.Equal(t, 1, di.newOriginals)
	edited := byOrig("IMG_E0001")
	orig := byOrig("IMG_0001")
	assert.True(t, orig.IsOriginal)
	assert.False(t, orig.inAll())
	assert.Equal(t, orig.Name, edited.Original)
	assert.Equal(t, filepath.Join(lib.Dir, originalsDir, orig.Filename()), lib.PhotoFile(orig))
	assert.FileExists(t, lib.PhotoFile(orig))
	assert.Equal(t, n+3, lib.Len())
	assert.Equal(t, 2, lib.Tags()["Phone"], "not the original")
	assert.Len(t, lib.Photos(func(ph *Photo) bool { return ph.inAll() }), n+2)

	// again: nothing new
	di, _ = imp(o1, e1, p2)
	assert.Empty(t, di.files)

	// a newer edit replaces the older one, keeping its tags and original
	e1b := file("IMG_E0001.JPG", 40, 60, d1) // cropped
	before := content(edited)
	di, _ = imp(o1, e1b, p2)
	assert.Equal(t, 1, di.edits)
	assert.Equal(t, 0, di.originals)
	assert.Equal(t, 1, di.newEdits)
	assert.NotEqual(t, before, content(edited))
	assert.Equal(t, 60, edited.Size.X)
	assert.True(t, edited.HasTag("Phone"))
	assert.Equal(t, orig.Name, edited.Original)
	assert.Equal(t, n+3, lib.Len())

	// a photo imported before as its original, then edited: the edit
	// replaces it, and its file is kept in Originals
	o3 := file("IMG_0003.JPG", 50, 64, d3)
	imp(o3)
	ph3 := byOrig("IMG_0003")
	first := content(ph3)
	e3 := file("IMG_E0003.JPG", 60, 64, d3)
	di, _ = imp(o3, e3)
	assert.Equal(t, 1, di.edits)
	assert.Equal(t, 1, di.originals)
	assert.Equal(t, "IMG_E0003", ph3.OrigName)
	require.NotEmpty(t, ph3.Original)
	orig3 := lib.Photo(ph3.Original)
	require.NotNil(t, orig3)
	got, err := os.ReadFile(lib.PhotoFile(orig3))
	require.NoError(t, err)
	assert.Equal(t, first, got, "the original kept")
	assert.True(t, orig3.IsOriginal)

	// an edit imported before without its original (as the originals were
	// dropped as the same photo): the original is added
	e4 := file("IMG_E0004.JPG", 70, 64, d4)
	imp(e4)
	ph4 := byOrig("IMG_E0004")
	assert.Empty(t, ph4.Original)
	o4 := file("IMG_0004.JPG", 80, 64, d4)
	di, _ = imp(o4, e4)
	assert.Equal(t, 0, di.photos)
	assert.Equal(t, 1, di.originals)
	assert.Equal(t, 1, di.newOriginals)
	assert.NotEmpty(t, ph4.Original)

	// another photo with the number of an edit, at another time, is not
	// its original
	other := file("IMG_0005.JPG", 90, 64, d4.Add(time.Hour))
	e5 := file("IMG_E0005.JPG", 100, 64, d4.Add(2*time.Hour))
	di = lib.newOnDevice(fd, "Test iPhone", []*imagecapture.File{other, e5})
	assert.Equal(t, 2, di.photos)
	assert.Equal(t, 0, di.originals)
}

// TestImportBursts tests importing photos taken in the same second with
// the same size, as those of bursts, which are all imported, except for
// those of bursts that were not picked, when some were, and that those
// dropped before are imported again, once.
func TestImportBursts(t *testing.T) {
	lib := smallLibrary(t, 1)
	n := lib.Len()
	src := t.TempDir()
	date := time.Date(2025, 12, 6, 20, 20, 49, 0, time.Local)
	fd := &fakeDevice{files: map[string]string{}}
	file := func(name string, c uint8, burst string, picked bool) *imagecapture.File {
		fn := filepath.Join(src, name)
		writeJPEG(t, fn, c, 64, 48, date)
		fd.files[name] = fn
		st, err := os.Stat(fn)
		require.NoError(t, err)
		return &imagecapture.File{Name: name, Size: st.Size(), Date: date, Width: 64, Height: 48, Burst: burst, BurstPicked: picked}
	}
	imp := func(files ...*imagecapture.File) *deviceImport {
		t.Helper()
		di := lib.newOnDevice(fd, "Test iPhone", files)
		_, err := lib.importDevice(context.Background(), di, nil, nil)
		require.NoError(t, err)
		return di
	}
	// two taken in the same second, not a burst: both
	a, b := file("IMG_2397.JPG", 10, "", false), file("IMG_2398.JPG", 20, "", false)
	di := imp(a, b)
	assert.Equal(t, 2, di.photos)
	assert.Equal(t, n+2, lib.Len())

	// a burst with one picked: only it; one with none: all
	b1, b2, b3 := file("IMG_2400.JPG", 30, "B1", false), file("IMG_2401.JPG", 40, "B1", true), file("IMG_2402.JPG", 50, "B1", false)
	c1, c2 := file("IMG_2410.JPG", 60, "B2", false), file("IMG_2411.JPG", 70, "B2", false)
	di = imp(a, b, b1, b2, b3, c1, c2)
	assert.Equal(t, 3, di.photos)
	assert.Equal(t, 2, di.bursts)
	assert.Equal(t, 2, di.already)
	assert.Len(t, lib.Photos(func(ph *Photo) bool { return ph.OrigName == "IMG_2401" }), 1)
	assert.Empty(t, lib.Photos(func(ph *Photo) bool { return ph.OrigName == "IMG_2400" }))
	assert.Equal(t, n+5, lib.Len())

	// one dropped before as the same as another: forgotten, once
	lib2 := smallLibrary(t, 0)
	lib = lib2
	d := file("IMG_3000.JPG", 80, "", false)
	e := file("IMG_3001.JPG", 90, "", false)
	imp(d)
	require.NoError(t, lib.store.setImported(deviceKey("Test iPhone", e))) // dropped
	lib.store.setMeta(importedDropped, "")
	di = imp(d, e)
	assert.Equal(t, 1, di.photos, "the one dropped")
	assert.Len(t, lib.Photos(func(ph *Photo) bool { return ph.OrigName == "IMG_3001" }), 1)
	assert.True(t, lib.store.imported()[deviceKey("Test iPhone", e)])
	assert.NotEmpty(t, lib.store.meta(importedDropped))
}

// TestImportSameNumbers tests importing from a phone that used the same
// numbers again, after 9999: a video with the name of a photo, taken at
// another time, is a video, not that of a Live Photo, and the original of
// an edit is that taken with it, not another with its number.
func TestImportSameNumbers(t *testing.T) {
	home, _ := os.UserHomeDir()
	mov := filepath.Join(home, "Pictures", "CogentPhotos", "All", "vid_2015_08_10_18_55_34_n0.mov")
	if _, err := os.Stat(mov); err != nil {
		t.Skip("no real videos")
	}
	lib := smallLibrary(t, 0)
	src := t.TempDir()
	d1 := time.Date(2022, 9, 17, 12, 33, 38, 0, time.Local)
	d2 := time.Date(2024, 12, 24, 12, 11, 5, 0, time.Local)
	fd := &fakeDevice{files: map[string]string{}}
	var files []*imagecapture.File
	file := func(name string, c uint8, date time.Time) *imagecapture.File {
		fn := filepath.Join(src, fmt.Sprintf("%s-%d.jpg", name, c))
		writeJPEG(t, fn, c, 64, 48, date)
		fd.files[name+date.String()] = fn
		st, _ := os.Stat(fn)
		f := &imagecapture.File{Name: name, Size: st.Size(), Date: date, Width: 64, Height: 48}
		files = append(files, f)
		return f
	}
	file("IMG_0129.JPG", 10, d1)
	file("IMG_0129.JPG", 20, d2) // the same number again, later
	file("IMG_E0129.JPG", 30, d1)
	video := &imagecapture.File{Name: "IMG_0129.MOV", Size: 5, Movie: true, Date: d2.AddDate(0, 3, 0), Duration: 142 * time.Second}
	files = append(files, video)
	fd.files["IMG_0129.MOV"] = mov
	dev := &namedDevice{fd}
	di := lib.newOnDevice(dev, "Test iPhone", files)
	assert.Equal(t, 0, di.lives, "not a Live Photo")
	assert.Equal(t, 1, di.videos)
	assert.Equal(t, 2, di.photos, "the edit, and the other photo")
	assert.Equal(t, 1, di.originals)
	_, err := lib.importDevice(context.Background(), di, nil, nil)
	require.NoError(t, err)
	edit := lib.Photos(func(ph *Photo) bool { return ph.OrigName == "IMG_E0129" })
	require.Len(t, edit, 1)
	orig := lib.Photo(edit[0].Original)
	require.NotNil(t, orig)
	assert.True(t, sameSecond(orig.DateTaken, noZone(d1)), "the original taken with it")
	assert.Len(t, lib.Photos(func(ph *Photo) bool { return ph.IsVideo() }), 1)
}

// namedDevice is a [fakeDevice] whose files are by their names and dates,
// for those with the same names, or else by their names.
type namedDevice struct {
	*fakeDevice
}

func (nd *namedDevice) Download(f *imagecapture.File, dir, name string) (string, error) {
	from, ok := nd.files[f.Name+f.Date.String()]
	if !ok {
		from = nd.files[f.Name]
	}
	to := filepath.Join(dir, name)
	return to, copyFile(to, from)
}

// TestFixWrongLives tests that videos taken before as those of Live
// Photos that are not, by their dates and lengths, are moved into All as
// videos, once.
func TestFixWrongLives(t *testing.T) {
	home, _ := os.UserHomeDir()
	mov := filepath.Join(home, "Pictures", "CogentPhotos", "All", "vid_2015_08_10_18_55_34_n0.mov")
	if _, err := os.Stat(mov); err != nil {
		t.Skip("no real videos")
	}
	lib := smallLibrary(t, 1)
	ph := lib.Photos(nil)[0]
	tmp := filepath.Join(t.TempDir(), "IMG_0129.MOV")
	require.NoError(t, copyFile(tmp, mov))
	require.NoError(t, lib.addLive(ph, tmp))
	live := lib.LiveFile(ph)
	require.NoError(t, lib.store.setMeta(livesCheckedKey, ""))
	dir, thumbs := lib.Dir, lib.ThumbDir
	lib.Close()
	lib, err := OpenLibrary(dir)
	require.NoError(t, err)
	lib.ThumbDir = thumbs
	defer lib.Close()
	ph = lib.Photo(ph.Name)
	assert.Empty(t, ph.LiveExt)
	assert.NoFileExists(t, live)
	videos := lib.Photos(func(ph *Photo) bool { return ph.IsVideo() })
	require.Len(t, videos, 1)
	assert.FileExists(t, lib.PhotoFile(videos[0]))
	assert.NotEmpty(t, lib.store.meta(livesCheckedKey))
}
