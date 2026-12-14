// Copyright (c) 2024, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package mail

import (
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"cogentcore.org/core/core"
	"cogentcore.org/core/events"
	"github.com/cogentcore/go-imap/v2"
	"github.com/cogentcore/go-imap/v2/imapclient"
	"github.com/emersion/go-message/mail"
)

// readMessages returns the messages that the actions on messages apply
// to: those of all of the selected rows of the list if there are more than
// one (see [rowMessages]), or else [App.readMessage], with the other
// messages of its conversation unless [App.readSingle].
func (a *App) readMessages() []*CacheMessage {
	if len(a.selectedRows) > 1 { // all of the messages of the selected rows
		var res []*CacheMessage
		for _, mr := range a.selectedRows {
			for _, cm := range rowMessages(mr) {
				if !slices.Contains(res, cm) {
					res = append(res, cm)
				}
			}
		}
		return res
	}
	if a.readMessage == nil {
		return nil
	}
	if a.readSingle {
		return []*CacheMessage{a.readMessage}
	}
	return append([]*CacheMessage{a.readMessage}, a.readMessage.replies...)
}

// action executes the given function for each of the messages being read
// ([App.readMessages]) in a goroutine with proper locking. This should be
// used for any user action that interacts with messages in IMAP. It also
// automatically saves the cache after the action is completed. Any then
// function is called after the app is updated, with the lock of the window.
func (a *App) action(f func(c *imapclient.Client, cm *CacheMessage) error, then ...func()) {
	a.byAccount(a.readMessages(), func(email string, msgs []*CacheMessage, then ...func()) {
		a.actionOn(email, msgs, f, then...)
	}, then...)
}

// actionOn is [App.action] for the given messages of the given account.
func (a *App) actionOn(email string, msgs []*CacheMessage, f func(c *imapclient.Client, cm *CacheMessage) error, then ...func()) {
	// Use a goroutine to prevent GUI freezing and a double mutex deadlock
	// with a combination of the renderContext mutex and the imapMu.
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
	notConnected := fmt.Errorf("%s is not connected: try again once it is", email)
	mu := a.imapMu[email]
	if mu == nil || a.imapClient[email] == nil {
		core.ErrorSnackbar(a, notConnected, "Offline")
		done()
		return
	}
	go func() {
		mu.Lock()
		a.AsyncLock() // the clients are changed with the lock of the window
		c := a.imapClient[email]
		a.AsyncUnlock()
		if c == nil { // dropped while waiting
			mu.Unlock()
			a.AsyncLock()
			core.ErrorSnackbar(a, notConnected, "Offline")
			done()
			a.AsyncUnlock()
			return
		}
		var err error
		for _, cm := range msgs {
			if err = f(c, cm); err != nil {
				break
			}
		}
		serr := a.saveMessages(email, msgs...)
		mu.Unlock()
		a.AsyncLock() // also for the snackbars
		core.ErrorSnackbar(a, err, "Error performing action")
		core.ErrorSnackbar(a, serr, "Error saving messages")
		a.updateMail()
		for _, f := range then {
			f()
		}
		a.AsyncUnlock()
	}()
}

// tableLabel is used for displaying labels in a table
// for user selection.
type tableLabel struct {
	name  string // the true underlying name
	On    bool   `display:"checkbox"`
	Label string `edit:"-"` // the friendly label name
}

