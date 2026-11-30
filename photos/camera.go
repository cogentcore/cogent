// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package photos

import (
	"context"
	"errors"
	"fmt"
	"image"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"cogentcore.org/cogent/photos/imagecapture"
	"cogentcore.org/core/core"
	"cogentcore.org/core/events"
	"cogentcore.org/core/styles"
)

// Photos are imported from cameras and phones connected to the Mac with a
// cable (iPhones, Android phones set to PTP, and most cameras), with
// ImageCaptureCore (see package imagecapture): the
// original files, with all of their metadata, as their locations. Those
// imported are recorded by their keys (see [deviceKey]), so that they are
// not imported again, even when they are deleted here, and those in the
// library already, by their dates and sizes, are not imported either.

// deviceKey returns the key of a file on the device of the given name, for
// knowing whether it was imported: the name of the device, and of the
// file, its size and date.
func deviceKey(device string, f *imagecapture.File) string {
	return fmt.Sprintf("%s|%s|%d|%d", device, f.Name, f.Size, f.Date.Unix())
}

// device is a device that files are imported from, as an
// [imagecapture.Device], or another one in tests.
type device interface {
	Download(f *imagecapture.File, dir, name string) (string, error)
	Close()
}

// deviceImport is what is new on a device, for importing it.
type deviceImport struct {
	dev  device
	name string

	// files are the new files, to import.
	files []*importItem

	// photos and videos are the numbers of new photos and videos, and
	// already the number of those already here, and live those of the
	// videos of Live Photos, which are not imported. edits are the
	// numbers of newer edits of photos here, and originals those of the
	// originals of edited photos, which are put in Originals.
	photos, videos, already, edits, originals int

	// lives are the numbers of the videos of Live Photos, and bursts
	// those of the photos of bursts that were not picked, which are not
	// imported.
	lives, bursts int

	// first and last are the dates of the first and last new files.
	first, last time.Time

	// newEdits, newOriginals, and newLives are the numbers of edits,
	// originals, and videos of Live Photos imported.
	newEdits, newOriginals, newLives int
}

// importKinds are the kinds of the files imported from a device.
type importKinds int32

const (
	// importNew is a new photo or video.
	importNew importKinds = iota

	// importEdit is a newer edit of a photo here, which replaces its file.
	importEdit

	// importOriginal is the original of an edited photo, which is put in
	// Originals.
	importOriginal

	// importLive is the video of a Live Photo, which is put in Live.
	importLive
)

// importItem is a file to import from a device.
type importItem struct {
	f    *imagecapture.File
	kind importKinds

	// ph is the photo here, of an edit or original: that edited, or the
	// new photo once it is imported.
	ph *Photo

	// of is the import of the new edited photo of an original.
	of *importItem

	// keep is whether the file of the photo, which is its original, is
	// kept in Originals when it is replaced by an edit.
	keep bool
}

// The edits of photos made in a phone, as an iPhone, are on it as their
// own files, with an E after IMG_, as IMG_E1234.HEIC for IMG_1234.HEIC,
// with the same date and the original size (unless cropped), which are
// imported in place of the originals, which are kept in Originals.

// editedNumber returns the number of the given name of a file without
// its extension, as 1234 for IMG_E1234, if it is that of an edit, as
// made by iPhones.
func editedNumber(base string) (string, bool) {
	num, ok := strings.CutPrefix(strings.ToUpper(base), "IMG_E")
	if !ok || num == "" {
		return "", false
	}
	for _, c := range num {
		if c < '0' || c > '9' {
			return "", false
		}
	}
	return num, true
}

// sameSecond returns whether the given times are in the same second.
func sameSecond(a, b time.Time) bool {
	return a.Truncate(time.Second).Equal(b.Truncate(time.Second))
}

// The videos of Live Photos have the names of their photos, as
// IMG_1234.MOV for IMG_1234.HEIC, and are short, and taken with them:
// phones use the same numbers again after 9999, so that other videos can
// have the names of photos.
const (
	// liveMaxDuration is the longest video of a Live Photo.
	liveMaxDuration = 5 * time.Second

	// liveMaxOffset is the most time between the start of the video of a
	// Live Photo and its photo.
	liveMaxOffset = 3 * time.Second
)

