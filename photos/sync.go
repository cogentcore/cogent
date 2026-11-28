// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package photos

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"cogentcore.org/core/base/auth"
	"cogentcore.org/core/core"
	"golang.org/x/oauth2"
)

// googleTokenFile returns the name of the saved OAuth token of the given
// Google account, in the system keychain (see [auth.SaveToken]).
func googleTokenFile(email string) string {
	if email == "" {
		return ""
	}
	return filepath.Join(core.TheApp.AppDataDir(), "auth", email, "google-token.json")
}

// googleScopes are the OAuth scopes of Google Photos used: picking photos
// to download, and backing up photos.
var googleScopes = []string{pickerScope, libraryAppendScope, libraryEditScope, libraryReadScope}

// googleClient signs in to the Google account of the settings, or to one
// chosen in the browser if there is none, returning a client of the
// Picker API of Google Photos.
func googleClient(ctx context.Context) (*pickerClient, error) {
	hc, err := googleHTTP(ctx)
	if err != nil {
		return nil, err
	}
	return &pickerClient{http: hc}, nil
}

// googleHTTP signs in to the Google account of the settings, or to one
// chosen in the browser if there is none, which is then that of the
// settings, returning an HTTP client that adds its OAuth token to its
// requests, for the APIs of Google Photos.
func googleHTTP(ctx context.Context) (*http.Client, error) {
	hc, user, err := googleSignIn(ctx, Settings.GoogleAccount)
	if err != nil {
		return nil, err
	}
	if user != "" && user != Settings.GoogleAccount {
		Settings.GoogleAccount = user
	}
	return hc, nil
}

// googleSignIn signs in to the given Google account, or to one chosen in
// the browser if "", returning an HTTP client that adds its OAuth token to
// its requests, for the APIs of Google Photos, and the account.
func googleSignIn(ctx context.Context, acct string) (*http.Client, string, error) {
	useBuiltinCredentials()
	ac := &auth.AuthConfig{Ctx: ctx, TokenFile: googleTokenFile, Scopes: googleScopes}
	if acct == "" {
		ac.SelectAccount = true
	} else {
		ac.Accounts = []string{acct}
		ac.LoginHint = acct
	}
	ts, user, err := auth.GoogleTokenSource(ac)
	if err != nil {
		return nil, "", err
	}
	email := ""
	if user != nil {
		email = user.Email
	}
	return oauth2.NewClient(ctx, ts), email, nil
}

// SyncGoogle adds photos from Google Photos, as those from a phone
// that syncs with it: they are picked in Google Photos in the browser,
// newest first, and then downloaded, except for those already here.
// Google does not let apps read all of the photos, nor give them the
// locations of photos (since March 2025).
func (a *App) SyncGoogle() { //types:add
	if a.lib == nil || a.syncCancel != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.syncCancel = cancel
	a.updateToolbar()
	go func() {
		a.busy.Lock()
		defer a.busy.Unlock()
		res, err := a.syncGoogle(ctx)
		cancel()
		a.AsyncLock()
		defer a.AsyncUnlock()
		a.syncCancel = nil
		a.statusText = ""
		if errors.Is(err, context.Canceled) {
			err = nil
		}
		core.ErrorSnackbar(a, err, "Error syncing with Google Photos")
		if res != nil {
			core.MessageSnackbar(a, res.String())
			if len(res.Added) > 0 && a.shown != allKey {
				a.shown = allKey // where they are, at the top
				a.main.SetPhotos(nil)
			}
		}
		saveSettings(a)
		a.refresh()
	}()
}

// syncGoogle does [App.SyncGoogle], in its own goroutine.
func (a *App) syncGoogle(ctx context.Context) (*GoogleResult, error) {
	a.setStatus("Signing in to Google Photos…")
	pc, err := googleClient(ctx)
	if err != nil {
		return nil, err
	}
	ps, err := pc.createSession(ctx)
	if err != nil {
		return nil, err
	}
	defer pc.deleteSession(context.Background(), ps.ID)
	pick := "Pick the photos in Google Photos in your browser, then press Done."
	if last := Settings.GoogleSynced; !last.IsZero() {
		pick = "Pick the photos since the last sync, " + last.Format("Jan 2, 2006") + ", in Google Photos in your browser, then press Done."
	}
	a.setStatus(pick)
	u := ps.PickerURI
	if !strings.HasSuffix(u, "/autoclose") {
		u = strings.TrimSuffix(u, "/") + "/autoclose" // closes the tab when done
	}
	core.TheApp.OpenURL(u)
	picked, err := pc.waitPicked(ctx, ps)
	if err != nil || !picked {
		return nil, err
	}
	a.setStatus("Getting the photos picked…")
	items, err := pc.listItems(ctx, ps.ID)
	if err != nil {
		return nil, err
	}
	res, err := a.lib.addGoogle(ctx, pc, items, a.progress("Downloading"))
	if err == nil || len(res.Added) > 0 {
		Settings.GoogleSynced = time.Now()
	}
	return res, err
}

