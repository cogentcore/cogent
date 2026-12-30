// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package photos

import (
	"archive/zip"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"io"
	"io/fs"
	"math"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"cogentcore.org/core/base/translate"
	"cogentcore.org/core/core"
	"cogentcore.org/core/events"
	"cogentcore.org/core/icons"
	"cogentcore.org/core/text/textcore"
)

// The photos of Google Photos are compared with those here with an export
// of them from Google Takeout (takeout.google.com), as the apps of Google
// Photos can no longer list them, and those that are not here are
// imported (see [Library.ImportTakeout]). An export is in zip files, or in
// folders where they were unzipped, which are all read, as the files of a
// folder can be in more than one zip file. Each folder has photos and
// videos, each with a JSON file of its information (see [takeoutMeta]),
// named as it with .supplemental-metadata.json or .json (cut to 51
// characters), and the edited versions of photos, named with -edited. The
// folders of albums have a metadata.json with their titles; the others are
// those of years, as Photos from 2017, with all of the photos.

// takeoutFile is a file in a Google Takeout export, in a folder or in a
// zip file.
type takeoutFile struct {
	// dir is the name of its folder (without the folders it is in, as
	// they differ between zip files and folders), and name its name.
	dir, name string

	// file is its file, if it is in a folder, and zf its file in a zip
	// file, if it is in one.
	file string
	zf   *zip.File
}

// open opens the file.
func (tf *takeoutFile) open() (io.ReadCloser, error) {
	if tf.zf != nil {
		return tf.zf.Open()
	}
	return os.Open(tf.file)
}

// size returns the size of the file in bytes, or -1 if not known.
func (tf *takeoutFile) size() int64 {
	if tf.zf != nil {
		return int64(tf.zf.UncompressedSize64)
	}
	st, err := os.Stat(tf.file)
	if err != nil {
		return -1
	}
	return st.Size()
}

// copyTo copies the file to the given file.
func (tf *takeoutFile) copyTo(to string) error {
	r, err := tf.open()
	if err != nil {
		return err
	}
	defer r.Close()
	f, err := os.Create(to)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, r); err != nil {
		f.Close()
		os.Remove(to)
		return err
	}
	return f.Close()
}

// takeoutMeta is the information about a photo or video in its JSON file
// in a Google Takeout export.
type takeoutMeta struct {
	// Title is its name, as the file it was, as IMG_1234.HEIC.
	Title string `json:"title"`

	Description string `json:"description"`

	// PhotoTakenTime is when it was taken, as seconds since 1970 (UTC).
	PhotoTakenTime struct {
		Timestamp string `json:"timestamp"`
	} `json:"photoTakenTime"`

	// GeoData is where it was taken, if known, or zero.
	GeoData struct {
		Latitude  float64 `json:"latitude"`
		Longitude float64 `json:"longitude"`
		Altitude  float64 `json:"altitude"`
	} `json:"geoData"`
}

// taken returns when it was taken, or zero if not known.
func (tm *takeoutMeta) taken() time.Time {
	if tm == nil {
		return time.Time{}
	}
	s, err := strconv.ParseInt(tm.PhotoTakenTime.Timestamp, 10, 64)
	if err != nil || s <= 0 {
		return time.Time{}
	}
	return time.Unix(s, 0).UTC()
}

// gps returns where it was taken, or zero.
func (tm *takeoutMeta) gps() GPSCoord {
	if tm == nil {
		return GPSCoord{}
	}
	return GPSCoord{Lat: tm.GeoData.Latitude, Long: tm.GeoData.Longitude, Alt: tm.GeoData.Altitude}
}

// takeoutItem is a photo or video of a Google Takeout export.
type takeoutItem struct {
	// file is its file, of the first folder it is in.
	file *takeoutFile

	// meta is its information, if it has a JSON file.
	meta *takeoutMeta

	// edited is its edited version, if any, and live the video of its
	// Live Photo, if it is one.
	edited, live *takeoutFile

	// albums are the titles of the albums it is in.
	albums []string

	// ph is the photo here that it is, if any.
	ph *Photo
}