// Label opens a dialog for changing the labels (mailboxes) of the current message.
func (a *App) Label() { //types:add
	d := core.NewBody("Label")
	labels := make([]tableLabel, len(a.readMessage.Labels))
	for i, label := range a.readMessage.Labels {
		labels[i] = tableLabel{name: label.Name, On: label.Name != "INBOX", Label: friendlyLabelName(label.Name)}
	}
	var tb *core.Table
	ch := core.NewChooser(d).SetEditable(true).SetAllowNew(true)
	for _, label := range a.labels[a.currentEmail] {
		ch.Items = append(ch.Items, core.ChooserItem{Value: label, Text: a.mailboxName(a.currentEmail, label)})
	}
	ch.OnChange(func(e events.Event) {
		labels = append(labels, tableLabel{name: ch.CurrentItem.Value.(string), On: true, Label: ch.CurrentItem.Text})
		tb.Update()
	})
	ch.OnFinal(events.Change, func(e events.Event) {
		if ch.CurrentItem.Text == "" {
			return
		}
		ch.CurrentItem = core.ChooserItem{}
		ch.SetCurrentValue("")
	})
	tb = core.NewTable(d).SetSlice(&labels)
	d.AddBottomBar(func(bar *core.Frame) {
		d.AddCancel(bar)
		d.AddOK(bar).SetText("Save").OnClick(func(e events.Event) {
			newLabels := []string{}
			for _, label := range labels {
				if label.On {
					newLabels = append(newLabels, label.name)
				}
			}
			if len(newLabels) == 0 {
				core.ErrorSnackbar(a, fmt.Errorf("specify at least one label"))
				return
			}
			a.label(newLabels)
		})
	})
	d.RunDialog(a)
}

// label changes the labels of the current message to the given labels.
// newLabels are the labels we want to end up with, in contrast to the
// old labels we started with, which are a.readMessage.Labels. For a
// conversation, the labels added and removed are added to and removed
// from each of its messages, which keep their other labels (as Sent).
func (a *App) label(newLabels []string) {
	var old []string
	for _, l := range a.readMessage.Labels {
		old = append(old, l.Name)
	}
	a.setLabels(func(cm *CacheMessage) []string {
		var res []string
		for _, l := range cm.Labels {
			if slices.Contains(newLabels, l.Name) || !slices.Contains(old, l.Name) {
				res = append(res, l.Name)
			}
		}
		for _, nl := range newLabels {
			if !slices.Contains(res, nl) {
				res = append(res, nl)
			}
		}
		return res
	})
}

// setLabels changes the labels of each of the messages being read
// to those that the given function returns for it. Any then function
// is called after, as for [App.action].
func (a *App) setLabels(labelsFor func(cm *CacheMessage) []string, then ...func()) {
	a.byAccount(a.readMessages(), func(email string, msgs []*CacheMessage, then ...func()) {
		a.setLabelsOn(email, msgs, labelsFor, then...)
	}, then...)
}

// setLabelsOn is [App.setLabels] for the given messages of the given account.
// The messages are shown with their new labels right away (see
// [App.pendingLabels]), as out of the mailbox being shown when they are
// filed out of it, and the then functions are called then, while the
// server changes them, which takes a while; if that fails, they are
// shown with their labels again.
func (a *App) setLabelsOn(email string, msgs []*CacheMessage, labelsFor func(cm *CacheMessage) []string, then ...func()) {
	targets := map[*CacheMessage][]string{}
	for _, cm := range msgs {
		targets[cm] = labelsFor(cm)
	}
	a.setPending(targets)
	a.updateMail()
	for _, f := range then {
		f()
	}
	a.actionOn(email, msgs, func(c *imapclient.Client, cm *CacheMessage) error {
		newLabels := targets[cm]
		if len(cm.Labels) == 0 {
			return nil
		}
		if a.gmail[email] {
			return a.setGmailLabels(c, email, cm, newLabels)
		}
		// resultantLabels are the labels we apply to cm.Labels after
		// the process is over.
		resultantLabels := slices.Clone(cm.Labels)
		// We copy the message from its first label to all of the new labels.
		src := cm.Labels[0]
		for _, newLabel := range newLabels {
			if slices.ContainsFunc(cm.Labels, func(label Label) bool {
				return label.Name == newLabel
			}) {
				continue // Already have this label.
			}
			if err := a.selectMailbox(c, email, src.Name); err != nil {
				return err
			}
			cd, err := c.Copy(src.UIDSet(), newLabel).Wait()
			if err != nil {
				return err
			}
			// Add this new label to the cache.
			resultantLabels = append(resultantLabels, Label{newLabel, cd.DestUIDs[0].Start})
		}
		// We remove the message from each old label.
		for _, label := range cm.Labels {
			if slices.Contains(newLabels, label.Name) {
				continue // Still have this label.
			}
			if err := a.selectMailbox(c, email, label.Name); err != nil {
				return err
			}
			err := c.Store(label.UIDSet(), &imap.StoreFlags{
				Op:     imap.StoreFlagsAdd,
				Silent: true,
				Flags:  []imap.Flag{imap.FlagDeleted},
			}, nil).Close()
			if err != nil {
				return err
			}
			err = c.UIDExpunge(label.UIDSet()).Close()
			if err != nil {
				return err
			}
			resultantLabels = slices.DeleteFunc(resultantLabels, func(l Label) bool {
				return l == label
			})
		}
		// Save resultantLabels to the cache, with the lock of the window,
		// as it shows the labels.
		a.AsyncLock()
		cm.Labels = resultantLabels
		a.AsyncUnlock()
		return nil
	}, func() { a.clearPending(targets) })
}

