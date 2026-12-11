// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package mail

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"cogentcore.org/cogent/mail/contacts"
	"cogentcore.org/core/base/fileinfo"
	"cogentcore.org/core/base/fileinfo/mimedata"
	"cogentcore.org/core/core"
	"cogentcore.org/core/events"
	"cogentcore.org/core/events/key"
	"cogentcore.org/core/keymap"
	"cogentcore.org/core/styles/states"
	"cogentcore.org/core/text/textcore"
	gomail "github.com/emersion/go-message/mail"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestComposeTabAndSender tests the compose window: Tab goes from To to the
// Subject, skipping Cc, Bcc, Attachments, and From, which is a chooser of
// the accounts, last.
func TestComposeTabAndSender(t *testing.T) {
	b, a := newTestApp(t, nil)
	Settings.Accounts = gmailAccounts(testEmail, "other@example.com")
	var cb *core.Body
	core.RenderImage(b, core.Locked(b, func() {
		a.composeMessage = &SendMessage{To: []*gomail.Address{{}}}
		cb = a.compose("Compose")
	}), core.Locked(b, func() {
		core.Locked(cb, func() {
			var fields []string
			var to, subject core.Widget
			var from *core.Chooser
			for w := range cb.AllWidgets() {
				name := w.AsTree().Name
				if strings.HasPrefix(name, "value-") {
					fields = append(fields, strings.Split(name, "-")[1])
				}
				switch {
				case strings.HasPrefix(name, "value-To-"):
					for cw := range w.AsWidget().AllWidgets() {
						if _, ok := cw.(*AddressTextField); ok && to == nil {
							to = cw
						}
					}
				case strings.HasPrefix(name, "value-Subject-"):
					subject = w
				case strings.HasPrefix(name, "value-From-"):
					from, _ = w.(*core.Chooser)
				}
			}
			assert.Equal(t, []string{"From", "Signature"}, fields[len(fields)-2:], "last, side by side")
			require.NotNil(t, from, "a chooser")
			assert.Len(t, from.Items, 2, "of the accounts")
			require.NotNil(t, to)
			require.NotNil(t, subject)
			to.AsWidget().SetFocus()
			cb.Events().FocusNextFrom(to)
			assert.True(t, subject.AsWidget().StateIs(states.Focused), "from To to the Subject")
			cb.Scene.Close()
		})()
	}))
}

// TestComposeAddRecipient tests that clicking the + button of the To
// field, or the InsertAfter key in an address field, adds an address field,
// which is focused, to type the address.
func TestComposeAddRecipient(t *testing.T) {
	b, a := newTestApp(t, nil)
	var cb *core.Body
	var to *core.InlineList
	core.RenderImage(b, core.Locked(b, func() {
		a.composeMessage = &SendMessage{To: []*gomail.Address{{Address: "a@example.com"}}}
		cb = a.compose("Compose")
	}), core.Locked(b, func() {
		core.Locked(cb, func() {
			for w := range cb.AllWidgets() {
				if il, ok := w.(*core.InlineList); ok && strings.HasPrefix(w.AsTree().Name, "value-To-") {
					to = il
				}
			}
			require.NotNil(t, to)
			to.ChildByName("add-button").(*core.Button).Send(events.Click)
		})()
	}))
	focused := func(idx, n int) bool { // the address field of the element
		cb.AsyncLock()
		defer cb.AsyncUnlock()
		w, _ := to.ChildByName("value-" + strconv.Itoa(idx)).(core.Widget)
		if w == nil || len(a.composeMessage.To) != n {
			return false
		}
		for cw := range w.AsWidget().AllWidgets() {
			if _, ok := cw.(*AddressTextField); ok {
				return cw.AsWidget().StateIs(states.Focused)
			}
		}
		return false
	}
	require.Eventually(t, func() bool { return focused(1, 2) }, 5*time.Second, 10*time.Millisecond, "the new address field is focused")

	// InsertAfter (Control+O) in it adds another after it, focused
	rn, code, mods, err := keymap.InsertAfter.Chord().Decode()
	require.NoError(t, err)
	cb.Scene.RenderWindow().SystemWindow.Events().KeyChord(rn, code, mods)
	require.Eventually(t, func() bool { return focused(2, 3) }, 5*time.Second, 10*time.Millisecond, "the address field added by the key is focused")
	core.Locked(cb, func() { cb.Scene.Close() })()
}