// title returns its name, as the file it was, as IMG_1234.HEIC.
func (ti *takeoutItem) title() string {
	if ti.meta != nil && ti.meta.Title != "" {
		return ti.meta.Title
	}
	return ti.file.name
}

// isVideo returns whether it is a video.
func (ti *takeoutItem) isVideo() bool {
	return isVideoFile(ti.file.name)
}

// takeout is a Google Takeout export of Google Photos, read.
type takeout struct {
	// items are its photos and videos, each once, sorted by when they
	// were taken.
	items []*takeoutItem

	// albums are the titles of its albums.
	albums []string

	// zips are the zip files open, which are closed by close.
	zips []*zip.ReadCloser
}

// close closes the zip files of the export.
func (to *takeout) close() {
	for _, z := range to.zips {
		z.Close()
	}
	to.zips = nil
}

// editedSuffixes are the endings of the names of the edited versions of
// photos in Takeout exports, in the languages of Google Photos.
var editedSuffixes = []string{"-edited", "-bearbeitet", "-modifié", "-editado", "-modificato", "-bewerkt", "-redigeret", "-redigert", "-muokattu", "-redigerad"}

// editedOf returns the name of the photo of which the given file name,
// without extension, is an edited version, if it is one.
func editedOf(stem string) (string, bool) {
	for _, s := range editedSuffixes {
		if base, ok := strings.CutSuffix(stem, s); ok && base != "" {
			return base, true
		}
	}
	return "", false
}

// takeoutDupRegexp matches the names of the files of photos with the same
// names in a folder of a Takeout export, as IMG_1234(1).HEIC.
var takeoutDupRegexp = regexp.MustCompile(`^(.*)\((\d+)\)(\.[^.]*)$`)

// inTakeout returns whether the given path of a file is in a Google
// Takeout export: in a folder named Takeout, as in its zip files, and
// where they were unzipped, so that other files in the folder chosen, as
// Downloads, are not read.
func inTakeout(p string) bool {
	return slices.ContainsFunc(strings.Split(filepath.ToSlash(p), "/"), func(s string) bool {
		return strings.EqualFold(s, "Takeout")
	})
}

// metaFor returns the JSON file of the given file of a photo or video
// among the given JSON files of its folder, by their names: the name of
// the file, with .supplemental-metadata.json or .json, cut to fit the
// length of file names of Takeout, and (n) moved before the .json for a
// file named with (n).
func metaFor(name string, jsons map[string]*takeoutMeta) *takeoutMeta {
	base, dup := name, ""
	if m := takeoutDupRegexp.FindStringSubmatch(name); m != nil {
		base, dup = m[1]+m[3], "("+m[2]+")"
	}
	for _, c := range []string{base + ".supplemental-metadata" + dup, base + dup, base + ".supplemental-metadata", base} {
		if m, ok := jsons[c+".json"]; ok {
			return m
		}
	}
	// a name cut to fit: the longest that the full name starts with
	full := base + ".supplemental-metadata"
	var best string
	for jn := range jsons {
		stem := strings.TrimSuffix(jn, ".json")
		stem = strings.TrimSuffix(stem, dup)
		if len(stem) >= min(len(base), 30) && len(stem) > len(best) && strings.HasPrefix(full, stem) {
			best = jn
		}
	}
	if best != "" {
		return jsons[best]
	}
	return nil
}

