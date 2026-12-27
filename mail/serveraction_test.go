// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package mail

import (
	"errors"
	"slices"
	"testing"
	"time"

	"cogentcore.org/core/core"
	"github.com/cogentcore/go-imap/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestActionRetry tests that the actions on messages that the server
// refuses with a temporary error, as Gmail does now and then, are tried
// again, that the other messages are still done, that a newer action
// replaces one waiting to be tried again, and that the messages are as on
// the server again if it keeps failing.
func TestActionRetry(t *testing.T) {
	b, a := newTestingApp(t)
	old := actionRetries
	t.Cleanup(func() { actionRetries = old })
	fast := []time.Duration{20 * time.Millisecond, 20 * time.Millisecond, 20 * time.Millisecond}
	actionRetries = fast
	you := Settings.Accounts[0].Email
	core.RenderImage(b, func() {
		a.syncMore = false
		require.NoError(t, a.cacheMessages())
		other, err := a.dialIMAP(you)
		require.NoError(t, err)
		defer other.Close()

		// the messages in the inbox that are not read, and their UIDs
		const all, trash = "[Gmail]/All Mail", "[Gmail]/Trash"
		var msgs []*CacheMessage
		a.AsyncLock()
		for _, cm := range a.cache[you] {
			if view, ok := viewLabel(cm); ok && view.Name == all && slices.Contains(labelNames(cm), "INBOX") {
				setFlag(cm, imap.FlagSeen, true)
				msgs = append(msgs, cm)
			}
		}
		a.AsyncUnlock()
		require.GreaterOrEqual(t, len(msgs), 3)
		msgs = msgs[:3]
		serverSeen := func(cm *CacheMessage) bool {
			_, err := other.Select(all, nil).Wait()
			require.NoError(t, err)
			view, _ := viewLabel(cm)
			data, err := other.Fetch(view.UIDSet(), &imap.FetchOptions{Flags: true}).Collect()
			require.NoError(t, err)
			require.Len(t, data, 1)
			return slices.Contains(data[0].Flags, imap.FlagSeen)
		}
		wait := func() {
			t.Helper()
			require.Eventually(t, func() bool {
				a.AsyncLock()
				defer a.AsyncUnlock()
				return len(a.latestActions) == 0
			}, 10*time.Second, 5*time.Millisecond)
		}
		seen := func(on bool, msgs ...*CacheMessage) {
			a.AsyncLock()
			defer a.AsyncUnlock()
			a.setFlagOn(you, msgs, imap.FlagSeen, on)
		}
		isSeen := func(cm *CacheMessage) bool {
			a.AsyncLock()
			defer a.AsyncUnlock()
			return slices.Contains(cm.Flags, imap.FlagSeen)
		}

		// all unread to start with, here and on the server
		seen(false, msgs...)
		wait()
		for _, cm := range msgs {
			require.False(t, serverSeen(cm))
		}

		// refused twice, of 3 messages: tried again
		a.testServer.FailNext("STORE", 2)
		seen(true, msgs...)
		wait()
		assert.Zero(t, a.testServer.FailsLeft("STORE"))
		for _, cm := range msgs {
			assert.True(t, isSeen(cm))
			assert.True(t, serverSeen(cm))
		}

		// it keeps failing for the first message, tried on its own
		a.testServer.FailNext("STORE", 1+len(actionRetries))
		seen(false, msgs[0])
		assert.False(t, isSeen(msgs[0]), "right away")
		wait()
		assert.Zero(t, a.testServer.FailsLeft("STORE"))
		assert.True(t, isSeen(msgs[0]), "as on the server again")
		assert.True(t, serverSeen(msgs[0]))

		// a newer action replaces the one waiting
		actionRetries = []time.Duration{300 * time.Millisecond}
		a.testServer.FailNext("STORE", 1)
		seen(false, msgs[0])
		require.Eventually(t, func() bool { return a.testServer.FailsLeft("STORE") == 0 }, 5*time.Second, time.Millisecond)
		seen(true, msgs[0])
		time.Sleep(600 * time.Millisecond)
		wait()
		assert.True(t, isSeen(msgs[0]))
		assert.True(t, serverSeen(msgs[0]))
		actionRetries = fast

		// deleted, with the selecting and the moving refused
		del := func(msgs ...*CacheMessage) {
			a.AsyncLock()
			defer a.AsyncUnlock()
			a.setLabelsOn(you, msgs, func(*CacheMessage) []string { return []string{trash} })
		}
		a.setSelected(you, "")
		a.testServer.FailNext("SELECT", 1)
		a.testServer.FailNext("MOVE", 2)
		del(msgs[0], msgs[1])
		wait()
		a.AsyncLock()
		assert.Equal(t, []string{trash}, labelNames(msgs[0]))
		assert.Equal(t, []string{trash}, labelNames(msgs[1]))
		assert.Empty(t, a.pendingLabels)
		a.AsyncUnlock()

		// and back in the inbox if it keeps failing
		a.testServer.FailNext("MOVE", 1+len(actionRetries))
		del(msgs[2])
		wait()
		a.AsyncLock()
		assert.Contains(t, labelNames(msgs[2]), "INBOX")
		assert.Empty(t, a.pendingLabels)
		a.AsyncUnlock()

		// out of the Trash, with its other label, refused after the move
		a.testServer.FailNext("STORE", 1)
		a.AsyncLock()
		a.setLabelsOn(you, msgs[:1], func(*CacheMessage) []string { return []string{"INBOX", "Work"} })
		a.AsyncUnlock()
		wait()
		assert.Zero(t, a.testServer.FailsLeft("STORE"))
		a.syncMore = false
		require.NoError(t, a.cacheMessages())
		a.AsyncLock()
		assert.ElementsMatch(t, []string{all, "INBOX", "Work"}, labelNames(msgs[0]))
		a.AsyncUnlock()
	})
}

func TestIsTemporary(t *testing.T) {
	no := func(code imap.ResponseCode) error {
		return &imap.Error{Type: imap.StatusResponseTypeNo, Code: code, Text: "System Error (Failure)"}
	}
	assert.True(t, isTemporary(no("")))
	assert.True(t, isTemporary(no(imap.ResponseCodeUnavailable)))
	assert.False(t, isTemporary(no(imap.ResponseCodeTryCreate)))
	assert.False(t, isTemporary(no(imap.ResponseCodeNonExistent)))
	assert.False(t, isTemporary(&imap.Error{Type: imap.StatusResponseTypeBad}))
	assert.False(t, isTemporary(errors.New("use of closed network connection")))
}