// TestSwitchSender tests changing the sender of a message being written,
// which changes its signature and its automatic Bcc.
func TestSwitchSender(t *testing.T) {
	old := *Settings
	t.Cleanup(func() { *Settings = old })
	Settings.Signatures = []Signature{{Name: "Work", Text: "Dr. Me\n"}, {Name: "Home", Text: "- Me\n"}}
	Settings.DefaultSignatures = map[string]SignatureName{"work@x.test": "Work", "home@x.test": "Home"}
	Settings.AutoBCC = true
	b := core.NewBody()
	ed := textcore.NewEditor(b)
	sm := &SendMessage{Sender: MessageSender{From: "work@x.test", Signature: "Work"}, Bcc: []*gomail.Address{{Address: "work@x.test"}}}
	sm.body = "Hello\n\n" + signatureText("work@x.test") + "\n> quoted\n"
	ed.Lines.SetString(sm.body)
	switchSender(sm, ed, "work@x.test", "home@x.test")
	assert.Contains(t, sm.body, "- Me")
	assert.NotContains(t, sm.body, "Dr. Me", "the old signature replaced")
	assert.Contains(t, sm.body, "> quoted")
	assert.Equal(t, sm.body, ed.Lines.String(), "in the editor")
	assert.Equal(t, "home@x.test", sm.Bcc[0].Address, "the Bcc to the sender")
	assert.Equal(t, SignatureName("Home"), sm.Sender.Signature, "the default one of the account")

	// choosing another signature
	switchSignature(sm, ed, "Home", "Work")
	assert.Contains(t, sm.body, "Dr. Me")
	assert.NotContains(t, sm.body, "- Me")
	switchSignature(sm, ed, "Work", "")
	assert.NotContains(t, sm.body, "Dr. Me", "none")
	assert.Contains(t, sm.body, "> quoted")
}

// TestSenderName tests the names of the senders of messages: in the
// chooser of the account, and in the From of the messages sent: that of the
// contact with its address, or else the name in the messages sent from it.
func TestSenderName(t *testing.T) {
	b, a := newTestApp(t, newIMAP(t))
	core.RenderImage(b, func() {
		require.NoError(t, a.cacheMessages())
	}, core.Locked(b, func() {
		assert.Equal(t, "Me", a.senderName(testEmail), "in the messages sent from it")
		ch := SenderAccount("").Widget().(*core.Chooser)
		require.Len(t, ch.Items, 1)
		assert.Equal(t, "Me &lt;me@example.com&gt;", ch.Items[0].Text, "in the chooser, escaped as markup, which would drop <address> as a tag")

		sm := &SendMessage{Sender: MessageSender{From: SenderAccount(testEmail)}, To: []*gomail.Address{{Address: "zed@example.com"}}, Subject: "Hi"}
		require.NoError(t, a.saveDraft(sm))
		msg, err := buildMessage(sm.draft, false)
		require.NoError(t, err)
		assert.Regexp(t, `From: "?Me"? <me@example.com>`, string(msg), "in the message")

		// a contact with the address: authoritative
		cs := a.contactsStore()
		require.NotNil(t, cs)
		c := cs.New()
		c.Name = "Dr. Me"
		c.Emails = []contacts.Labeled{{Value: "ME@example.com"}}
		require.NoError(t, cs.Save(c))
		assert.Equal(t, "Dr. Me", a.senderName(testEmail), "the name of the contact")
		assert.False(t, a.isMe("me@work.test"))

		// My card: the name from any address, all of whose addresses are mine
		mine := cs.New()
		mine.Name = "Randy"
		mine.Emails = []contacts.Labeled{{Value: "me@work.test"}}
		require.NoError(t, cs.Save(mine))
		cs.SetMyCard(mine)
		t.Cleanup(func() { cs.SetMyCard(nil) })
		assert.Equal(t, "Randy", a.senderName(testEmail), "the name of my card")
		assert.True(t, a.isMe("Me@Work.test"), "an address of my card")
		assert.True(t, a.isMe(testEmail), "an account")
		assert.False(t, a.isMe("zed@example.com"))

		// not a recipient of a reply to all
		sm = &SendMessage{Sender: MessageSender{From: SenderAccount(testEmail)},
			replyAll: &replyAll{to: []*gomail.Address{{Address: "me@work.test"}, {Address: "zed@example.com"}}}}
		sm.addReplyAll()
		require.Len(t, sm.To, 1)
		assert.Equal(t, "zed@example.com", sm.To[0].Address)
	}))
}