// isLiveVideo returns whether the given video, with its date and length,
// can be that of the Live Photo of the given photo.
func isLiveVideo(v, ph *Photo) bool {
	return v.Duration <= liveMaxDuration && v.DateTaken.Sub(ph.DateTaken).Abs() <= liveMaxOffset
}

// burstSkipped returns the photos of bursts that are not imported: those
// not picked in the phone, of the bursts with some picked.
func burstSkipped(files []*imagecapture.File) map[*imagecapture.File]bool {
	picked := map[string]bool{}
	for _, f := range files {
		if f.Burst != "" && f.BurstPicked {
			picked[f.Burst] = true
		}
	}
	res := map[*imagecapture.File]bool{}
	for _, f := range files {
		if f.Burst != "" && picked[f.Burst] && !f.BurstPicked {
			res[f] = true
		}
	}
	return res
}

// samePhoto returns whether the given photo here is the same as the given
// file, of the given name without extension, which has its date and size:
// with the same name (as from Google Photos, where it has the name it had
// in the phone), or the same file size. Photos taken in the same second
// with the same size, as those of bursts, are not the same.
func (lib *Library) samePhoto(ph *Photo, base string, fileSize int64) bool {
	if strings.EqualFold(ph.OrigName, base) {
		return true
	}
	st, err := os.Stat(lib.PhotoFile(ph))
	return err == nil && st.Size() == fileSize
}

