// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package mail

import (
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"cogentcore.org/core/base/translate"
	"cogentcore.org/core/core"
	"github.com/cogentcore/go-imap/v2"
	"github.com/cogentcore/go-imap/v2/imapclient"
)

// actionRetries are the times to wait before trying an action on messages
// again (see [App.actionOn]) when the server refuses it with a temporary
// error, as Gmail does now and then ("NO System Error (Failure)").
var actionRetries = []time.Duration{time.Second, 3 * time.Second, 10 * time.Second}

// serverAction is an action on messages on the server, for [App.actionOn].
type serverAction struct {
	// what is what it does, with a %s for the messages, as "delete %s",
	// for the error and the debug log.
	what string

	// kind is what it changes of a message, as its labels or a flag: a
	// newer action of the same kind on a message replaces an older one
	// that is not done yet, as one waiting to be tried again.
	kind string

	// do does it for the given message, with the IMAP mutex of the account
	// held, and not the lock of the window.
	do func(c *imapclient.Client, cm *CacheMessage) error

	// retry is whether it can be done again after it failed, as it does
	// not do anything twice.
	retry bool

	// succeeded and failed, if set, are called for each message that it is
	// done for, and that it could not be done for, with the lock of the
	// window. They are not called for a message with a newer action.
	succeeded, failed func(cm *CacheMessage)
}

// actionKey is the key of [App.latestActions]: a message and the
// [serverAction.kind].
type actionKey struct {
	cm   *CacheMessage
	kind string
}

// isTemporary returns whether the given error is of the server refusing a
// command that may work if tried again: a NO without a code, or with one
// that says so, and not one that says what is wrong, as no such mailbox.
func isTemporary(err error) bool {
	var ie *imap.Error
	if !errors.As(err, &ie) || ie.Type != imap.StatusResponseTypeNo {
		return false
	}
	switch ie.Code {
	case "", imap.ResponseCodeUnavailable, imap.ResponseCodeServerBug, imap.ResponseCodeInUse, imap.ResponseCodeLimit, "THROTTLED":
		return true
	}
	return false
}

// actionOn does the given action for each of the given messages of the
// given account on the server, in a goroutine with proper locking. This
// should be used for any user action that interacts with messages in IMAP.
// The messages that the server refuses it for with a temporary error are
// tried again after [actionRetries], without keeping the others, or the
// syncs, waiting; an error is shown for those that it fails for in the end.
// It also saves the messages in the cache. Any then function is called
// after all of that and the app is updated, with the lock of the window,
// with which it must be called.
func (a *App) actionOn(email string, msgs []*CacheMessage, act *serverAction, then ...func()) {
	done := func() { // with the lock of the window
		for _, f := range then {
			f()
		}
	}
	msgs = slices.DeleteFunc(slices.Clone(msgs), (*CacheMessage).isLocal) // not on the server
	if len(msgs) == 0 {
		done()
		return
	}
	if a.imapMu[email] == nil || a.imapClient[email] == nil {
		core.ErrorSnackbar(a, notConnectedError(email), "Offline")
		done()
		return
	}
	if a.latestActions == nil {
		a.latestActions = map[actionKey]*serverAction{}
	}
	for _, cm := range msgs {
		a.latestActions[actionKey{cm, act.kind}] = act
	}
	// a goroutine to prevent GUI freezing and a double mutex deadlock
	// with a combination of the renderContext mutex and the imapMu
	go func() {
		var failed []*CacheMessage
		var err, saveErr error // the last ones
		todo := msgs
		for try := 0; len(todo) > 0; try++ {
			if try > 0 {
				time.Sleep(actionRetries[try-1])
			}
			again, refused, terr, serr := a.tryAction(email, todo, act, try)
			failed = append(failed, refused...)
			if terr != nil {
				err = terr
			}
			if serr != nil {
				saveErr = serr
			}
			todo = again
			if try == len(actionRetries) {
				failed = append(failed, todo...)
				break
			}
		}
		a.AsyncLock() // also for the snackbars
		defer a.AsyncUnlock()
		failed = slices.DeleteFunc(failed, func(cm *CacheMessage) bool { return !a.isLatestAction(act, cm) })
		if len(failed) > 0 {
			if act.failed != nil {
				for _, cm := range failed {
					act.failed(cm)
				}
				if serr := a.saveMessages(email, failed...); serr != nil {
					saveErr = serr
				}
			}
			core.ErrorSnackbar(a, err, translate.Sprintf(act.what, describeMessages(failed)))
		}
		for _, cm := range msgs {
			if a.isLatestAction(act, cm) {
				delete(a.latestActions, actionKey{cm, act.kind})
			}
		}
		core.ErrorSnackbar(a, saveErr, "Error saving messages")
		a.updateMail()
		done()
	}()
}

// tryAction does the given action for each of the given messages once (see
// [App.actionOn]), returning those to try again, as the server refused it
// with a temporary error, and those that it failed for otherwise, with the
// last error, and the error of saving the messages.
func (a *App) tryAction(email string, msgs []*CacheMessage, act *serverAction, try int) (again, failed []*CacheMessage, err, saveErr error) {
	mu := a.imapMu[email]
	mu.Lock()
	defer mu.Unlock()
	a.AsyncLock() // the clients are changed with the lock of the window
	c := a.imapClient[email]
	a.AsyncUnlock()
	if c == nil { // dropped while waiting
		return nil, msgs, notConnectedError(email), nil
	}
	for _, cm := range msgs {
		a.AsyncLock()
		latest := a.isLatestAction(act, cm)
		a.AsyncUnlock()
		if !latest {
			continue
		}
		derr := act.do(c, cm)
		if derr == nil {
			if act.succeeded != nil {
				a.AsyncLock()
				if a.isLatestAction(act, cm) {
					act.succeeded(cm)
				}
				a.AsyncUnlock()
			}
			continue
		}
		err = derr
		retry := act.retry && isTemporary(derr)
		slog.Info("mail: action on a message failed", "account", email, "action", act.what, "mailbox", a.selected(email),
			"labels", fmt.Sprint(cm.Labels), "try", try+1, "retry", retry && try < len(actionRetries), "err", derr)
		if retry {
			again = append(again, cm)
		} else {
			failed = append(failed, cm)
		}
	}
	// copies, as they can be changed with the lock of the window meanwhile,
	// as by a newer action, which is not held while writing them
	saved := make([]*CacheMessage, len(msgs))
	a.AsyncLock()
	for i, cm := range msgs {
		cp := *cm
		cp.Labels = slices.Clone(cm.Labels)
		saved[i] = &cp
	}
	a.AsyncUnlock()
	return again, failed, err, a.saveMessages(email, saved...)
}

// isLatestAction returns whether the given action is the latest one of its
// kind on the given message, which it is not done for otherwise. It must be
// called with the lock of the window.
func (a *App) isLatestAction(act *serverAction, cm *CacheMessage) bool {
	return a.latestActions[actionKey{cm, act.kind}] == act
}

// notConnectedError returns the error of an action in the given account
// when it is not connected.
func notConnectedError(email string) error {
	return fmt.Errorf("%s is not connected: try again once it is", email)
}

// describeMessages returns the given messages for showing to the user: the
// subject of one, or the number of them.
func describeMessages(msgs []*CacheMessage) string {
	if len(msgs) != 1 {
		return translate.Plural(len(msgs), "%d message", "%d messages", len(msgs))
	}
	subject := []rune(msgs[0].Subject)
	if len(subject) > 60 {
		subject = append(subject[:60], '…')
	}
	return fmt.Sprintf("“%s”", string(subject))
}