// readTakeout reads the Google Takeout export of Google Photos in the
// given folder: its zip files (named takeout-…), and the files in its
// folders named Takeout, where they were unzipped, but no others.
func readTakeout(root string) (*takeout, error) {
	to := &takeout{}
	var files []*takeoutFile
	add := func(p string, tf *takeoutFile) {
		p = filepath.ToSlash(p)
		tf.dir, tf.name = path.Base(path.Dir(p)), path.Base(p)
		files = append(files, tf)
	}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || strings.HasPrefix(d.Name(), ".") {
			return nil
		}
		if strings.EqualFold(filepath.Ext(p), ".zip") {
			if !strings.HasPrefix(strings.ToLower(d.Name()), "takeout") {
				return nil // another zip file
			}
			z, err := zip.OpenReader(p)
			if err != nil {
				return fmt.Errorf("%s: %w", p, err)
			}
			to.zips = append(to.zips, z)
			for _, zf := range z.File {
				if !zf.FileInfo().IsDir() && inTakeout(zf.Name) {
					add(zf.Name, &takeoutFile{zf: zf})
				}
			}
			return nil
		}
		if inTakeout(p) {
			add(p, &takeoutFile{file: p})
		}
		return nil
	})
	if err != nil {
		to.close()
		return nil, err
	}

	// by folder
	type folder struct {
		media []*takeoutFile
		jsons map[string]*takeoutMeta
		album string
	}
	folders := map[string]*folder{}
	readJSON := func(tf *takeoutFile, v any) error {
		r, err := tf.open()
		if err != nil {
			return err
		}
		defer r.Close()
		return json.NewDecoder(io.LimitReader(r, 1<<20)).Decode(v)
	}
	var errs []error
	for _, tf := range files {
		fo := folders[tf.dir]
		if fo == nil {
			fo = &folder{jsons: map[string]*takeoutMeta{}}
			folders[tf.dir] = fo
		}
		switch {
		case tf.name == "metadata.json": // of an album
			var am struct {
				Title string `json:"title"`
			}
			if err := readJSON(tf, &am); err == nil {
				fo.album = cmp.Or(am.Title, tf.dir)
			}
		case strings.EqualFold(path.Ext(tf.name), ".json"):
			m := &takeoutMeta{}
			if err := readJSON(tf, m); err != nil {
				errs = append(errs, fmt.Errorf("%s/%s: %w", tf.dir, tf.name, err))
				continue
			}
			fo.jsons[tf.name] = m
		case isMediaFile(tf.name):
			fo.media = append(fo.media, tf)
		}
	}

	// the items of each folder, each once among them all, by their names
	// and dates, or else their folders and names
	byKey := map[string]*takeoutItem{}
	albums := map[string]bool{}
	dirs := make([]string, 0, len(folders))
	for d := range folders {
		dirs = append(dirs, d)
	}
	slices.Sort(dirs)
	for _, d := range dirs {
		fo := folders[d]
		if fo.album != "" {
			albums[fo.album] = true
		}
		stills := map[string]*takeoutItem{} // by the name without extension, lower case
		var edits, videos []*takeoutFile
		var items []*takeoutItem
		for _, tf := range fo.media {
			stem, _ := splitExt(tf.name)
			if _, ok := editedOf(stem); ok {
				edits = append(edits, tf)
				continue
			}
			it := &takeoutItem{file: tf, meta: metaFor(tf.name, fo.jsons)}
			if isVideoFile(tf.name) {
				videos = append(videos, tf)
				items = append(items, it) // unless it is that of a Live Photo, below
				continue
			}
			stills[strings.ToLower(stem)] = it
			items = append(items, it)
		}
		for _, tf := range edits {
			stem, _ := splitExt(tf.name)
			base, _ := editedOf(stem)
			if it := stills[strings.ToLower(base)]; it != nil {
				it.edited = tf
				continue
			}
			items = append(items, &takeoutItem{file: tf, meta: metaFor(tf.name, fo.jsons)})
		}
		// the videos of Live Photos: with the names of photos, taken with them
		lives := map[*takeoutFile]bool{}
		for _, tf := range videos {
			stem, _ := splitExt(tf.name)
			it := stills[strings.ToLower(stem)]
			if it == nil {
				continue
			}
			vm := metaFor(tf.name, fo.jsons)
			if vm != nil && vm != it.meta && !it.meta.taken().IsZero() && vm.taken().Sub(it.meta.taken()).Abs() > liveMaxOffset {
				continue // another video with the name
			}
			it.live = tf
			lives[tf] = true
		}
		for _, it := range items {
			if lives[it.file] {
				continue
			}
			key := d + "/" + it.file.name
			if t := it.meta.taken(); !t.IsZero() {
				key = strings.ToLower(it.title()) + "|" + strconv.FormatInt(t.Unix(), 10)
			}
			if have := byKey[key]; have != nil { // in another folder too
				have.edited = cmp.Or(have.edited, it.edited)
				have.live = cmp.Or(have.live, it.live)
				it = have
			} else {
				byKey[key] = it
				to.items = append(to.items, it)
			}
			if fo.album != "" && !slices.Contains(it.albums, fo.album) {
				it.albums = append(it.albums, fo.album)
			}
		}
	}
	for a := range albums {
		to.albums = append(to.albums, a)
	}
	slices.Sort(to.albums)
	sort.SliceStable(to.items, func(i, j int) bool {
		return to.items[i].meta.taken().Before(to.items[j].meta.taken())
	})
	if len(to.items) == 0 && len(errs) == 0 {
		to.close()
		return nil, errors.New("no photos of a Google Takeout export there: choose the folder of its zip files, or where they were unzipped")
	}
	return to, errors.Join(errs...)
}