// setPending sets the labels that the given messages are shown with,
// while the server changes them (see [App.pendingLabels]).
func (a *App) setPending(targets map[*CacheMessage][]string) {
	if a.pendingLabels == nil {
		a.pendingLabels = map[*CacheMessage][]string{}
	}
	for cm, labels := range targets {
		a.pendingLabels[cm] = labels
	}
}

// clearPending stops showing the given messages with their pending labels,
// once the server has changed them (or failed to), updating the app.
// It must be called with the lock of the window.
func (a *App) clearPending(targets map[*CacheMessage][]string) {
	for cm := range targets {
		delete(a.pendingLabels, cm)
	}
	a.updateMail()
}

// Delete moves the current message to the trash, or undeletes it if it is
// in the trash (see [App.undelete]), as all of the messages being read are
// in the Trash.
func (a *App) Delete() { //types:add
	if slices.ContainsFunc(a.readMessages(), (*CacheMessage).isLocal) {
		a.DiscardDraft() // the local ones, not on the server
		if !slices.ContainsFunc(a.readMessages(), func(cm *CacheMessage) bool { return !cm.isLocal() }) {
			return
		}
	}
	msgs := slices.DeleteFunc(a.readMessages(), (*CacheMessage).isLocal)
	// what it applies to, in the debug log: a message on its own, or a
	// conversation, as one selected after another was deleted
	slog.Debug("mail: delete", "messages", len(msgs), "single", a.readSingle, "rows", len(a.selectedRows),
		"conversation", a.readMessage != nil && len(a.readMessage.replies) > 0 && !a.readSingle)
	if a.allTrashed(msgs) {
		a.undelete(msgs)
		return
	}
	for _, cm := range msgs {
		if email := a.accountOf(cm); a.trash[email] == "" {
			core.ErrorSnackbar(a, fmt.Errorf("no trash mailbox for %s", email))
			return
		}
	}
	a.byAccount(msgs, func(email string, msgs []*CacheMessage, then ...func()) {
		trash := a.trash[email]
		a.setLabelsOn(email, msgs, func(cm *CacheMessage) []string { return []string{trash} }, then...)
	}, a.selectNext())
}

// allTrashed returns whether the given messages, of any account, are all in
// the Trash, and there are some.
func (a *App) allTrashed(msgs []*CacheMessage) bool {
	return len(msgs) > 0 && !slices.ContainsFunc(msgs, func(cm *CacheMessage) bool {
		return !a.isTrashed(a.accountOf(cm), cm)
	})
}

