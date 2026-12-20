// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package photos

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
)

// The photos are backed up to Google Photos (see [Library.backupGoogle]),
// in one or more accounts, each with the photos taken in its dates (see
// [BackupAccount]): each photo once, with an album for each tag, named as
// the tag, as "2017 / Kyoto", which can be shared in Google Photos. Photos
// in the trash here, those deleted here, and those no longer in the dates
// of the account, are moved into the GoogleTrash album there, as apps
// cannot delete photos in Google Photos: they are to be deleted there by
// hand, and are then forgotten here.

// BackupAccount is a Google account that photos are backed up to: those
// taken in its dates. A photo in the dates of more than one is backed up
// to each of them.
type BackupAccount struct {

	// Account is the email address of the Google account.
	Account string

	// From is the first day of the photos backed up to it, or none for
	// those from the start.
	From time.Time `display:"date"`

	// To is the last day of the photos backed up to it, or none for those
	// up to now.
	To time.Time `display:"date"`
}

// day returns the start of the day of the given time, in its location,
// as the dates of photos are: without a time zone, as UTC.
func day(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// Has returns whether the given photo was taken in the dates of the
// account.
func (ba *BackupAccount) Has(ph *Photo) bool {
	if !ba.From.IsZero() && ph.DateTaken.Before(day(ba.From)) {
		return false
	}
	if !ba.To.IsZero() && !ph.DateTaken.Before(day(ba.To).AddDate(0, 0, 1)) {
		return false
	}
	return true
}

// GoogleBackup is the state of the backup of a photo in Google Photos.
type GoogleBackup struct {

	// ID is the ID of the photo in Google Photos.
	ID string

	// Mod and Bytes are the modification time and size of the file of
	// the photo uploaded, which is uploaded again when they change, as
	// after rotating it.
	Mod   time.Time
	Bytes int64

	// Doc is the description of the photo there. It is saved as Desc, as
	// it was named before, for existing backups.
	Doc string `json:"Desc,omitempty"`

	// Albums are the IDs of the albums it is in there.
	Albums []string `json:",omitempty"`

	// There is whether the photo was in Google Photos already, as from a
	// phone that backs up to it, when it was uploaded: Google gives the
	// photo there for the same bytes, which apps cannot put in their
	// albums, nor see, as it was not added by the app.
	There bool `json:",omitempty"`
}

// backupKey is the start of the keys of the states of the backups in the
// meta of the store, followed by the account.
const backupKey = "googleBackup:"

// trashAlbumTitle is the title of the album of the photos in Google Photos
// to be deleted there by hand.
const trashAlbumTitle = "GoogleTrash"

// backupAlbum is an album of the backup in Google Photos.
type backupAlbum struct {
	ID    string
	Title string
}

// backupState is the state of the backup in a Google account, other than
// that of the photos, in [Photo.Backups].
type backupState struct {

	// Albums are the albums of the tags, by tag.
	Albums map[string]*backupAlbum

	// Trash is the GoogleTrash album, if made.
	Trash *backupAlbum

	// Deleted are the backups of the photos deleted here, which are in
	// the GoogleTrash album until they are deleted there.
	Deleted []*GoogleBackup
}

// backupMu is the mutex of the state of the backups in the stores.
var backupMu sync.Mutex

// loadBackup returns the state of the backup in the given account, under
// [backupMu].
func (lib *Library) loadBackup(account string) *backupState {
	bs := &backupState{}
	if s := lib.store.meta(backupKey + account); s != "" {
		if err := json.Unmarshal([]byte(s), bs); err != nil {
			slog.Error("photos: the state of the backup in Google Photos", "err", err)
		}
	}
	if bs.Albums == nil {
		bs.Albums = map[string]*backupAlbum{}
	}
	return bs
}

// backupState returns a copy of the state of the backup in the given
// account.
func (lib *Library) backupState(account string) *backupState {
	backupMu.Lock()
	defer backupMu.Unlock()
	return lib.loadBackup(account)
}

// updateBackup changes the state of the backup in the given account with
// the given function, and saves it.
func (lib *Library) updateBackup(account string, fun func(bs *backupState)) error {
	backupMu.Lock()
	defer backupMu.Unlock()
	bs := lib.loadBackup(account)
	fun(bs)
	b, err := json.Marshal(bs)
	if err != nil {
		return err
	}
	return lib.store.setMeta(backupKey+account, string(b))
}

// backupAccounts returns the accounts that photos have been backed up to.
func (lib *Library) backupAccounts() []string {
	var res []string
	for k := range lib.store.metaPrefix(backupKey) {
		res = append(res, strings.TrimPrefix(k, backupKey))
	}
	slices.Sort(res)
	return res
}

// renameBackupTags renames the tags of the albums of the backup with the
// given function, after renaming the tags, so that the albums are renamed
// in Google Photos, instead of new ones made. An album of a tag renamed as
// one that has one already is left, and the photos are moved out of it.
func (lib *Library) renameBackupTags(rename func(tag string) string) error {
	var errs []error
	for _, acct := range lib.backupAccounts() {
		errs = append(errs, lib.renameAccountTags(acct, rename))
	}
	return errors.Join(errs...)
}

// renameAccountTags does [Library.renameBackupTags] for the given account.
func (lib *Library) renameAccountTags(account string, rename func(tag string) string) error {
	return lib.updateBackup(account, func(bs *backupState) {
		albums := map[string]*backupAlbum{}
		for t, a := range bs.Albums {
			if rename(t) == t {
				albums[t] = a
			}
		}
		for t, a := range bs.Albums {
			if nt := rename(t); nt != t && nt != "" && albums[nt] == nil {
				albums[nt] = a
			}
		}
		bs.Albums = albums
	})
}

// deletedBackups records the backups of the given photos, which are being
// deleted here, to be moved into the GoogleTrash album.
func (lib *Library) deletedBackups(phs []*Photo) error {
	del := map[string][]*GoogleBackup{}
	for _, ph := range phs {
		for acct, b := range ph.Backups {
			if !b.There { // (which cannot be put in GoogleTrash)
				del[acct] = append(del[acct], b)
			}
		}
	}
	var errs []error
	for acct, bs := range del {
		errs = append(errs, lib.updateBackup(acct, func(st *backupState) {
			st.Deleted = append(st.Deleted, bs...)
		}))
	}
	return errors.Join(errs...)
}

// albumTitle returns the title of the album of the given tag, as
// "2017 / Kyoto".
func albumTitle(tag string) string {
	return tagLabel(tag)
}

// BackupResult is the result of backing up the photos to Google Photos.
type BackupResult struct {

	// Uploaded is the number of photos uploaded.
	Uploaded int

	// Left is the number of photos not uploaded yet, after stopping.
	Left int

	// Albums is the number of albums made.
	Albums int

	// FromGoogle is the number of photos not uploaded as they came from
	// Google Photos (see [Photo.GoogleID]), where they are already.
	FromGoogle int

	// ToDelete is the number of photos in the GoogleTrash album, to be
	// deleted in Google Photos by hand.
	ToDelete int

	// Failed is the number of photos that could not be uploaded.
	Failed int

	// There is the number of photos uploaded that were in Google Photos
	// already, as from a phone, which apps cannot put in their albums
	// (see [GoogleBackup.There]).
	There int
}

func (r *BackupResult) String() string {
	var s []string
	if r.Uploaded > 0 || r.Left == 0 {
		s = append(s, fmt.Sprintf("Backed up %d photos", r.Uploaded))
	}
	if r.Left > 0 {
		s = append(s, fmt.Sprintf("%d left to back up", r.Left))
	}
	if r.Albums > 0 {
		s = append(s, fmt.Sprintf("made %d albums", r.Albums))
	}
	if r.Failed > 0 {
		s = append(s, fmt.Sprintf("%d failed", r.Failed))
	}
	if r.There > 0 {
		s = append(s, fmt.Sprintf("%d were in Google Photos already, as from your phone, where apps cannot put them in albums", r.There))
	}
	if r.FromGoogle > 0 {
		s = append(s, fmt.Sprintf("%d came from Google Photos, and are not in its albums", r.FromGoogle))
	}
	if r.ToDelete > 0 {
		s = append(s, fmt.Sprintf("%d in %s to delete in Google Photos", r.ToDelete, trashAlbumTitle))
	}
	return strings.Join(s, "; ")
}

// errQuota is the error when the limit of requests to Google Photos per
// day is reached.
var errQuota = errors.New("Google Photos' limit of requests for today was reached: back up again tomorrow to go on from where it stopped")

// backupGoogle backs up the photos to Google Photos, in the given account,
// those for which has returns true (all if nil), with the given client of
// the Library API signed in to that account: it uploads the photos not
// uploaded yet (and those changed since), except those in the trash and
// those that came from Google Photos, puts them in an album for each of
// their tags, updates their descriptions, and moves those in the trash,
// deleted, or no longer for the account, into the GoogleTrash album, until
// they are deleted there. It can be stopped (and is, by the limit of
// requests per day), and goes on from there the next time.
func (lib *Library) backupGoogle(ctx context.Context, lc *libraryClient, account string, has func(ph *Photo) bool, progress ScanProgress) (*BackupResult, error) {
	return lib.backupGoogleOnly(ctx, lc, account, has, nil, progress)
}

// backupGoogleOnly does [Library.backupGoogle] for only the photos for
// which only returns true, or all of them if it is nil, as for trying it
// with a few: the others are left as they are, not uploaded, nor moved to
// the GoogleTrash album.
func (lib *Library) backupGoogleOnly(ctx context.Context, lc *libraryClient, account string, has, only func(ph *Photo) bool, progress ScanProgress) (*BackupResult, error) {
	if has == nil {
		has = func(ph *Photo) bool { return true }
	}
	bk := &backup{lib: lib, lc: lc, account: account, has: has, only: only, res: &BackupResult{}, progress: progress}
	err := bk.run(ctx)
	if isQuota(err) {
		err = errQuota
	}
	if errors.Is(err, context.Canceled) {
		err = nil
	}
	err = errors.Join(append([]error{err}, bk.errs...)...)
	if err != nil {
		slog.Error("photos: backing up to Google Photos", "err", err)
	}
	return bk.res, err
}

// backup is the backing up of the photos to Google Photos.
type backup struct {
	lib      *Library
	lc       *libraryClient
	res      *BackupResult
	progress ScanProgress

	// account is the Google account, and has returns whether a photo is
	// for it, by its date.
	account string
	has     func(ph *Photo) bool

	// only returns whether a photo is backed up, if not nil, as for
	// backing up only some of them.
	only func(ph *Photo) bool

	// albums are the IDs of the albums there.
	albums map[string]bool

	// errs are the errors of the photos and albums, after which it goes on.
	errs []error
}

// fail records the given error, of a photo or an album, after which the
// backup goes on, returning it if it is the limit of requests or a stop,
// after which it stops.
func (bk *backup) fail(err error) error {
	if err == nil {
		return nil
	}
	if isQuota(err) || errors.Is(err, context.Canceled) {
		return err
	}
	if len(bk.errs) < 5 {
		bk.errs = append(bk.errs, err)
	}
	return nil
}

// of returns the backup of the given photo in the account, if any, under
// the lock.
func (bk *backup) of(ph *Photo) *GoogleBackup {
	return ph.Backups[bk.account]
}

// ours returns the backup of the given photo in the account, if it was
// added by the app, which can be put in its albums (see
// [GoogleBackup.There]), under the lock.
func (bk *backup) ours(ph *Photo) *GoogleBackup {
	if b := ph.Backups[bk.account]; b != nil && !b.There {
		return b
	}
	return nil
}

// set sets the backup of the given photo in the account, or removes it if
// nil, under the lock.
func (bk *backup) set(ph *Photo, b *GoogleBackup) {
	if b == nil {
		delete(ph.Backups, bk.account)
		if len(ph.Backups) == 0 {
			ph.Backups = nil
		}
		return
	}
	if ph.Backups == nil {
		ph.Backups = map[string]*GoogleBackup{}
	}
	ph.Backups[bk.account] = b
}

// in returns whether the given photo is among those backed up (see
// [backup.only]).
func (bk *backup) in(ph *Photo) bool {
	return bk.only == nil || bk.only(ph)
}

// wants returns whether the given photo is to be in the account, and in
// the albums of its tags there: it is not in the trash, and is in the
// dates of the account.
func (bk *backup) wants(ph *Photo) bool {
	return ph.inAll() && bk.has(ph)
}

// state returns a copy of the state of the backup in the account.
func (bk *backup) state() *backupState {
	return bk.lib.backupState(bk.account)
}

// update changes the state of the backup in the account.
func (bk *backup) update(fun func(bs *backupState)) error {
	return bk.lib.updateBackup(bk.account, fun)
}

func (bk *backup) run(ctx context.Context) error {
	lib := bk.lib
	if bk.account == "" {
		return errors.New("no Google account to back up to")
	}
	if err := bk.checkAlbums(ctx); err != nil {
		return err
	}
	if err := bk.checkGone(ctx); err != nil {
		return err
	}
	bk.checkChanged()
	if err := bk.upload(ctx); err != nil {
		return err
	}
	if err := bk.makeAlbums(ctx); err != nil {
		return err
	}
	if err := bk.fillAlbums(ctx); err != nil {
		return err
	}
	if err := bk.setDescs(ctx); err != nil {
		return err
	}
	lib.mu.RLock()
	for _, ph := range lib.photos {
		if !bk.in(ph) {
			continue
		}
		if bk.ours(ph) != nil && !bk.wants(ph) {
			bk.res.ToDelete++
		}
	}
	lib.mu.RUnlock()
	bk.res.ToDelete += len(bk.state().Deleted)
	return nil
}

// checkAlbums gets the albums there, forgetting those that are gone, as
// when deleted there, which are made again.
func (bk *backup) checkAlbums(ctx context.Context) error {
	albums, err := bk.lc.albums(ctx)
	if err != nil {
		return err
	}
	titles := map[string]string{}
	for _, a := range albums {
		titles[a.ID] = a.Title
	}
	bk.albums = map[string]bool{}
	for id := range titles {
		bk.albums[id] = true
	}
	return bk.update(func(bs *backupState) {
		for t, a := range bs.Albums {
			if title, ok := titles[a.ID]; ok {
				a.Title = title
			} else {
				delete(bs.Albums, t)
			}
		}
		if bs.Trash != nil && !bk.albums[bs.Trash.ID] {
			bs.Trash = nil
		}
	})
}

// checkGone forgets the photos to be deleted there, in the trash here or
// deleted here, that were deleted there.
func (bk *backup) checkGone(ctx context.Context) error {
	lib := bk.lib
	var ids []string
	lib.mu.RLock()
	for _, ph := range lib.photos {
		if !bk.in(ph) {
			continue
		}
		if b := bk.ours(ph); b != nil && !bk.wants(ph) {
			ids = append(ids, b.ID)
		}
	}
	lib.mu.RUnlock()
	for _, b := range bk.state().Deleted {
		ids = append(ids, b.ID)
	}
	gone := map[string]bool{}
	for c := range slices.Chunk(ids, libraryBatch) {
		g, err := bk.lc.gone(ctx, c)
		if err != nil {
			return err
		}
		for id := range g {
			gone[id] = true
		}
	}
	return bk.forget(gone)
}

// forget forgets the backups of the photos with the given IDs, which are
// gone there.
func (bk *backup) forget(gone map[string]bool) error {
	if len(gone) == 0 {
		return nil
	}
	lib := bk.lib
	var changed []*Photo
	lib.mu.Lock()
	for _, ph := range lib.photos {
		if b := bk.of(ph); b != nil && gone[b.ID] {
			bk.set(ph, nil)
			changed = append(changed, ph)
		}
	}
	err := lib.store.put(changed...)
	lib.mu.Unlock()
	return errors.Join(err, bk.update(func(bs *backupState) {
		bs.Deleted = slices.DeleteFunc(bs.Deleted, func(b *GoogleBackup) bool { return gone[b.ID] })
	}))
}

// checkChanged makes the photos whose files changed since they were
// uploaded be uploaded again, with their old ones moved to the
// GoogleTrash album.
func (bk *backup) checkChanged() {
	lib := bk.lib
	type file struct {
		ph   *Photo
		name string
		b    *GoogleBackup
	}
	var files []file
	lib.mu.RLock()
	for _, ph := range lib.photos {
		if !bk.in(ph) {
			continue
		}
		if b := bk.of(ph); b != nil && bk.wants(ph) {
			files = append(files, file{ph, lib.PhotoFile(ph), b})
		}
	}
	lib.mu.RUnlock()
	var old []*GoogleBackup
	var changed []*Photo
	for _, f := range files {
		st, err := os.Stat(f.name)
		if err != nil || (st.ModTime().Equal(f.b.Mod) && st.Size() == f.b.Bytes) {
			continue
		}
		lib.mu.Lock()
		if bk.of(f.ph) == f.b {
			bk.set(f.ph, nil)
			if !f.b.There { // (which cannot be put in GoogleTrash)
				old = append(old, f.b)
			}
			changed = append(changed, f.ph)
		}
		lib.mu.Unlock()
	}
	if len(old) > 0 {
		lib.mu.Lock()
		bk.fail(lib.store.put(changed...))
		lib.mu.Unlock()
		bk.fail(bk.update(func(bs *backupState) { bs.Deleted = append(bs.Deleted, old...) }))
	}
}

// upload uploads the photos not uploaded yet, other than those in the
// trash and those from Google Photos, in batches, saving each.
func (bk *backup) upload(ctx context.Context) error {
	lib := bk.lib
	type file struct {
		ph   *Photo
		name string
		ext  string
		desc string
	}
	var files []file
	lib.mu.RLock()
	todo := lib.photosLocked(func(ph *Photo) bool {
		return bk.in(ph) && bk.of(ph) == nil && bk.wants(ph)
	})
	for _, ph := range todo {
		if ph.GoogleID != "" {
			bk.res.FromGoogle++
			continue
		}
		files = append(files, file{ph, lib.PhotoFile(ph), ph.Ext, ph.Doc})
	}
	lib.mu.RUnlock()
	slices.Reverse(files) // the oldest first, as in Google Photos
	for i := 0; i < len(files); i += libraryBatch {
		if bk.progress != nil {
			bk.progress(i, len(files))
		}
		if ctx.Err() != nil {
			bk.res.Left = len(files) - i
			return ctx.Err()
		}
		batch := files[i:min(i+libraryBatch, len(files))]
		items := make([]newItem, len(batch))
		backups := make([]*GoogleBackup, len(batch))
		errs := make([]error, len(batch))
		var wg sync.WaitGroup
		sem := make(chan struct{}, 4)
		for j, f := range batch {
			wg.Add(1)
			sem <- struct{}{}
			go func() {
				defer func() { <-sem; wg.Done() }()
				st, err := os.Stat(f.name)
				if err != nil {
					errs[j] = err
					return
				}
				tok, err := bk.lc.upload(ctx, f.name, f.ext)
				if err != nil {
					errs[j] = fmt.Errorf("%s: %w", f.ph.Filename(), err)
					return
				}
				items[j] = newItem{Token: tok, Filename: f.ph.Filename(), Doc: f.desc}
				backups[j] = &GoogleBackup{Mod: st.ModTime(), Bytes: st.Size(), Doc: f.desc}
			}()
		}
		wg.Wait()
		var create []newItem
		var created []int
		for j, err := range errs {
			if err != nil {
				if isQuota(err) || errors.Is(err, context.Canceled) {
					bk.res.Left = len(files) - i
					return err
				}
				bk.res.Failed++
				bk.fail(err)
				continue
			}
			create = append(create, items[j])
			created = append(created, j)
		}
		if len(create) == 0 {
			continue
		}
		ids, ierrs, err := bk.lc.create(ctx, create)
		if err != nil {
			bk.res.Left = len(files) - i
			return err
		}
		// those that were there already, which the app cannot see
		var added []string
		for k := range created {
			if ierrs[k] == nil {
				added = append(added, ids[k])
			}
		}
		there, err := bk.lc.gone(ctx, added)
		if err != nil {
			bk.res.Left = len(files) - i
			return err
		}
		var changed []*Photo
		lib.mu.Lock()
		for k, j := range created {
			if ierrs[k] != nil {
				bk.res.Failed++
				bk.fail(fmt.Errorf("%s: %w", batch[j].ph.Filename(), ierrs[k]))
				continue
			}
			backups[j].ID = ids[k]
			if there[ids[k]] {
				backups[j].There = true
				bk.res.There++
			}
			bk.set(batch[j].ph, backups[j])
			changed = append(changed, batch[j].ph)
		}
		err = lib.store.put(changed...)
		lib.mu.Unlock()
		bk.res.Uploaded += len(changed)
		if err != nil {
			return err
		}
	}
	if bk.progress != nil {
		bk.progress(len(files), len(files))
	}
	return nil
}

// photosLocked returns the photos for which the given function returns
// true, the newest first, under the lock.
func (lib *Library) photosLocked(fun func(ph *Photo) bool) []*Photo {
	var res []*Photo
	for _, ph := range lib.photos {
		if fun(ph) {
			res = append(res, ph)
		}
	}
	sortByDate(res)
	return res
}

// makeAlbums makes the albums of the tags of the photos backed up, and
// the GoogleTrash album, if needed, and renames those of tags renamed.
func (bk *backup) makeAlbums(ctx context.Context) error {
	lib := bk.lib
	tags := map[string]bool{}
	trash := len(bk.state().Deleted) > 0
	lib.mu.RLock()
	for _, ph := range lib.photos {
		if !bk.in(ph) {
			continue
		}
		if bk.ours(ph) == nil {
			continue
		}
		if !bk.wants(ph) {
			trash = true
			continue
		}
		for _, t := range ph.Tags {
			tags[t] = true
		}
	}
	lib.mu.RUnlock()
	bs := bk.state()
	for _, tag := range sortedKeys(tags) {
		title := albumTitle(tag)
		a := bs.Albums[tag]
		if a != nil {
			if a.Title != title {
				if err := bk.fail(bk.lc.renameAlbum(ctx, a.ID, title)); err != nil {
					return err
				}
				bk.update(func(bs *backupState) {
					if a := bs.Albums[tag]; a != nil {
						a.Title = title
					}
				})
			}
			continue
		}
		id, err := bk.lc.createAlbum(ctx, title)
		if err != nil {
			if err := bk.fail(err); err != nil {
				return err
			}
			continue
		}
		bk.res.Albums++
		bk.albums[id] = true
		if err := bk.update(func(bs *backupState) { bs.Albums[tag] = &backupAlbum{id, title} }); err != nil {
			return err
		}
	}
	if trash && bs.Trash == nil {
		id, err := bk.lc.createAlbum(ctx, trashAlbumTitle)
		if err != nil {
			return err
		}
		bk.albums[id] = true
		return bk.update(func(bs *backupState) { bs.Trash = &backupAlbum{id, trashAlbumTitle} })
	}
	return nil
}

// sortedKeys returns the keys of the given set, sorted.
func sortedKeys(m map[string]bool) []string {
	res := make([]string, 0, len(m))
	for k := range m {
		res = append(res, k)
	}
	slices.Sort(res)
	return res
}

// albumChange is a change of an album: photos to add or remove.
type albumChange struct {
	album  string
	remove bool
	ids    []string
}

// fillAlbums puts the photos backed up into the albums of their tags, and
// those in the trash here, or deleted here, into the GoogleTrash album,
// removing them from the albums they no longer belong in.
func (bk *backup) fillAlbums(ctx context.Context) error {
	lib := bk.lib
	bs := bk.state()
	trash := ""
	if bs.Trash != nil {
		trash = bs.Trash.ID
	}
	adds := map[string][]string{}
	removes := map[string][]string{}
	diff := func(b *GoogleBackup, want []string) {
		for _, id := range want {
			if !slices.Contains(b.Albums, id) {
				adds[id] = append(adds[id], b.ID)
			}
		}
		for _, id := range b.Albums {
			if bk.albums[id] && !slices.Contains(want, id) {
				removes[id] = append(removes[id], b.ID)
			}
		}
	}
	lib.mu.Lock()
	var changed []*Photo
	for _, ph := range lib.photos {
		if !bk.in(ph) {
			continue
		}
		b := bk.ours(ph)
		if b == nil {
			continue
		}
		if n := len(b.Albums); n > 0 { // forget the albums gone there
			if b.Albums = slices.DeleteFunc(b.Albums, func(id string) bool { return !bk.albums[id] }); len(b.Albums) != n {
				changed = append(changed, ph)
			}
		}
		var want []string
		if !bk.wants(ph) {
			if trash != "" {
				want = []string{trash}
			}
		} else {
			for _, t := range ph.Tags {
				if a := bs.Albums[t]; a != nil {
					want = append(want, a.ID)
				}
			}
		}
		diff(b, want)
	}
	err := lib.store.put(changed...)
	lib.mu.Unlock()
	if err != nil {
		return err
	}
	for _, b := range bs.Deleted {
		var want []string
		if trash != "" {
			want = []string{trash}
		}
		diff(b, want)
	}
	var changes []albumChange
	for _, remove := range []bool{true, false} {
		m := adds
		if remove {
			m = removes
		}
		for _, album := range sortedKeys(keysOf(m)) {
			for c := range slices.Chunk(m[album], libraryBatch) {
				changes = append(changes, albumChange{album, remove, c})
			}
		}
	}
	for _, ch := range changes {
		err := bk.lc.addToAlbum(ctx, ch.album, ch.ids, ch.remove)
		if err != nil && !isQuota(err) && !errors.Is(err, context.Canceled) {
			// some may be gone there, as deleted there
			gone, gerr := bk.lc.gone(ctx, ch.ids)
			if gerr == nil && len(gone) > 0 {
				bk.forget(gone)
				ch.ids = slices.DeleteFunc(ch.ids, func(id string) bool { return gone[id] })
				err = nil
				if len(ch.ids) > 0 {
					err = bk.lc.addToAlbum(ctx, ch.album, ch.ids, ch.remove)
				}
			}
		}
		if err != nil {
			if err := bk.fail(err); err != nil {
				return err
			}
			continue
		}
		if err := bk.changed(ch); err != nil {
			return err
		}
	}
	return nil
}

// keysOf returns the set of the keys of the given map.
func keysOf(m map[string][]string) map[string]bool {
	res := map[string]bool{}
	for k := range m {
		res[k] = true
	}
	return res
}

// changed records the given change of an album in the backups of its
// photos.
func (bk *backup) changed(ch albumChange) error {
	lib := bk.lib
	ids := map[string]bool{}
	for _, id := range ch.ids {
		ids[id] = true
	}
	update := func(b *GoogleBackup) bool {
		if !ids[b.ID] {
			return false
		}
		if ch.remove {
			b.Albums = slices.DeleteFunc(b.Albums, func(id string) bool { return id == ch.album })
		} else if !slices.Contains(b.Albums, ch.album) {
			b.Albums = append(b.Albums, ch.album)
		}
		return true
	}
	var changed []*Photo
	lib.mu.Lock()
	for _, ph := range lib.photos {
		if b := bk.of(ph); b != nil && update(b) {
			changed = append(changed, ph)
		}
	}
	err := lib.store.put(changed...)
	lib.mu.Unlock()
	if len(changed) == len(ids) {
		return err
	}
	return errors.Join(err, bk.update(func(bs *backupState) {
		for _, b := range bs.Deleted {
			update(b)
		}
	}))
}

// setDescs sets the descriptions there of the photos whose descriptions
// changed here.
func (bk *backup) setDescs(ctx context.Context) error {
	lib := bk.lib
	type desc struct {
		ph   *Photo
		id   string
		desc string
	}
	var descs []desc
	lib.mu.RLock()
	for _, ph := range lib.photos {
		if !bk.in(ph) {
			continue
		}
		if b := bk.ours(ph); b != nil && bk.wants(ph) && ph.Doc != b.Doc {
			descs = append(descs, desc{ph, b.ID, ph.Doc})
		}
	}
	lib.mu.RUnlock()
	for _, d := range descs {
		if err := bk.lc.setDesc(ctx, d.id, d.desc); err != nil {
			if err := bk.fail(err); err != nil {
				return err
			}
			continue
		}
		lib.mu.Lock()
		var err error
		if b := bk.of(d.ph); b != nil && b.ID == d.id {
			b.Doc = d.desc
			err = lib.store.put(d.ph)
		}
		lib.mu.Unlock()
		if err != nil {
			return err
		}
	}
	return nil
}