// takeoutName returns the name of a photo, as compared between Google
// Photos and here: its name without extension, in upper case, without the
// E of the edits of iPhones (IMG_E1234 is IMG_1234), whose edited versions
// are in Google Photos with the names of their originals.
func takeoutName(name string) string {
	stem, _ := splitExt(name)
	stem = strings.ToUpper(stem)
	if num, ok := editedNumber(stem); ok {
		return "IMG_" + num
	}
	return stem
}

// sameTime returns whether the given date of a photo here, the local time
// where it was taken, with no time zone (as UTC), is the given time,
// in a time zone: the difference is a time zone, of whole quarters of an
// hour, of up to 14 hours.
func sameTime(local, t time.Time) bool {
	d := local.Sub(t.UTC())
	if d.Abs() > 14*time.Hour+time.Second {
		return false
	}
	r := (d % (15 * time.Minute)).Abs()
	return r <= time.Second || r >= 15*time.Minute-time.Second
}

// sameTakeoutTime returns whether the given photo here, of the same name
// or file as one of a Takeout export taken at the given time, was taken at
// that time (see [sameTime]), or, for a video, about then: the time of a
// video can be that of its start here and of its end there, or the other
// way around, so they can differ by its length, or by up to
// [takeoutVideoSlack] if it is not known.
func sameTakeoutTime(ph *Photo, t time.Time) bool {
	if !ph.IsVideo() {
		return sameTime(ph.DateTaken, t)
	}
	slack := max(ph.Duration+2*time.Second, takeoutVideoSlack)
	d := t.UTC().Sub(ph.DateTaken)
	if d.Abs() > 14*time.Hour+slack {
		return false
	}
	r := ((d % (15 * time.Minute)) + 15*time.Minute) % (15 * time.Minute) // after a whole time zone
	return r <= slack || r >= 15*time.Minute-slack
}

// takeoutVideoSlack is how much the times of a video here and in a Takeout
// export can differ, at least (see [sameTakeoutTime]).
const takeoutVideoSlack = 5 * time.Minute

// takeoutMaxCopy is the size of the largest video of a Takeout export
// copied to read its date in its metadata, when it is not found here by
// its name (see [Library.matchTakeoutFile]).
const takeoutMaxCopy = 200 << 20

// TakeoutResult is the result of comparing a Google Takeout export of
// Google Photos with the photos here, and of importing those not here.
type TakeoutResult struct {
	// Items is the number of photos and videos in the export.
	Items int

	// Here is the number of them here already.
	Here int

	// Missing are those not here.
	Missing []*takeoutItem

	// Albums are the titles of the albums of the export.
	Albums []string

	// Imported is the number imported, and Failed the number that could
	// not be.
	Imported, Failed int
}