// CancelSync stops syncing with Google Photos, or backing up to it.
func (a *App) CancelSync() { //types:add
	if a.syncCancel != nil {
		a.syncCancel()
	}
}

// Backup backs up the photos to Google Photos, with an album for each
// tag, which can be shared there: it uploads the photos not backed up
// yet, and those changed since, as when rotated, except for those that
// came from Google Photos, and updates the albums of their tags. Photos
// in the trash here, or deleted, and the old versions of those changed,
// are put in the GoogleTrash album there, to be deleted there by hand, as
// apps cannot delete photos in Google Photos. Google allows about 9,000
// photos a day to be backed up: backing up again goes on from where it
// stopped.
func (a *App) Backup() { //types:add
	a.backup(nil)
}

// BackupSelected backs up only the selected photos to Google Photos, as
// [App.Backup] does all of them, as for trying it with a few: the
// others are left as they are.
func (a *App) BackupSelected() { //types:add
	sel := map[*Photo]bool{}
	for _, ph := range a.grid.SelectedPhotos() {
		sel[ph] = true
	}
	if len(sel) == 0 {
		return
	}
	a.backup(func(ph *Photo) bool { return sel[ph] })
}

// backup does [App.Backup] of the photos for which only returns true, or
// all of them if nil.
func (a *App) backup(only func(ph *Photo) bool) {
	if a.lib == nil || a.syncCancel != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.syncCancel = cancel
	a.updateToolbar()
	go func() {
		a.busy.Lock()
		defer a.busy.Unlock()
		res, err := a.backUp(ctx, only)
		cancel()
		a.AsyncLock()
		defer a.AsyncUnlock()
		a.syncCancel = nil
		a.statusText = ""
		if errors.Is(err, context.Canceled) {
			err = nil
		}
		core.ErrorSnackbar(a, err, "Error backing up to Google Photos")
		if len(res) > 0 {
			core.MessageSnackbar(a, strings.Join(res, ". "))
		}
		saveSettings(a)
		a.refresh()
	}()
}

// backupAccounts returns the accounts to back up to: those of the
// settings, or else the GoogleAccount, for all of the photos ("" to choose
// it when signing in).
func backupAccounts() []BackupAccount {
	if len(Settings.BackupAccounts) > 0 {
		return Settings.BackupAccounts
	}
	return []BackupAccount{{Account: Settings.GoogleAccount}}
}

// backUp does [App.Backup], in its own goroutine, backing up to each of
// the accounts in turn, signing in to each, those for which only returns
// true, or all of them if nil.
func (a *App) backUp(ctx context.Context, only func(ph *Photo) bool) ([]string, error) {
	accts := backupAccounts()
	var msgs []string
	for i, ba := range accts {
		if ba.Account == "" && len(accts) > 1 {
			return msgs, fmt.Errorf("backup account %d has no email address, in the settings", i+1)
		}
		if only != nil && !slices.ContainsFunc(a.lib.Photos(only), ba.Has) {
			continue // none of them for this account
		}
		a.setStatus("Signing in to Google Photos " + ba.Account + "…")
		hc, user, err := googleSignIn(ctx, ba.Account)
		if err != nil {
			return msgs, err
		}
		if ba.Account == "" { // all to the account chosen
			ba.Account = user
			Settings.GoogleAccount = user
		} else if !strings.EqualFold(user, ba.Account) {
			return msgs, fmt.Errorf("signed in to %s instead of %s: back up again, and choose %s", user, ba.Account, ba.Account)
		}
		a.setStatus("Backing up to " + ba.Account + "…")
		res, err := a.lib.backupGoogleOnly(ctx, &libraryClient{http: hc}, ba.Account, ba.Has, only, a.progress("Backing up to "+ba.Account))
		if res != nil {
			msg := res.String()
			if len(accts) > 1 {
				msg = ba.Account + ": " + msg
			}
			msgs = append(msgs, msg)
		}
		if err != nil {
			return msgs, err
		}
	}
	if only != nil && len(msgs) == 0 {
		msgs = append(msgs, "None of the selected photos are in the dates of the backup accounts")
	}
	if len(accts) > 1 && only == nil {
		n := len(a.lib.Photos(func(ph *Photo) bool {
			return ph.inAll() && !slices.ContainsFunc(accts, func(ba BackupAccount) bool { return ba.Has(ph) })
		}))
		if n > 0 {
			msgs = append(msgs, fmt.Sprintf("%d photos are in the dates of none of the accounts", n))
		}
	}
	return msgs, nil
}