// newOnDevice returns what is new on the given device, of its given files:
// those not imported before, nor here already. Of the photos edited in
// the phone, the edits are imported (and newer ones replace older ones
// here), and their originals are put in Originals. The videos of Live
// Photos (a .MOV with the name of a photo) are put in Live, with their
// photos. Of bursts, only the photos picked are imported, or all of them
// if none are.
func (lib *Library) newOnDevice(dev device, name string, files []*imagecapture.File) *deviceImport {
	di := &deviceImport{dev: dev, name: name}
	lib.forgetDroppedImports(name)
	imported := lib.store.imported()
	skip := burstSkipped(files)
	di.bursts = len(skip)
	// the files by their names without extension, in upper case, and
	// whether they are videos: phones use the same numbers again after
	// 9999, so that there can be more than one
	byName := map[string][]*imagecapture.File{}
	key := func(base string, movie bool) string { return fmt.Sprintf("%s|%v", strings.ToUpper(base), movie) }
	for _, f := range files {
		base, _ := splitExt(f.Name)
		if isMediaFile(f.Name) {
			k := key(base, f.Movie)
			byName[k] = append(byName[k], f)
		}
	}
	// named returns the file of the given name, a video or not, taken
	// within the given time of the given date (0 for the same second)
	named := func(base string, movie bool, date time.Time, within time.Duration) *imagecapture.File {
		for _, f := range byName[key(base, movie)] {
			if f.Date.Sub(date).Abs() <= within {
				return f
			}
		}
		return nil
	}
	// liveStill returns the photo of the given video, if it is that of a
	// Live Photo (see [isLiveVideo]): one with its name, taken with it
	liveStill := func(f *imagecapture.File) *imagecapture.File {
		if !f.Movie || f.Duration > liveMaxDuration {
			return nil
		}
		base, _ := splitExt(f.Name)
		return named(base, false, f.Date, liveMaxOffset)
	}
	lib.mu.RLock()
	defer lib.mu.RUnlock()
	same := map[string][]*Photo{}
	byOrig := map[string][]*Photo{} // by OrigName, upper case
	for _, ph := range lib.photos {
		if ph.Size != (image.Point{}) && ph.inAll() {
			k := sameKey(ph.DateTaken, ph.Size)
			same[k] = append(same[k], ph)
		}
		if !ph.IsOriginal {
			on := strings.ToUpper(ph.OrigName)
			byOrig[on] = append(byOrig[on], ph)
		}
	}
	// isHere returns whether the given file is here already, by its date
	// and size (see [Library.samePhoto]).
	isHere := func(f *imagecapture.File) bool {
		if f.Movie {
			return false
		}
		base, _ := splitExt(f.Name)
		for _, ph := range same[sameKey(noZone(f.Date), image.Pt(f.Width, f.Height))] {
			if lib.samePhoto(ph, base, f.Size) {
				return true
			}
		}
		return false
	}
	// here returns the photo here imported from the given files, by their
	// names and the date
	here := func(date time.Time, files ...*imagecapture.File) *Photo {
		for _, f := range files {
			if f == nil {
				continue
			}
			base, _ := splitExt(f.Name)
			for _, ph := range byOrig[strings.ToUpper(base)] {
				if sameSecond(ph.DateTaken, date) || ph.DateSet {
					return ph
				}
			}
		}
		return nil
	}
	paired := map[*imagecapture.File]bool{}
	stillItem := map[*imagecapture.File]*importItem{} // the new photo of a still
	add := func(it *importItem) {
		di.files = append(di.files, it)
		f := it.f
		if it.kind != importNew {
			return
		}
		if f.Movie {
			di.videos++
		} else {
			di.photos++
		}
		if di.first.IsZero() || f.Date.Before(di.first) {
			di.first = f.Date
		}
		if f.Date.After(di.last) {
			di.last = f.Date
		}
	}
	for _, e := range files {
		base, _ := splitExt(e.Name)
		num, ok := editedNumber(base)
		if !ok || !isMediaFile(e.Name) || e.Movie || skip[e] {
			continue // the videos of Live Photos are below
		}
		o := named("IMG_"+num, false, e.Date, 0) // not another one with the number
		paired[e] = true
		if o != nil {
			paired[o] = true
		}
		date := noZone(e.Date)
		ph := here(date, e, o)
		switch {
		case ph == nil:
			if imported[deviceKey(name, e)] || isHere(e) {
				di.already++
				continue
			}
			ie := &importItem{f: e}
			add(ie)
			stillItem[e] = ie
			if o != nil {
				stillItem[o] = ie
				add(&importItem{f: o, kind: importOriginal, of: ie})
				di.originals++
			}
		case o != nil && strings.EqualFold(ph.OrigName, "IMG_"+num): // the original is here
			add(&importItem{f: e, kind: importEdit, ph: ph, keep: ph.Original == ""})
			di.edits++
			if ph.Original == "" {
				di.originals++
			}
		default: // the edit is here
			if !imported[deviceKey(name, e)] { // a newer one
				add(&importItem{f: e, kind: importEdit, ph: ph})
				di.edits++
			} else {
				di.already++
			}
			if ph.Original == "" && o != nil {
				add(&importItem{f: o, kind: importOriginal, ph: ph})
				di.originals++
			}
		}
	}
	var lives []*imagecapture.File
	for _, f := range files {
		if paired[f] || skip[f] || !isMediaFile(f.Name) {
			continue
		}
		if liveStill(f) != nil {
			lives = append(lives, f)
			continue
		}
		if imported[deviceKey(name, f)] || isHere(f) {
			di.already++
			continue
		}
		it := &importItem{f: f}
		add(it)
		if !f.Movie {
			stillItem[f] = it
		}
	}

	// the videos of Live Photos, with the photos they are of: that of an
	// edit, if it has one, or else that of the original
	for _, f := range lives {
		base, _ := splitExt(f.Name)
		still := liveStill(f)
		if skip[still] {
			continue
		}
		var other *imagecapture.File // the edit or original of the still
		if num, ok := editedNumber(base); ok {
			other = named("IMG_"+num, false, still.Date, 0)
		} else if num, ok := strings.CutPrefix(strings.ToUpper(base), "IMG_"); ok {
			if named("IMG_E"+num, true, f.Date, liveMaxOffset) != nil {
				continue // that of the edit is used
			}
			other = named("IMG_E"+num, false, still.Date, 0)
		}
		it := stillItem[still]
		if it == nil && other != nil {
			it = stillItem[other]
		}
		if it != nil {
			add(&importItem{f: f, kind: importLive, of: it})
			di.lives++
			continue
		}
		if ph := here(noZone(still.Date), still, other); ph != nil && ph.LiveExt == "" {
			add(&importItem{f: f, kind: importLive, ph: ph})
			di.lives++
		}
	}
	return di
}

// importedDropped is the key in the meta of the store of whether the
// records of the photos of devices that were dropped as the same as
// others taken in the same second, as those of bursts, were forgotten
// (see [Library.forgetDroppedImports]).
const importedDropped = "importedDroppedForgotten"