// matchTakeout finds the photos here of the items of the given export,
// setting [takeoutItem.ph] of those found: those with the same name (as
// IMG_1234), taken at the same time, in any time zone (see [sameTime]),
// or else, for those with other names, those taken at the same time, by
// the metadata of the file of the item (read from a copy in the given
// directory), as a photo here, of the same kind (photo or video), and
// the same orientation.
func (lib *Library) matchTakeout(to *takeout, tmp string, progress ScanProgress) *TakeoutResult {
	res := &TakeoutResult{Items: len(to.items), Albums: to.albums}
	lib.mu.RLock()
	byName := map[string][]*Photo{}
	bySecond := map[int64][]*Photo{}
	files := map[*Photo]string{}
	for _, ph := range lib.photos {
		n := takeoutName(ph.OrigName)
		byName[n] = append(byName[n], ph)
		s := ph.DateTaken.Unix()
		bySecond[s] = append(bySecond[s], ph)
		files[ph] = lib.PhotoFile(ph)
	}
	lib.mu.RUnlock()
	// the photos here by the sizes of their files
	bySize := map[int64][]*Photo{}
	for ph, f := range files {
		if st, err := os.Stat(f); err == nil {
			bySize[st.Size()] = append(bySize[st.Size()], ph)
		}
	}
	for i, it := range to.items {
		if progress != nil && i%50 == 0 {
			progress(i, len(to.items))
		}
		t := it.meta.taken()
		names := []string{takeoutName(it.title())}
		if fn := takeoutName(it.file.name); fn != names[0] {
			names = append(names, fn)
		}
		for _, n := range names {
			for _, ph := range byName[n] {
				if ph.IsVideo() == it.isVideo() && (t.IsZero() || sameTakeoutTime(ph, t)) {
					if it.ph == nil || (it.ph.IsOriginal && !ph.IsOriginal) {
						it.ph = ph // the edited photo, in All, before its original
					}
				}
			}
			if it.ph != nil {
				break
			}
		}
		if it.ph == nil && !t.IsZero() { // the same file, named otherwise here
			for _, ph := range bySize[it.file.size()] {
				if ph.IsVideo() == it.isVideo() && sameTakeoutTime(ph, t) {
					it.ph = ph
					break
				}
			}
		}
		if it.ph == nil { // by its metadata, as named otherwise here
			it.ph = lib.matchTakeoutFile(it, tmp, bySecond)
		}
		if it.ph != nil {
			res.Here++
		} else {
			res.Missing = append(res.Missing, it)
		}
	}
	if progress != nil {
		progress(len(to.items), len(to.items))
	}
	return res
}

// matchTakeoutFile returns the photo here taken at the same time as the
// given item, by the metadata of its file, read from a copy of it in the
// given directory, of the same kind and orientation, if any.
func (lib *Library) matchTakeoutFile(it *takeoutItem, tmp string, bySecond map[int64][]*Photo) *Photo {
	if it.isVideo() && it.file.size() > takeoutMaxCopy && !it.meta.taken().IsZero() {
		return nil // not copied just to read its date
	}
	fn := filepath.Join(tmp, "match"+strings.ToLower(path.Ext(it.file.name)))
	defer os.Remove(fn)
	if err := it.file.copyTo(fn); err != nil {
		return nil
	}
	if t := it.meta.taken(); !t.IsZero() { // its date, if it has none in its metadata
		lt := t.In(time.Local)
		os.Chtimes(fn, lt, lt)
	}
	ph := &Photo{}
	if err := ph.readExif(fn); err != nil {
		return nil
	}
	portrait := ph.DisplaySize().Y > ph.DisplaySize().X
	var sig []float64 // of its image, when needed
	for _, s := range []int64{0, -1, 1} {
		for _, other := range bySecond[ph.DateTaken.Unix()+s] {
			if other.IsVideo() != ph.IsVideo() {
				continue
			}
			if !ph.IsVideo() && ph.Size != (image.Point{}) && other.Size != (image.Point{}) && (other.DisplaySize().Y > other.DisplaySize().X) != portrait {
				continue
			}
			if lib.sameTakeoutPhoto(it, fn, ph, other, s, &sig) {
				return other
			}
		}
	}
	return nil
}