// TestMessagesOnly tests that the Drafts, Sent, and Trash show each of
// their messages on its own, not their conversations.
func TestMessagesOnly(t *testing.T) {
	b, a := newTestApp(t, newIMAP(t))
	core.RenderImage(b, func() {
		require.NoError(t, a.cacheMessages())
	}, core.Locked(b, func() {
		assert.False(t, a.flatList(), "conversations by default")
		for _, l := range []string{"[Gmail]/Drafts", "[Gmail]/Sent Mail", "[Gmail]/Trash", "Drafts", outboxLabel} {
			assert.True(t, messagesOnly(l), l)
		}
		assert.False(t, messagesOnly("INBOX"))
		hello := messageBySubject(a, "Hello")
		hello.Labels = append(hello.Labels, Label{Name: "[Gmail]/Trash"}) // of a conversation
		a.showMailbox(testEmail, "[Gmail]/Trash")
		assert.True(t, a.flatList())
		require.NotEmpty(t, a.listRows)
		for _, mr := range a.listRows {
			assert.False(t, mr.conversation, "each message on its own")
			assert.True(t, a.hasLabel(mr.message), "only those in the mailbox")
		}
	}))
}

// TestSignatureDash tests that a line of the signature that would be a
// list of one item in markdown, as "- Randy", is plain text in the HTML of
// the message, while the lists of the message itself are still lists.
func TestSignatureDash(t *testing.T) {
	old := Settings.Signatures
	t.Cleanup(func() { Settings.Signatures = old })
	Settings.Signatures = []Signature{{Name: "Short", Text: "- Randy\n"}, {Name: "Long", Text: "Randy\n- a\n- b\n"}}
	html := func(sig SignatureName, body string) string {
		d := &draft{Signature: sig, Body: body, Date: time.Now(),
			From: []*gomail.Address{{Address: testEmail}}, To: []*gomail.Address{{Address: "a@example.com"}}}
		msg, err := buildMessage(d, false)
		require.NoError(t, err)
		return string(msg)
	}
	sig := signatureNamed("Short")
	msg := html("Short", "Items:\n\n- one\n- two\n\n"+sig)
	assert.Contains(t, msg, "<li>one</li>", "the lists of the message")
	assert.NotContains(t, msg, "<li>Randy</li>")
	assert.Contains(t, msg, "<p>- Randy</p>", "the signature as written")
	assert.Contains(t, msg, "\r\n- Randy", "the plain text as written")
	msg = html("Long", "Hi\n\n"+signatureNamed("Long"))
	assert.Contains(t, msg, "<li>a</li>", "a list of more than one item in a signature")
	all := func(text string) string { return escapeLoneItems(text, 0, 1000) }
	assert.Equal(t, "Randy  \n\\- x  \nHi", all("Randy  \n- x  \nHi"))
	assert.Equal(t, "  \\* x", all("  * x"))
	assert.Equal(t, "-- \nMe", all("-- \nMe"), "the delimiter is not an item")
	assert.Equal(t, "Thanks,\\\n\\- Randy\\\nastera.org", all("Thanks,\n- Randy\nastera.org"), "on a line of its own")
	assert.Equal(t, "Thanks,\n- Randy", escapeLoneItems("Thanks,\n- Randy", 0, 1), "only in the lines given")

	// on a line of its own after the text before it, in the signature or not
	Settings.Signatures = append(Settings.Signatures, Signature{Name: "Thanks", Text: "Thanks,\n- Randy\n"})
	for _, c := range []struct {
		sig  SignatureName
		body string
	}{
		{"Thanks", "**Hi**\n\n" + signatureNamed("Thanks")}, // formatted, so in HTML
		{"Short", "**Hi**\n\nThanks,\n" + sig},
	} {
		msg = html(c.sig, c.body)
		assert.Contains(t, msg, "Thanks,<br>\r\n- Randy", "on a line of its own: %s", c.sig)
		assert.NotContains(t, msg, "Thanks, - Randy")
	}

	// without formatting, only as plain text, as written, with quotes
	for _, body := range []string{"Hi\n\nThanks,\n" + sig, "Hi\n\n> On Monday, Al wrote:\n>\n> Hello\n> > there"} {
		msg = html("Short", body)
		assert.NotContains(t, msg, "text/html", body)
		assert.Contains(t, msg, "Content-Type: text/plain; charset=utf-8", body)
		assert.Contains(t, msg, strings.ReplaceAll(body, "\n", "\r\n"), body)
	}
	for _, body := range []string{"Hi *there*", "Hi\n\n# Title", "a \\* b", "[link](https://x.org)", "Hi `code`"} {
		assert.Contains(t, html("Short", body), "text/html", "formatted: %s", body)
	}
}

