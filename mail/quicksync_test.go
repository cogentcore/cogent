// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package mail

import (
	"errors"
	"testing"
	"time"

	"cogentcore.org/core/core"

	"github.com/cogentcore/go-imap/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestQuickSync tests the quick sync of a mailbox, as of the inbox and
// with Refresh: a message just received there is in the cache after it,
// and mailboxes not on the server, as the outbox, are not synced.
func TestQuickSync(t *testing.T) {
	c := newIMAP(t)
	b, a := newTestApp(t, c)
	core.RenderImage(b, func() {
		assert.ErrorIs(t, a.quickSync(testEmail, "INBOX"), errNotConnected, "before the first sync")
		require.NoError(t, a.cacheMessages())
		assert.Equal(t, "INBOX", a.serverMailbox(testEmail, "INBOX"))
		assert.Empty(t, a.serverMailbox(testEmail, outboxLabel))

		msg := "From: you@example.com\r\nTo: " + testEmail + "\r\nSubject: Your code\r\nMessage-ID: <code@example.com>\r\n\r\n123456\r\n"
		a.imapMu[testEmail].Lock()
		cmd := c.Append("INBOX", int64(len(msg)), nil)
		_, err := cmd.Write([]byte(msg))
		require.NoError(t, err)
		require.NoError(t, cmd.Close())
		_, err = cmd.Wait()
		a.imapMu[testEmail].Unlock()
		require.NoError(t, err)
		assert.Nil(t, messageBySubject(a, "Your code"))

		require.NoError(t, a.quickSync(testEmail, "INBOX"))
		cm := messageBySubject(a, "Your code")
		require.NotNil(t, cm)
		assert.Equal(t, "INBOX", cm.Labels[0].Name)
		assert.NotContains(t, a.status.text, "syncing", "quietly")
	})
}

// TestQuickSyncGmail tests the quick sync of the inbox of an account like
// those of Gmail, whose messages are synced from All Mail: a message just
// received is in the cache, in the inbox, after it.
func TestQuickSyncGmail(t *testing.T) {
	b, a := newTestingApp(t)
	core.RenderImage(b, func() {
		require.NoError(t, a.cacheMessages())
		email := a.currentEmail
		require.True(t, a.gmail[email])
		assert.Equal(t, a.specialUse[email][imap.MailboxAttrAll], a.serverMailbox(email, "INBOX"))
		assert.Equal(t, a.trash[email], a.serverMailbox(email, a.trash[email]))
		inbox := func() int {
			a.AsyncLock()
			defer a.AsyncUnlock()
			n := 0
			for _, cm := range a.cache[email] {
				for _, l := range cm.Labels {
					if l.Name == "INBOX" {
						n++
					}
				}
			}
			return n
		}
		n := inbox()
		require.NoError(t, a.ReceiveTestMessage())
		require.NoError(t, a.quickSync(email, "INBOX"))
		assert.Equal(t, n+1, inbox())
	})
}

// TestQuickSyncConcurrent tests quick syncs of the inbox along with the
// regular sync, as [App.quickSyncLoop] runs them (run with -race).
func TestQuickSyncConcurrent(t *testing.T) {
	b, a := newTestingApp(t)
	core.RenderImage(b, func() {
		require.NoError(t, a.cacheMessages())
		email := a.currentEmail
		done := make(chan struct{})
		go func() {
			defer close(done)
			for range 5 {
				assert.NoError(t, a.ReceiveTestMessage())
				assert.NoError(t, a.quickSync(email, "INBOX"))
			}
		}()
		// the inboxes of all of the accounts, while the regular syncs sync
		// the other ones, each with only the IMAP mutex of its account (as
		// the selected mailboxes of all of them were in one map without a
		// mutex of its own: a fatal concurrent map write)
		others := make(chan struct{})
		go func() {
			defer close(others)
			for range 10 {
				for _, e := range Settings.Emails() {
					if err := a.quickSync(e, "INBOX"); err != nil && !errors.Is(err, errNotConnected) {
						assert.NoError(t, err)
					}
				}
			}
		}()
		for range 3 {
			require.NoError(t, a.cacheMessages())
		}
		<-done
		<-others
		require.NoError(t, a.cacheMessages())
	})
}

// TestSyncUnchanged tests that a sync of a mailbox in which nothing
// changed on the server, with CONDSTORE, reports no change, so that the
// app is not counted and updated again, and that it reports one once a
// message is received, and once one of its messages is flagged.
func TestSyncUnchanged(t *testing.T) {
	b, a := newTestingApp(t)
	core.RenderImage(b, func() {
		require.NoError(t, a.cacheMessages())
		email := a.currentEmail
		require.True(t, a.condStore[email], "the test server has CONDSTORE")
		all := a.specialUse[email][imap.MailboxAttrAll]
		changed, err := a.syncMailbox(email, all, true)
		require.NoError(t, err)
		assert.False(t, changed, "nothing changed since the sync")

		require.NoError(t, a.ReceiveTestMessage())
		changed, err = a.syncMailbox(email, all, true)
		require.NoError(t, err)
		assert.True(t, changed, "a message received")
		changed, err = a.syncMailbox(email, all, true)
		require.NoError(t, err)
		assert.False(t, changed)

		a.AsyncLock()
		var cm *CacheMessage
		for _, m := range a.cache[email] {
			if !m.isLocal() && !m.isStarred() && len(m.Labels) > 0 {
				cm = m
				break
			}
		}
		require.NotNil(t, cm)
		a.readMessage, a.readSingle = cm, true
		a.Star()
		a.AsyncUnlock()
		// once the server has it (the flag is set here first)
		require.Eventually(t, func() bool {
			changed, err := a.syncMailbox(email, all, true)
			return err == nil && changed
		}, 5*time.Second, 50*time.Millisecond, "a message flagged")
		changed, err = a.syncMailbox(email, all, true)
		require.NoError(t, err)
		assert.False(t, changed, "nothing since")
	})
}

// TestSyncRest tests that the rest of the messages are downloaded and
// checked after a sync that did a limited number of them, without syncing
// the mailboxes again, and that it stops when a sync is asked for or due.
func TestSyncRest(t *testing.T) {
	oldBodies, oldChecks := bodiesPerSync, indexChecksPerSync
	defer func() { bodiesPerSync, indexChecksPerSync = oldBodies, oldChecks }()
	b, a := newTestingApp(t)
	core.RenderImage(b, func() {
		email := a.currentEmail
		missing := func() int {
			n := 0
			for _, cm := range a.cache[email] {
				if cm.Filename == "" {
					n++
				}
			}
			return n
		}
		bodiesPerSync, indexChecksPerSync = 5, 7
		a.syncMore = false
		require.NoError(t, a.cacheMessages())
		require.True(t, a.syncMore, "more to download")
		n := missing()
		require.Positive(t, n)

		require.NoError(t, a.syncRest(time.Now()))
		assert.True(t, a.syncMore, "the next sync is due")
		a.SyncNow()
		require.NoError(t, a.syncRest(time.Now().Add(time.Minute)))
		assert.True(t, a.syncMore, "a sync was asked for")
		assert.Equal(t, n, missing())
		assert.Len(t, a.syncNow, 1, "still asked for")
		<-a.syncNow

		// a new message is not received, as the mailboxes are not synced
		all := a.specialUse[email][imap.MailboxAttrAll]
		require.NoError(t, a.ReceiveTestMessage())
		for len(a.syncNow) > 0 { // (it asks for a sync)
			<-a.syncNow
		}
		bodiesPerSync, indexChecksPerSync = 50, 50
		cached := len(a.cache[email])
		require.NoError(t, a.syncRest(time.Now().Add(time.Minute)))
		assert.False(t, a.syncMore, "all done")
		assert.Zero(t, missing(), "all downloaded")
		assert.Len(t, a.indexChecked[email], cached, "all checked")
		assert.Len(t, a.cache[email], cached)
		changed, err := a.syncMailbox(email, all, true)
		require.NoError(t, err)
		assert.True(t, changed, "received by the next sync")
	})
}