// takeoutSameMax is the largest difference of the images of a photo of a
// Takeout export and a photo here taken at the same time (see
// [imageSignature]) for which they are the same photo: the same photo, as
// converted to JPEG here, differs by up to about 0.03, and photos taken a
// second apart, as in bursts, by 0.05 or more.
const takeoutSameMax = 0.04

// sameTakeoutPhoto returns whether the photo of the given item of a Takeout
// export, copied to the given file, with the given information from it, is
// the given photo here, which was taken at the same time, give or take the
// given number of seconds, with another name: their files have the same
// size, or their images look the same (see [takeoutSameMax]), as photos
// taken a second apart, as in bursts, or in the same second, are not the
// same. Videos must be taken in the same second, with the same length.
// Edited versions are of the photo here. sig is the signature of the image
// of the item, made when needed.
func (lib *Library) sameTakeoutPhoto(it *takeoutItem, file string, ph, other *Photo, offset int64, sig *[]float64) bool {
	if _, ok := editedOf(strings.TrimSuffix(it.file.name, path.Ext(it.file.name))); ok || strings.Contains(it.file.name, "-EDIT.") {
		return true
	}
	lib.mu.RLock()
	ofile, orient, rotation, dur := lib.PhotoFile(other), other.Orient, other.Rotation, other.Duration
	lib.mu.RUnlock()
	if a, err := os.Stat(file); err == nil {
		if b, err := os.Stat(ofile); err == nil && a.Size() == b.Size() {
			return true
		}
	}
	if ph.IsVideo() {
		return offset == 0 && (ph.Duration == 0 || dur == 0 || (ph.Duration-dur).Abs() <= time.Second)
	}
	if *sig == nil {
		img, err := openImageMax(file, 256)
		if err != nil {
			return false
		}
		*sig = imageSignature(orientImage(img, ph.Orient, ph.Rotation))
	}
	img, err := openImageMax(ofile, 256)
	if err != nil {
		return false
	}
	return signatureDifference(*sig, imageSignature(orientImage(img, orient, rotation))) <= takeoutSameMax
}

// imageSignature returns the given image as 64 by 48 gray values (48 by 64
// for a portrait one), from 0 to 1, for telling whether two images are of
// the same photo (see [signatureDifference]).
func imageSignature(img image.Image) []float64 {
	b := img.Bounds()
	w, h := 64, 48
	if b.Dy() > b.Dx() {
		w, h = 48, 64
	}
	res := make([]float64, w*h)
	for y := range h {
		y0, y1 := b.Min.Y+y*b.Dy()/h, b.Min.Y+(y+1)*b.Dy()/h
		for x := range w {
			x0, x1 := b.Min.X+x*b.Dx()/w, b.Min.X+(x+1)*b.Dx()/w
			var sum float64
			n := 0
			for yy := y0; yy < max(y1, y0+1); yy++ {
				for xx := x0; xx < max(x1, x0+1); xx++ {
					r, g, bb, _ := img.At(xx, yy).RGBA()
					sum += 0.3*float64(r) + 0.59*float64(g) + 0.11*float64(bb)
					n++
				}
			}
			res[y*w+x] = sum / float64(n) / 65535
		}
	}
	return res
}

// signatureDifference returns the mean difference of the given image
// signatures (see [imageSignature]), after removing their mean brightness,
// or 1 if they are of different shapes.
func signatureDifference(a, b []float64) float64 {
	if len(a) != len(b) || len(a) == 0 {
		return 1
	}
	var ma, mb float64
	for i := range a {
		ma += a[i]
		mb += b[i]
	}
	ma /= float64(len(a))
	mb /= float64(len(b))
	var d float64
	for i := range a {
		d += math.Abs((a[i] - ma) - (b[i] - mb))
	}
	return d / float64(len(a))
}