// readingTrashed returns whether the messages being read, on the server,
// are all in the Trash, so that [App.Delete] undeletes them.
func (a *App) readingTrashed() bool {
	return a.allTrashed(slices.DeleteFunc(a.readMessages(), (*CacheMessage).isLocal))
}

// undelete moves the given messages out of the Trash, into the inbox of
// their account, keeping their other labels (as on Gmail, where a trashed
// message keeps them). The next message is selected.
func (a *App) undelete(msgs []*CacheMessage) {
	a.byAccount(msgs, func(email string, msgs []*CacheMessage, then ...func()) {
		trash, all := a.trash[email], a.specialUse[email][imap.MailboxAttrAll]
		a.setLabelsOn(email, msgs, func(cm *CacheMessage) []string {
			var res []string
			for _, l := range cm.Labels {
				if l.Name != trash && l.Name != all && l.Name != "INBOX" && !slices.Contains(res, l.Name) {
					res = append(res, l.Name)
				}
			}
			return append([]string{"INBOX"}, res...)
		}, then...)
	}, a.selectNext())
}

// Reply opens a dialog to reply to the current message.
func (a *App) Reply() { //types:add
	a.replyMessage(a.readMessage, false)
}

// ReplyAll opens a dialog to reply to all people involved in the current message.
func (a *App) ReplyAll() { //types:add
	a.replyMessage(a.readMessage, true)
}

// Forward opens a dialog to forward the current message to others.
func (a *App) Forward() { //types:add
	a.forwardMessage(a.readMessage)
}

// replyMessage opens a dialog to reply to the given message, from its
// account, as from a window of messages (see [App.openMessageWindow]):
// to its sender, or to all of the people involved in it if all.
func (a *App) replyMessage(cm *CacheMessage, all bool) {
	defer a.inAccountOf(cm)()
	a.composeMessage = &SendMessage{}
	title := "Reply"
	if all {
		title = "Reply all"
		a.composeMessage.To = append(IMAPToMailAddresses(cm.From), IMAPToMailAddresses(cm.To)...)
		a.composeMessage.Cc = slices.DeleteFunc(IMAPToMailAddresses(cm.Cc), func(ma *mail.Address) bool {
			return a.isMe(ma.Address)
		})
	} else {
		a.composeMessage.To = IMAPToMailAddresses(cm.From)
		// If we sent the original message, reply to the original receiver instead of ourself.
		if len(a.composeMessage.To) == 0 || a.isMe(a.composeMessage.To[0].Address) {
			a.composeMessage.To = IMAPToMailAddresses(cm.To)
		}
	}
	a.replyTo(cm, title, false)
	a.compose(title)
}

// forwardMessage opens a dialog to forward the given message to others,
// from its account, as from a window of messages.
func (a *App) forwardMessage(cm *CacheMessage) {
	defer a.inAccountOf(cm)()
	a.composeMessage = &SendMessage{}
	a.composeMessage.To = []*mail.Address{{}}
	a.replyTo(cm, "Forward", true)
	a.compose("Forward")
}

// inAccountOf makes the account of the given message the current one, as
// for replying to it from it, returning the function that makes the
// current one current again.
func (a *App) inAccountOf(cm *CacheMessage) func() {
	old := a.currentEmail
	a.currentEmail = a.accountOf(cm)
	return func() { a.currentEmail = old }
}