// forgetDroppedImports forgets, once, that the photos of the given device
// were imported, of those that are not here, as they were dropped as the
// same as others taken in the same second with the same size, as those of
// bursts, before they were told apart by their names and file sizes (see
// [Library.samePhoto]): those not here taken in the same second as others
// here from the device, so that they are imported again.
func (lib *Library) forgetDroppedImports(device string) {
	if lib.store.meta(importedDropped) != "" {
		return
	}
	lib.mu.RLock()
	names := map[string]bool{} // the names of the files and the seconds of the photos here
	seconds := map[string]bool{}
	for _, ph := range lib.photos {
		sec := ph.DateTaken.Format(DateFileFormat)
		seconds[sec] = true
		names[strings.ToUpper(ph.OrigName)+"|"+sec] = true
	}
	lib.mu.RUnlock()
	var forget []string
	for k := range lib.store.imported() {
		p := strings.Split(k, "|")
		if len(p) != 4 || p[0] != device || !isImageFile(p[1]) {
			continue
		}
		var unix int64
		fmt.Sscan(p[3], &unix)
		base, _ := splitExt(p[1])
		sec := noZone(time.Unix(unix, 0)).Format(DateFileFormat)
		if _, ok := editedNumber(base); !ok && seconds[sec] && !names[strings.ToUpper(base)+"|"+sec] {
			forget = append(forget, k)
		}
	}
	if err := lib.store.removeImported(forget...); err != nil {
		slog.Error("photos: forgetting the photos dropped in imports", "err", err)
		return
	}
	slog.Info("photos: forgot the photos dropped in imports", "n", len(forget))
	lib.store.setMeta(importedDropped, time.Now().Format(time.RFC3339))
}

// importDevice downloads the new files of the given import and adds them
// to the library, renamed by their dates, with the given tags, recording
// them as imported, until the context is canceled, which stops it after
// the file being downloaded, keeping those imported so far. Newer edits
// replace the files of their photos, and originals are put in Originals.
func (lib *Library) importDevice(ctx context.Context, di *deviceImport, tags []string, progress ScanProgress) ([]*Photo, error) {
	incoming := filepath.Join(lib.Dir, incomingDir)
	if err := os.MkdirAll(incoming, 0o755); err != nil {
		return nil, err
	}
	defer os.RemoveAll(incoming)
	var errs []error
	var phs, already []*Photo
	for i, it := range di.files {
		if progress != nil {
			progress(i, len(di.files))
		}
		if ctx.Err() != nil {
			break
		}
		f := it.f
		target := it.ph
		if it.of != nil {
			target = it.of.ph
		}
		if it.kind != importNew && target == nil { // its edit was not imported
			continue
		}
		fn, err := di.dev.Download(f, incoming, f.Name)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		switch it.kind {
		case importEdit:
			err = lib.replaceWithEdit(target, fn, it.keep)
			if err == nil {
				di.newEdits++
				if it.keep {
					di.newOriginals++
				}
			}
		case importOriginal:
			err = lib.addOriginal(target, fn)
			if err == nil {
				di.newOriginals++
			}
		case importLive:
			err = lib.addLive(target, fn)
			if err == nil {
				di.newLives++
			}
		default:
			var ph *Photo
			ph, err = lib.importFile(fn, true)
			if errors.Is(err, errAlready) {
				already = append(already, ph)
				err = nil
			} else if err == nil {
				phs = append(phs, ph)
			}
			if err == nil {
				it.ph = ph
				for _, t := range tags {
					ph.AddTag(t)
				}
			}
		}
		os.Remove(fn) // (if it was not moved)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		errs = append(errs, lib.store.setImported(deviceKey(di.name, f)))
	}
	if len(tags) == 0 {
		already = nil
	}
	errs = append(errs, lib.Save(append(phs, already...)...))
	return phs, errors.Join(errs...)
}