// importTakeout imports the photos and videos of the given export that are
// not here (see [Library.matchTakeout]), using the given directory for
// copies of their files, with the tags of the titles of their albums, if
// albumTags. Their dates and places are from their metadata, or else those
// of the export; their descriptions are those of the export. Of those
// edited, the edited version is imported, with the original in
// Originals, and the videos of Live Photos are put in Live. It stops when
// the context is canceled, after the photo being imported.
func (lib *Library) importTakeout(ctx context.Context, res *TakeoutResult, tmp string, albumTags bool, progress ScanProgress) error {
	var errs []error
	fail := func(it *takeoutItem, err error) {
		res.Failed++
		if len(errs) < 5 {
			errs = append(errs, fmt.Errorf("%s: %w", it.file.name, err))
		}
	}
	// copy copies the given file of the given item into the directory,
	// dated by the item, for those without a date in their metadata
	copyOf := func(it *takeoutItem, tf *takeoutFile) (string, error) {
		fn := filepath.Join(tmp, tf.name)
		if err := tf.copyTo(fn); err != nil {
			return "", err
		}
		if t := it.meta.taken(); !t.IsZero() {
			lt := t.In(time.Local)
			os.Chtimes(fn, lt, lt)
		}
		return fn, nil
	}
	for i, it := range res.Missing {
		if progress != nil {
			progress(i, len(res.Missing))
		}
		if ctx.Err() != nil {
			break
		}
		main := it.file
		if it.edited != nil {
			main = it.edited
		}
		fn, err := copyOf(it, main)
		if err != nil {
			fail(it, err)
			continue
		}
		ph, err := lib.importFile(fn, true)
		os.Remove(fn) // (if it was not moved)
		if errors.Is(err, errAlready) {
			it.ph = ph
			continue
		}
		if err != nil {
			fail(it, err)
			continue
		}
		it.ph = ph
		res.Imported++
		lib.mu.Lock()
		if ph.GPS.IsZero() { // as it was removed
			ph.GPS = it.meta.gps()
		}
		if ph.Doc == "" && it.meta != nil {
			ph.Doc = strings.TrimSpace(it.meta.Description)
		}
		if albumTags {
			for _, a := range it.albums {
				ph.AddTag(a)
			}
		}
		lib.mu.Unlock()
		if it.edited != nil { // the original, in Originals
			if ofn, err := copyOf(it, it.file); err == nil {
				errs = append(errs, lib.addOriginal(ph, ofn))
				os.Remove(ofn)
			}
		}
		if it.live != nil {
			if lfn, err := copyOf(it, it.live); err == nil {
				errs = append(errs, lib.addLive(ph, lfn))
				os.Remove(lfn)
			}
		}
		errs = append(errs, lib.Save(ph))
	}
	if progress != nil {
		progress(len(res.Missing), len(res.Missing))
	}
	return errors.Join(errs...)
}

// String returns a summary of the comparison, with the numbers of those
// not here by year.
func (r *TakeoutResult) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%d photos and videos in Google Photos: %d are here, and %d are not.", r.Items, r.Here, len(r.Missing))
	years := map[int]int{}
	for _, it := range r.Missing {
		years[it.meta.taken().In(time.Local).Year()]++
	}
	if len(years) > 0 {
		var ys []int
		for y := range years {
			ys = append(ys, y)
		}
		slices.Sort(ys)
		var parts []string
		for _, y := range ys {
			label := strconv.Itoa(y)
			if y <= 1 {
				label = "no date"
			}
			parts = append(parts, fmt.Sprintf("%s: %d", label, years[y]))
		}
		b.WriteString(" Not here, by year: " + strings.Join(parts, ", ") + ".")
	}
	switch len(r.Albums) {
	case 0:
	case 1:
		b.WriteString(" 1 album.")
	default:
		fmt.Fprintf(&b, " %d albums.", len(r.Albums))
	}
	return b.String()
}

// missingList returns the list of those not here, one per line, by date.
func (r *TakeoutResult) missingList() string {
	var b strings.Builder
	for _, it := range r.Missing {
		date := "no date"
		if t := it.meta.taken(); !t.IsZero() {
			date = t.In(time.Local).Format("2006-01-02 15:04")
		}
		fmt.Fprintf(&b, "%s  %s", date, it.title())
		if it.file.name != it.title() {
			fmt.Fprintf(&b, " (%s)", it.file.name)
		}
		if len(it.albums) > 0 {
			fmt.Fprintf(&b, "  [%s]", strings.Join(it.albums, ", "))
		}
		b.WriteString("\n")
	}
	return b.String()
}