// replyTo sets [App.composeMessage], whose recipients are set, to a reply
// to the given message, or a forward of it, with its subject, references,
// and quoted text.
func (a *App) replyTo(cm *CacheMessage, title string, forward bool) {
	// If we have more than one receiver, then we should not be one of them
	// (any of the addresses of the user).
	if len(a.composeMessage.To) > 1 {
		a.composeMessage.To = slices.DeleteFunc(a.composeMessage.To, func(ma *mail.Address) bool {
			return a.isMe(ma.Address)
		})
		// If all of the receivers were us, then we should reply to ourself.
		if len(a.composeMessage.To) == 0 {
			a.composeMessage.To = []*mail.Address{{Address: a.currentEmail}}
		}
	}
	a.composeMessage.Subject = cm.Subject
	prefix := "Re: "
	if forward {
		prefix = "Fwd: "
	}
	if !strings.HasPrefix(a.composeMessage.Subject, prefix) {
		a.composeMessage.Subject = prefix + a.composeMessage.Subject
	}
	// parsed now, for its plain text and references, as it can be replied to before it
	// is shown, as from the list
	htmls, images, _, err := parseMessage(cm)
	if err != nil {
		htmls = nil
	}
	a.composeMessage.original = cm
	if forward { // with its attachments, which a reply has only if wanted
		core.ErrorSnackbar(a, a.includeAttachments(a.composeMessage, true), "Error including attachments")
	}
	a.composeMessage.inReplyTo = cm.MessageID
	a.composeMessage.references = append(slices.Clone(cm.parsed.references), cm.MessageID)
	from := ""
	if len(cm.From) > 0 {
		from = IMAPToMailAddresses(cm.From)[0].String()
	}
	date := cm.Date.Format("Mon, Jan 2, 2006 at 3:04 PM")
	var header []string // the lines before the quoted text
	if forward {
		to := make([]string, len(cm.To))
		for i, addr := range IMAPToMailAddresses(cm.To) {
			to[i] = addr.String()
		}
		header = []string{"Begin forwarded message:", "", "From: " + from, "Subject: " + cm.Subject,
			"Date: " + date, "To: " + strings.Join(to, ", ")}
	} else {
		header = []string{"On " + date + ", " + from + " wrote:"}
	}
	// the quote, in markdown: the header lines, with hard line breaks
	// (2 spaces) between those of the forward, and the plain text
	var quote strings.Builder
	for i, l := range header {
		if l == "" {
			quote.WriteString(">\n")
			continue
		}
		quote.WriteString("> ")
		quote.WriteString(l)
		if forward && i > 1 && i < len(header)-1 {
			quote.WriteString("  ")
		}
		quote.WriteString("\n")
	}
	quote.WriteString(">\n> ")
	quote.WriteString(strings.ReplaceAll(cm.parsed.plain, "\n", "\n> "))
	a.composeMessage.quote = quote.String()
	a.composeMessage.body = "\n\n" + a.composeMessage.quote
	// the HTML of the original, quoted after the HTML of the text written,
	// as long as the quote is not edited (see [quotedHTMLOf])
	if len(htmls) > 0 {
		a.composeMessage.quoteHTML = quotedHTML(htmls, images, header, forward)
	}
}

// MarkAsRead marks the current message as read.
func (a *App) MarkAsRead() { //types:add
	a.markSeen(true)
}

// MarkAsUnread marks the current message as unread.
func (a *App) MarkAsUnread() { //types:add
	a.markSeen(false)
}

// markSeen sets the [imap.FlagSeen] flag of the messages being read.
func (a *App) markSeen(seen bool) {
	a.byAccount(a.readMessages(), func(email string, msgs []*CacheMessage, then ...func()) {
		a.setFlagOn(email, msgs, imap.FlagSeen, seen)
	})
}

// viewLabel returns the label of the given message that has its UID, on
// Gmail its mailbox: All Mail, the Trash, or the Spam, and false if none
// does.
func viewLabel(cm *CacheMessage) (Label, bool) {
	for _, l := range cm.Labels {
		if l.UID > 0 {
			return l, true
		}
	}
	return Label{}, false
}

// movedUID returns the UID that the one message moved has in the mailbox
// it was moved to, from the given result of the move, or 0 if unknown.
func movedUID(md *imapclient.MoveData) imap.UID {
	if md != nil {
		if dst, ok := md.DestUIDs.(imap.UIDSet); ok {
			if uids, ok := dst.Nums(); ok && len(uids) == 1 {
				return uids[0]
			}
		}
	}
	return 0
}

