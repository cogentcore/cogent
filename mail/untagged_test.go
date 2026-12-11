// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package mail

import (
	"slices"
	"strconv"
	"testing"
	"time"

	"cogentcore.org/core/core"
	"cogentcore.org/core/events"
	"cogentcore.org/core/icons"
	"cogentcore.org/core/tree"
	"github.com/cogentcore/go-imap/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestUntagged tests the Untagged mailbox of a Gmail account: the messages
// of All Mail without labels, as those archived, and those whose only label
// is deleted, which are otherwise not shown, and filing one out of it.
func TestUntagged(t *testing.T) {
	b, a := newTestingApp(t)
	you := Settings.Accounts[0].Email
	message := func(subject string) []byte {
		return []byte("From: zed@example.com\r\nTo: " + you + "\r\nSubject: " + subject + "\r\nContent-Type: text/plain\r\n\r\nHi.\r\n")
	}
	subjects := func() []string {
		var res []string
		for _, cm := range a.listCache {
			res = append(res, cm.Subject)
			for _, r := range cm.replies {
				res = append(res, r.Subject)
			}
		}
		return res
	}
	var all string
	core.RenderImage(b, func() {
		syncAll(t, a)
		a.AsyncLock()
		all = a.specialUse[you][imap.MailboxAttrAll]
		a.AsyncUnlock()
		require.NotEmpty(t, all)
		require.NoError(t, a.testServer.CreateMailbox(you, "Old"))
		require.NoError(t, a.testServer.Append(you, []string{all}, message("Archived"), []imap.Flag{imap.FlagSeen}, time.Now()))
		require.NoError(t, a.testServer.Append(you, []string{"Old"}, message("Only in Old"), nil, time.Now()))
		syncAll(t, a)
	}, core.Locked(b, func() {
		assert.Contains(t, a.mailboxLabels(you), untaggedLabel)
		assert.True(t, a.isSpecial(you, untaggedLabel), "not deletable")
		assert.False(t, a.isUserMailbox(you, untaggedLabel))
		a.showMailbox(you, untaggedLabel)
		assert.Contains(t, subjects(), "Archived")
		assert.NotContains(t, subjects(), "Only in Old", "in a label")
		for _, cm := range a.listCache {
			assert.False(t, slices.ContainsFunc(cm.Labels, func(l Label) bool { return l.Name == "INBOX" }), "not in the inbox: %s", cm.Subject)
		}
		a.DeleteMailbox(you, "Old")
	}), func() {
		require.Eventually(t, func() bool {
			a.AsyncLock()
			defer a.AsyncUnlock()
			return !slices.Contains(a.labels[you], "Old")
		}, 5*time.Second, 10*time.Millisecond, "deleted")
		syncAll(t, a)
	}, core.Locked(b, func() {
		a.Update()
		assert.Contains(t, subjects(), "Only in Old", "shown, not lost")
		assert.Equal(t, 1, a.unread[you][untaggedLabel], "its unread count")
		assert.GreaterOrEqual(t, a.totalMessages[you][untaggedLabel], 2)
		// filed out of it, into a label
		var cm *CacheMessage
		for _, m := range a.listCache {
			if m.Subject == "Only in Old" {
				cm = m
			}
		}
		require.NotNil(t, cm)
		a.fileTo(you, []*CacheMessage{cm}, untaggedLabel, "Family")
		assert.NotContains(t, subjects(), "Only in Old", "out of it right away")
	}))
}

// TestUntaggedNotSent tests that a message sent, in Sent, is not in
// Untagged, as it is shown in Sent.
func TestUntaggedNotSent(t *testing.T) {
	b, a := newTestingApp(t)
	you := Settings.Accounts[0].Email
	core.RenderImage(b, func() {
		syncAll(t, a)
		a.AsyncLock()
		sent := a.specialUse[you][imap.MailboxAttrSent]
		a.AsyncUnlock()
		require.NotEmpty(t, sent)
		msg := "From: " + you + "\r\nTo: zed@example.com\r\nSubject: Sent by me\r\nContent-Type: text/plain\r\n\r\nHi.\r\n"
		require.NoError(t, a.testServer.Append(you, []string{sent}, []byte(msg), []imap.Flag{imap.FlagSeen}, time.Now()))
		syncAll(t, a)
	}, core.Locked(b, func() {
		a.showMailbox(you, untaggedLabel)
		for _, cm := range a.listCache {
			assert.NotEqual(t, "Sent by me", cm.Subject, "in Sent")
		}
	}))
}

// TestUnreadOnly tests the filter of the list of messages that shows only
// the unread ones: the message being read stays shown once read, until
// another one is, and all are shown again without it.
func TestUnreadOnly(t *testing.T) {
	b, a := newTestingApp(t)
	you := Settings.Accounts[0].Email
	views := Settings.ListViews
	t.Cleanup(func() { Settings.ListViews = views })
	unread := func(cm *CacheMessage) bool { return !slices.Contains(cm.Flags, imap.FlagSeen) }
	var all int
	var first *CacheMessage
	core.RenderImage(b, func() { syncAll(t, a) }, core.Locked(b, func() {
		Settings.ListViews.SetFlag(false, ViewConversations)
		a.showMailbox(you, "INBOX")
		a.Update()
		all = len(a.listCache)
		a.UnreadOnly(true)
		require.NotEmpty(t, a.listCache, "unread messages")
		require.Less(t, len(a.listCache), all, "only those")
		for _, cm := range a.listCache {
			if cm != a.readMessage {
				assert.True(t, unread(cm), cm.Subject)
			}
		}
		// reading one: it stays until another one is read
		for i := 0; a.rowAt(i) != nil; i++ {
			if unread(a.rowAt(i).message) {
				first = a.rowAt(i).message
				a.list.SelectIndexEvent(i, events.SelectOne)
				break
			}
		}
		require.NotNil(t, first)
		a.Update()
		assert.Contains(t, a.listCache, first, "being read")
	}), func() {
		require.Eventually(t, func() bool {
			a.AsyncLock()
			defer a.AsyncUnlock()
			return !unread(first)
		}, 5*time.Second, 10*time.Millisecond, "read")
	}, core.Locked(b, func() {
		for i := 0; a.rowAt(i) != nil; i++ {
			if m := a.rowAt(i).message; m != first && unread(m) {
				a.list.SelectIndexEvent(i, events.SelectOne)
				break
			}
		}
		a.Update()
		assert.NotContains(t, a.listCache, first, "gone once another is read")
		a.UnreadOnly(false)
		assert.Len(t, a.listCache, all, "all again")
	}), core.Locked(b, func() {
		// the button, before the refresh button
		var filter *core.Button
		for w := range a.listPanel.AllWidgets() {
			if bt, ok := w.(*core.Button); ok && bt.Icon == icons.FilterList {
				filter = bt
			}
		}
		require.NotNil(t, filter)
		filter.Send(events.Click)
		assert.True(t, a.unreadOnly)
		filter.Send(events.Click)
		assert.False(t, a.unreadOnly)
	}))
}

// TestTrashedNotElsewhere tests that a trashed message is only shown in the
// Trash: not in the conversations of other mailboxes, where a conversation
// left with one message is shown as that message on its own, nor in the
// mailbox of a label it keeps, nor in its counts.
func TestTrashedNotElsewhere(t *testing.T) {
	b, a := newTestingApp(t)
	you := Settings.Accounts[0].Email
	var trash string
	find := func(subject string) (*CacheMessage, *messageRow) {
		for _, cm := range a.listCache {
			if cm.Subject == subject {
				return cm, a.messageRows[cm]
			}
		}
		return nil, nil
	}
	core.RenderImage(b, func() {
		syncAll(t, a)
		require.NoError(t, a.testServer.CreateMailbox(you, "Work"))
		first := "From: zed@example.com\r\nTo: " + you + "\r\nSubject: Plans\r\nDate: " + time.Now().Add(-time.Hour).Format(time.RFC1123Z) + "\r\nMessage-ID: <plans@example.com>\r\nContent-Type: text/plain\r\n\r\nHi.\r\n"
		reply := "From: zed@example.com\r\nTo: " + you + "\r\nSubject: Re: Plans\r\nDate: " + time.Now().Format(time.RFC1123Z) + "\r\nMessage-ID: <plans2@example.com>\r\nIn-Reply-To: <plans@example.com>\r\nReferences: <plans@example.com>\r\nContent-Type: text/plain\r\n\r\nMore.\r\n"
		require.NoError(t, a.testServer.Append(you, []string{"INBOX"}, []byte(first), nil, time.Now().Add(-time.Minute)))
		require.NoError(t, a.testServer.Append(you, []string{"INBOX"}, []byte(reply), nil, time.Now()))
		syncAll(t, a)
	}, core.Locked(b, func() {
		trash = a.trash[you]
		require.NotEmpty(t, trash)
		a.showMailbox(you, "INBOX")
		cm, mr := find("Plans")
		require.NotNil(t, cm, "in the inbox")
		require.Len(t, cm.replies, 1, "a conversation")
		assert.True(t, mr == nil || a.conversationRows[cm] != nil, "a conversation row")
		// trashed, keeping a label, as in Gmail
		a.setLabelsOn(you, cm.replies, func(*CacheMessage) []string { return []string{trash, "Work"} })
	}), func() {
		require.Eventually(t, func() bool {
			a.AsyncLock()
			defer a.AsyncUnlock()
			return len(a.pendingLabels) == 0
		}, 5*time.Second, 10*time.Millisecond, "trashed")
		syncAll(t, a)
	}, core.Locked(b, func() {
		a.showMailbox(you, "INBOX")
		cm, mr := find("Plans")
		require.NotNil(t, cm, "in the inbox")
		assert.Empty(t, cm.replies, "without the trashed reply")
		require.NotNil(t, mr, "a message row")
		assert.False(t, mr.conversation, "on its own, not a conversation")
		assert.Nil(t, a.conversationRows[cm], "not a conversation row")

		a.showMailbox(you, "Work")
		cm, _ = find("Re: Plans")
		assert.Nil(t, cm, "not in a label it keeps")
		assert.Zero(t, a.unread[you]["Work"], "not in its unread count")
		assert.Zero(t, a.totalMessages[you]["Work"], "not in its count")

		a.showMailbox(you, trash)
		found := false
		for _, cm := range a.listCache {
			for _, m := range append([]*CacheMessage{cm}, cm.replies...) {
				if m.Subject == "Re: Plans" {
					found = true
				}
			}
		}
		assert.True(t, found, "in the Trash")
		assert.GreaterOrEqual(t, a.unread[you][trash], 1, "in the unread count of the Trash")
	}))
}

// TestDraftsOnlyInDrafts tests that a draft is only shown in the Drafts,
// like a trashed message: not in the conversation in the inbox of the
// message that it replies to, as it was, nor in a search of the account.
func TestDraftsOnlyInDrafts(t *testing.T) {
	b, a := newTestingApp(t)
	you := Settings.Accounts[0].Email
	find := func(subject string) *CacheMessage {
		for _, cm := range a.listCache {
			for _, m := range append([]*CacheMessage{cm}, cm.replies...) {
				if m.Subject == subject {
					return cm
				}
			}
		}
		return nil
	}
	core.RenderImage(b, func() {
		syncAll(t, a)
		drafts := a.draftsLabel(you)
		first := "From: zed@example.com\r\nTo: " + you + "\r\nSubject: Qualia\r\nDate: " + time.Now().Add(-time.Hour).Format(time.RFC1123Z) + "\r\nMessage-ID: <qualia@example.com>\r\nContent-Type: text/plain\r\n\r\nHi.\r\n"
		draft := "From: " + you + "\r\nTo: zed@example.com\r\nSubject: Re: Qualia\r\nDate: " + time.Now().Format(time.RFC1123Z) + "\r\nMessage-ID: <qualia2@example.com>\r\nIn-Reply-To: <qualia@example.com>\r\nReferences: <qualia@example.com>\r\nContent-Type: text/plain\r\n\r\nA draft.\r\n"
		require.NoError(t, a.testServer.Append(you, []string{"INBOX"}, []byte(first), nil, time.Now().Add(-time.Minute)))
		require.NoError(t, a.testServer.Append(you, []string{drafts}, []byte(draft), nil, time.Now()))
		syncAll(t, a)
	}, core.Locked(b, func() {
		drafts := a.draftsLabel(you)
		a.showMailbox(you, "INBOX")
		cm := find("Qualia")
		require.NotNil(t, cm, "in the inbox")
		assert.Empty(t, cm.replies, "without the draft")
		assert.Nil(t, find("Re: Qualia"), "the draft is not in the inbox")

		a.showMailbox(you, drafts)
		assert.NotNil(t, find("Re: Qualia"), "in the Drafts")

		a.showMailbox(you, "INBOX")
		Settings.SearchScope = ScopeAccount
		defer func() { Settings.SearchScope = ScopeMailbox }()
		a.SearchMessages(`subject:qualia`)
		assert.Nil(t, find("Re: Qualia"), "not found in the account")
		a.SearchMessages(`subject:qualia in:drafts`)
		assert.NotNil(t, find("Re: Qualia"), "found in the Drafts")
	}))
}

// TestDockBadge tests that the badge of the app's icon in the dock is the
// number of unread messages in the inboxes of all of the accounts.
func TestDockBadge(t *testing.T) {
	b, a := newTestingApp(t)
	inboxUnread := func() (int, []*CacheMessage, string) {
		n := 0
		var you []*CacheMessage
		email := Settings.Accounts[0].Email
		for em, mp := range a.cache {
			for _, cm := range mp {
				if !slices.Contains(cm.Flags, imap.FlagSeen) && slices.ContainsFunc(cm.Labels, func(l Label) bool { return l.Name == "INBOX" }) {
					n++
					if em == email {
						you = append(you, cm)
					}
				}
			}
		}
		return n, you, email
	}
	core.RenderImage(b, func() {
		syncAll(t, a)
	}, core.Locked(b, func() {
		a.countUnread()
		n, you, email := inboxUnread()
		require.Greater(t, n, 0, "unread messages in the inboxes")
		assert.Equal(t, strconv.Itoa(n), a.badge, "their number")
		require.NotEmpty(t, you)
		a.setFlagOn(email, you, imap.FlagSeen, true)
		a.countUnread()
		n, _, _ = inboxUnread()
		if n == 0 {
			assert.Empty(t, a.badge, "no badge without unread messages")
		} else {
			assert.Equal(t, strconv.Itoa(n), a.badge, "fewer once read")
		}
	}))
}

// TestMissingFetched tests that messages missing from the cache, as those
// lost by an earlier sync, are fetched again by the next sync, although they
// are before the UIDNEXT of the mailbox at the last sync.
func TestMissingFetched(t *testing.T) {
	b, a := newTestingApp(t)
	you := Settings.Accounts[0].Email
	var lost []string
	var before int
	core.RenderImage(b, func() {
		syncAll(t, a)
		a.AsyncLock()
		before = len(a.cache[you])
		for k := range a.cache[you] {
			lost = append(lost, k)
			delete(a.cache[you], k)
			if len(lost) == 3 {
				break
			}
		}
		a.AsyncUnlock()
		require.Len(t, lost, 3)
		require.NoError(t, a.stores[you].remove(lost...))
		syncAll(t, a)
	}, core.Locked(b, func() {
		for _, k := range lost {
			assert.NotNil(t, a.cache[you][k], "fetched again: %s", k)
		}
		assert.Len(t, a.cache[you], before, "all of them")
	}))
}

// TestUndelete tests that Delete undeletes the messages in the Trash: its
// button is Undelete there, and the messages are moved into the inbox,
// keeping their other labels, and are not in the Trash anymore.
func TestUndelete(t *testing.T) {
	b, a := newTestingApp(t)
	you := Settings.Accounts[0].Email
	var trash string
	var cm *CacheMessage
	find := func() *CacheMessage {
		for _, m := range a.cache[you] {
			if m.Subject == "Undelete me" {
				return m
			}
		}
		return nil
	}
	hasLabel := func(cm *CacheMessage, name string) bool {
		return slices.ContainsFunc(cm.Labels, func(l Label) bool { return l.Name == name })
	}
	var tb *core.Toolbar // the buttons of the toolbar of the app
	deleteButton := func() *core.FuncButton {
		if tb == nil {
			tb = core.NewToolbar(b)
			tb.Maker(func(p *tree.Plan) { a.messageButtons(p, true) })
		}
		tb.Update()
		var res *core.FuncButton
		for w := range tb.AllWidgets() {
			if fb, ok := w.(*core.FuncButton); ok && fb.Name == "Delete" {
				res = fb
			}
		}
		return res
	}
	selectRow := func(cm *CacheMessage) {
		for i := 0; a.rowAt(i) != nil; i++ {
			if a.rowAt(i).message == cm {
				a.list.SelectIndexEvent(i, events.SelectOne)
				return
			}
		}
		t.Fatalf("no row of %q", cm.Subject)
	}
	waitPending := func() {
		require.Eventually(t, func() bool {
			a.AsyncLock()
			defer a.AsyncUnlock()
			return len(a.pendingLabels) == 0
		}, 5*time.Second, 10*time.Millisecond, "done on the server")
		syncAll(t, a)
	}
	core.RenderImage(b, func() {
		syncAll(t, a)
		require.NoError(t, a.testServer.CreateMailbox(you, "Work"))
		msg := "From: zed@example.com\r\nTo: " + you + "\r\nSubject: Undelete me\r\nMessage-ID: <undelete@example.com>\r\nContent-Type: text/plain\r\n\r\nHi.\r\n"
		require.NoError(t, a.testServer.Append(you, []string{"INBOX"}, []byte(msg), nil, time.Now()))
		syncAll(t, a)
	}, core.Locked(b, func() {
		trash = a.trash[you]
		cm = find()
		require.NotNil(t, cm)
		a.setLabelsOn(you, []*CacheMessage{cm}, func(*CacheMessage) []string { return []string{"INBOX", "Work"} })
	}), waitPending, core.Locked(b, func() {
		cm = find()
		require.True(t, hasLabel(cm, "Work"), "labeled")
		a.setLabelsOn(you, []*CacheMessage{cm}, func(*CacheMessage) []string { return []string{trash} }) // as Delete
	}), waitPending, core.Locked(b, func() {
		cm = find()
		require.NotNil(t, cm)
		require.True(t, a.isTrashed(you, cm), "trashed")
		// Gmail keeps the labels of a trashed message (in its X-GM-LABELS),
		// which the test server does not
		if !hasLabel(cm, "Work") {
			cm.Labels = append(cm.Labels, Label{Name: "Work"})
		}
		a.showMailbox(you, trash)
		a.Update()
		require.Contains(t, a.listCache, cm, "in the Trash")
		selectRow(cm)
		a.Update()
		bt := deleteButton()
		require.NotNil(t, bt)
		assert.Equal(t, "Undelete", bt.Text, "in the Trash")
		a.Delete()
	}), waitPending, core.Locked(b, func() {
		cm = find()
		require.NotNil(t, cm)
		assert.False(t, a.isTrashed(you, cm), "out of the Trash")
		assert.True(t, hasLabel(cm, "INBOX"), "in the inbox")
		assert.True(t, hasLabel(cm, "Work"), "keeping its label")
		a.showMailbox(you, "INBOX")
		a.Update()
		assert.Contains(t, a.listCache, cm, "shown in the inbox")
		selectRow(cm)
		a.Update()
		assert.Equal(t, "Delete", deleteButton().Text, "outside of the Trash")
	}))
}