// ImportFromCamera imports the new photos and videos from a camera or
// phone connected with a cable: an iPhone must be unlocked, and trust the
// Mac, and an Android phone must be set to PTP (Transfer photos) in its
// USB notification, not to file transfer.
func (a *App) ImportFromCamera() { //types:add
	if a.lib == nil {
		return
	}
	go func() {
		devs := imagecapture.Devices()
		if len(devs) == 0 {
			a.AsyncLock()
			core.MessageSnackbar(a, "Connect a camera or phone with a cable: unlock an iPhone, and tap Trust if it asks; set an Android phone to PTP (Transfer photos)")
			a.AsyncUnlock()
			return
		}
		dev := devs[0]
		a.setStatus("Reading the photos on " + dev.Name + "…")
		files, err := dev.Open(5*time.Minute, func() {
			a.setStatus("Unlock " + dev.Name + " to read its photos…")
		})
		a.setStatus("")
		if err != nil {
			a.AsyncLock()
			core.ErrorSnackbar(a, err)
			a.AsyncUnlock()
			return
		}
		di := a.lib.newOnDevice(dev, dev.Name, files)
		a.AsyncLock()
		a.importDialog(di)
		a.AsyncUnlock()
	}()
}

// importDialog shows what is new on a device, for importing it, with a tag.
func (a *App) importDialog(di *deviceImport) {
	d := core.NewBody("Import from " + di.name)
	var msg string
	if di.photos+di.videos == 0 {
		msg = "No new photos or videos."
	} else {
		msg = fmt.Sprintf("%d new photos and %d new videos, from %s to %s.", di.photos, di.videos,
			di.first.Format("Jan 2, 2006"), di.last.Format("Jan 2, 2006"))
	}
	if di.already > 0 {
		msg += fmt.Sprintf(" %d are here already.", di.already)
	}
	if di.edits > 0 {
		msg += fmt.Sprintf(" %d photos here were edited again, and their edits replace them.", di.edits)
	}
	if di.originals > 0 {
		msg += fmt.Sprintf(" The originals of %d edited photos are put in Originals.", di.originals)
	}
	if di.lives > 0 {
		msg += fmt.Sprintf(" The videos of %d Live Photos are put in Live, with their photos.", di.lives)
	}
	if di.bursts > 0 {
		msg += fmt.Sprintf(" %d photos of bursts that were not picked are not imported.", di.bursts)
	}
	core.NewText(d).SetText(msg)
	var tag *core.TextField
	if len(di.files) > 0 {
		core.NewText(d).SetType(core.TextSupporting).SetText("A tag for them, if any, as 2026/Trip or 2026 Trip:")
		tag = core.NewTextField(d)
		tag.Styler(func(s *styles.Style) { s.Min.X.Em(20) })
	}
	d.AddBottomBar(func(bar *core.Frame) {
		if len(di.files) == 0 {
			d.AddOK(bar).OnClick(func(e events.Event) { di.dev.Close() })
			return
		}
		d.AddCancel(bar).OnClick(func(e events.Event) { di.dev.Close() })
		d.AddOK(bar).SetText("Import").OnClick(func(e events.Event) {
			var tags []string
			if t := strings.TrimSpace(tag.Text()); t != "" {
				tags = []string{t}
			}
			ctx, cancel := context.WithCancel(context.Background())
			a.importCancel = cancel
			a.updateToolbar()
			go func() {
				a.busy.Lock()
				defer a.busy.Unlock()
				phs, err := a.lib.importDevice(ctx, di, tags, a.progress("Importing"))
				canceled := ctx.Err() != nil
				cancel()
				di.dev.Close()
				a.AsyncLock()
				defer a.AsyncUnlock()
				a.importCancel = nil
				a.updateToolbar()
				a.statusText = ""
				core.ErrorSnackbar(a, err, "Error importing")
				msg := fmt.Sprintf("Imported %d photos and videos", len(phs))
				if di.newEdits > 0 {
					msg += fmt.Sprintf(", %d newer edits", di.newEdits)
				}
				if di.newOriginals > 0 {
					msg += fmt.Sprintf(", %d originals into Originals", di.newOriginals)
				}
				if di.newLives > 0 {
					msg += fmt.Sprintf(", %d Live Photo videos", di.newLives)
				}
				if canceled {
					msg += ", before it was canceled"
				}
				core.MessageSnackbar(a, msg)
				a.refresh()
			}()
		})
	})
	d.RunDialog(a)
}

// CancelImport stops importing from the camera or phone, after the file being
// downloaded, keeping those imported so far: importing again imports
// the rest.
func (a *App) CancelImport() { //types:add
	if a.importCancel != nil {
		a.importCancel()
	}
}