// ImportTakeout compares the photos of Google Photos with those here, with
// an export of Google Photos from Google Takeout (takeout.google.com): the
// folder of its zip files, or where they were unzipped. It shows how many
// are not here, and imports them, with the original files of those
// edited in Google Photos in Originals, and the videos of Live Photos.
// Google Photos does not let apps list its photos (since March 2025).
func (a *App) ImportTakeout(folder core.Filename) { //types:add
	if a.lib == nil || a.importCancel != nil {
		return
	}
	go func() {
		a.busy.Lock()
		defer a.busy.Unlock()
		a.setStatus("Reading the Google Takeout export…")
		to, err := readTakeout(string(folder))
		if to == nil {
			a.setStatus("")
			a.AsyncLock()
			core.ErrorSnackbar(a, err, "Error reading the Google Takeout export")
			a.AsyncUnlock()
			return
		}
		if err != nil { // of some of its files
			a.AsyncLock()
			core.ErrorSnackbar(a, err, "Error reading some of the Google Takeout export")
			a.AsyncUnlock()
		}
		tmp := filepath.Join(a.lib.Dir, incomingDir)
		os.MkdirAll(tmp, 0o755)
		res := a.lib.matchTakeout(to, tmp, a.progress("Comparing with Google Photos"))
		a.setStatus("")
		a.AsyncLock()
		defer a.AsyncUnlock()
		a.takeoutDialog(to, res)
	}()
}

// takeoutDialog shows the result of comparing the given Google Takeout
// export with the photos here, for importing those not here.
func (a *App) takeoutDialog(to *takeout, res *TakeoutResult) {
	d := core.NewBody("Google Takeout")
	core.NewText(d).SetText(res.String())
	var tags *core.Switch
	if len(res.Missing) > 0 {
		core.NewButton(d).SetType(core.ButtonTonal).SetText("Show the list").SetIcon(icons.List).OnClick(func(e events.Event) {
			textcore.TextDialog(d, "Not here", res.missingList())
		})
		if len(res.Albums) > 0 {
			tags = core.NewSwitch(d).SetText("Tag them with the titles of their albums in Google Photos")
			tags.SetChecked(true)
		}
	}
	d.AddBottomBar(func(bar *core.Frame) {
		if len(res.Missing) == 0 {
			d.AddOK(bar).OnClick(func(e events.Event) { to.close() })
			return
		}
		d.AddCancel(bar).OnClick(func(e events.Event) { to.close() })
		d.AddOK(bar).SetText(translate.Sprintf("Import %d", len(res.Missing))).OnClick(func(e events.Event) {
			albumTags := tags != nil && tags.IsChecked()
			ctx, cancel := context.WithCancel(context.Background())
			a.importCancel = cancel
			a.updateToolbar()
			go func() {
				a.busy.Lock()
				defer a.busy.Unlock()
				defer to.close()
				tmp := filepath.Join(a.lib.Dir, incomingDir)
				os.MkdirAll(tmp, 0o755)
				defer os.RemoveAll(tmp)
				err := a.lib.importTakeout(ctx, res, tmp, albumTags, a.progress("Importing from Google Takeout"))
				canceled := ctx.Err() != nil
				cancel()
				a.AsyncLock()
				defer a.AsyncUnlock()
				a.importCancel = nil
				a.updateToolbar()
				a.statusText = ""
				core.ErrorSnackbar(a, err, "Error importing from Google Takeout")
				msg := fmt.Sprintf("Imported %d photos and videos from Google Takeout", res.Imported)
				if res.Failed > 0 {
					msg += fmt.Sprintf(", %d failed", res.Failed)
				}
				if canceled {
					msg += ", before it was canceled: importing it again imports the rest"
				}
				core.MessageSnackbar(a, msg)
				a.refresh()
			}()
		})
	})
	d.RunDialog(a)
}