// TestComposeQuoteButtons tests the buttons for quoting the text of a
// message being written, which are at the end of the line of the sender,
// after its signature, and quote the line of the cursor.
func TestComposeQuoteButtons(t *testing.T) {
	b, a := newTestApp(t, nil)
	Settings.Accounts = gmailAccounts(testEmail)
	var cb *core.Body
	core.RenderImage(b, core.Locked(b, func() {
		a.composeMessage = &SendMessage{To: []*gomail.Address{{}}, body: "Hello"}
		cb = a.compose("Compose")
	}), core.Locked(b, func() {
		core.Locked(cb, func() {
			var sender core.Widget
			var ed *textcore.Editor
			for w := range cb.AllWidgets() {
				if strings.HasPrefix(w.AsTree().Name, "value-Sender-") {
					sender = w
				}
				if e, ok := w.(*textcore.Editor); ok {
					ed = e
				}
			}
			require.NotNil(t, sender, "the line of the sender")
			require.NotNil(t, ed)
			var names []string
			for _, c := range sender.AsTree().Children {
				names = append(names, c.AsTree().Name)
			}
			require.GreaterOrEqual(t, len(names), 2)
			assert.Equal(t, []string{"increase-quote", "decrease-quote"}, names[len(names)-2:], "at the end, after the signature: %v", names)
			assert.Contains(t, strings.Join(names, " "), "value-Signature", "on the same line")
			sg := sender.AsWidget().Geom
			assert.LessOrEqual(t, sg.Pos.Total.X+sg.Size.Actual.Total.X, cb.Scene.Geom.Size.Actual.Total.X, "fits in the window")
			inc := sender.AsTree().ChildByName("increase-quote").(*core.Button)
			dec := sender.AsTree().ChildByName("decrease-quote").(*core.Button)

			inc.Send(events.Click)
			assert.True(t, strings.HasPrefix(ed.Lines.String(), "> Hello"), ed.Lines.String())
			dec.Send(events.Click)
			assert.True(t, strings.HasPrefix(ed.Lines.String(), "Hello"), ed.Lines.String())
			cb.Scene.Close()
		})()
	}))
}

// TestPasteAttachments tests that pasting an image (as a screenshot) or
// files (as copied in the Finder) in the editor of a message, with the key
// or the context menu, attaches them,
// each image as a PNG file of a name of its own, and that text is pasted
// as text.
func TestPasteAttachments(t *testing.T) {
	b, a := newTestApp(t, nil)
	Settings.Accounts = gmailAccounts(testEmail)
	file := filepath.Join(t.TempDir(), "notes.txt")
	require.NoError(t, os.WriteFile(file, []byte("notes"), 0o600))
	png := []byte("\x89PNG\r\n\x1a\nnot really")
	var cb *core.Body
	core.RenderImage(b, core.Locked(b, func() {
		a.composeMessage = &SendMessage{To: []*gomail.Address{{}}}
		cb = a.compose("Compose")
	}), core.Locked(b, func() {
		core.Locked(cb, func() {
			var ed *textcore.Editor
			for w := range cb.AllWidgets() {
				if e, ok := w.(*textcore.Editor); ok {
					ed = e
				}
			}
			require.NotNil(t, ed)
			sm := a.composeMessage
			paste := func() {
				ed.HandleEvent(events.NewKey(events.KeyChord, 0, key.CodeV, key.Meta))
			}
			clip := ed.Clipboard()
			clip.Write(mimedata.NewMime("image/png", png))
			paste()
			clip.Write(mimedata.NewMime("image/png", png))
			paste()
			require.Len(t, sm.Attachments, 2, "the images")
			assert.Equal(t, "image.png", filepath.Base(string(sm.Attachments[0])))
			assert.Equal(t, "image-2.png", filepath.Base(string(sm.Attachments[1])), "a name of its own")
			assert.True(t, a.isForwarded(sm.Attachments[0]), "removed with the message")
			data, err := os.ReadFile(string(sm.Attachments[0]))
			require.NoError(t, err)
			assert.Equal(t, png, data)

			clip.Write(mimedata.NewMime(fileinfo.TextURIList, []byte("file://"+file+"\r\n")))
			paste()
			require.Len(t, sm.Attachments, 3, "the file")
			assert.Equal(t, file, string(sm.Attachments[2]), "as it is")

			clip.Clear()
			assert.False(t, ed.PasteAvailable(clip), "nothing to paste")
			clip.Write(mimedata.NewMime("image/png", png))
			assert.True(t, ed.PasteAvailable(clip), "an image, which enables Paste in the menu")
			ed.Paste() // as the Paste of its context menu does
			require.Len(t, sm.Attachments, 4, "from the menu")
			assert.Equal(t, "image-3.png", filepath.Base(string(sm.Attachments[3])))

			clip.Write(mimedata.NewText("hello"))
			paste()
			assert.Len(t, sm.Attachments, 4, "not text")
			assert.Contains(t, ed.Lines.String(), "hello", "pasted as text")
			cb.Scene.Close()
		})()
	}))
}