// setGmailLabels changes the labels of the given message of the given
// account on Gmail to the given ones, with the client of the account:
// moving it to the Trash or the Spam if they are in them, and else adding
// and removing its Gmail labels (X-GM-LABELS) as needed, in its mailbox.
func (a *App) setGmailLabels(c *imapclient.Client, email string, cm *CacheMessage, labels []string) error {
	view, ok := viewLabel(cm)
	if !ok {
		return fmt.Errorf("the message %q is not synced yet", cm.Subject)
	}
	if err := a.selectMailbox(c, email, view.Name); err != nil {
		return err
	}
	for _, attr := range []imap.MailboxAttr{imap.MailboxAttrTrash, imap.MailboxAttrJunk} {
		mb := a.specialUse[email][attr]
		if mb == "" || mb == view.Name || !slices.Contains(labels, mb) {
			continue
		}
		md, err := c.Move(view.UIDSet(), mb).Wait()
		if err != nil {
			return err
		}
		a.AsyncLock()
		cm.Labels = []Label{{mb, movedUID(md)}}
		a.AsyncUnlock()
		return nil
	}
	if view.Name != a.specialUse[email][imap.MailboxAttrAll] && !slices.Contains(labels, view.Name) {
		// out of the Trash or the Spam: moved to the inbox if it is to be
		// in it, or else to one of its own labels, or All Mail (archived),
		// not to the first of its labels, which can be a system one, as
		// Important, leaving it out of the inbox; its other labels are then
		// added to it there (by its UID there), and it is in All Mail
		// again, with a new UID after the next sync
		all := a.specialUse[email][imap.MailboxAttrAll]
		dest := all
		if slices.Contains(labels, "INBOX") {
			dest = "INBOX"
		} else if i := slices.IndexFunc(labels, func(l string) bool { return a.isUserMailbox(email, l) }); i >= 0 {
			dest = labels[i]
		}
		md, err := c.Move(view.UIDSet(), dest).Wait()
		if err != nil {
			return err
		}
		var add []string
		for _, l := range labels {
			if l != dest && l != all {
				add = append(add, a.gmailLabel(email, l))
			}
		}
		if dst := movedUID(md); len(add) > 0 && dst > 0 {
			if err := a.selectMailbox(c, email, dest); err != nil {
				return err
			}
			err := c.StoreGmailLabels(imap.UIDSetNum(dst), &imap.StoreGmailLabels{Op: imap.StoreFlagsAdd, Silent: true, Labels: add}).Close()
			if err != nil {
				return err
			}
		}
		res := []Label{}
		for _, l := range labels {
			res = append(res, Label{Name: l})
		}
		a.AsyncLock()
		cm.Labels = res
		a.AsyncUnlock()
		a.SyncNow()
		return nil
	}
	var add, remove []string
	for _, l := range labels {
		if l != view.Name && !slices.ContainsFunc(cm.Labels, func(x Label) bool { return x.Name == l }) {
			add = append(add, a.gmailLabel(email, l))
		}
	}
	for _, l := range cm.Labels {
		if l.UID == 0 && !slices.Contains(labels, l.Name) {
			remove = append(remove, a.gmailLabel(email, l.Name))
		}
	}
	for _, change := range []struct {
		op     imap.StoreFlagsOp
		labels []string
	}{{imap.StoreFlagsAdd, add}, {imap.StoreFlagsDel, remove}} {
		if len(change.labels) == 0 {
			continue
		}
		err := c.StoreGmailLabels(view.UIDSet(), &imap.StoreGmailLabels{Op: change.op, Silent: true, Labels: change.labels}).Close()
		if err != nil {
			return err
		}
	}
	res := []Label{view}
	for _, l := range labels {
		if l != view.Name {
			res = append(res, Label{Name: l})
		}
	}
	a.AsyncLock()
	cm.Labels = res
	a.AsyncUnlock()
	return nil
}
