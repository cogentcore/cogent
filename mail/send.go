// Copyright (c) 2023, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package mail

import (
	"bytes"
	"crypto/rand"
	"encoding/base32"
	"errors"
	"fmt"
	"html"
	"io"
	"log/slog"
	"mime"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"cogentcore.org/core/base/fileinfo"
	"cogentcore.org/core/base/fileinfo/mimedata"
	"cogentcore.org/core/base/translate"
	"cogentcore.org/core/core"
	"cogentcore.org/core/events"
	"cogentcore.org/core/icons"
	"cogentcore.org/core/styles"
	"cogentcore.org/core/styles/abilities"
	"cogentcore.org/core/styles/units"
	"cogentcore.org/core/system"
	"cogentcore.org/core/text/textcore"
	"cogentcore.org/core/tree"
	"github.com/emersion/go-message/mail"
	"github.com/emersion/go-smtp"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
)

// SendMessage represents the data necessary for the user to send a message.
// Its fields are shown in its compose window in this order, with the
// sender last, as it is usually the default one; Tab goes from To to the
// Subject and then the message, skipping the others, which are clicked.
type SendMessage struct {
	To          []*mail.Address `display:"inline"`
	Cc          []*mail.Address `display:"inline" tab:"-"`
	Bcc         []*mail.Address `display:"inline" tab:"-"`
	Subject     string
	Attachments []core.Filename `display:"inline" tab:"-"`
	Sender      MessageSender   `display:"inline" tab:"-"`

	body       string
	inReplyTo  string
	references []string

	// quote is the quote of the message that this replies to or forwards,
	// in markdown, at the end of the body, and quoteHTML is the HTML of
	// that message, quoted, which follows the HTML of the text written
	// instead of the HTML of the quote, if it is not edited (see
	// [quotedHTMLOf]).
	quote, quoteHTML string

	// draft is its draft, once it is saved, as it is written.
	draft *draft

	// original is the message that this is a reply to or a forward of,
	// if any, whose attachments can be included (see [App.includeAttachments]).
	original *CacheMessage

	// serverDraft is the draft on the server that this is written from, as
	// one written in Gmail, which is moved to the trash once this is
	// saved, sent, or discarded, as this replaces it (see
	// [App.removeServerDraft]). It is that of the holder of a copy.
	serverDraft *CacheMessage

	// replyAll, if set, are the recipients to add for a reply to all,
	// with the Reply all button of its compose window, as for a reply
	// to the address of a mailto: link (see [App.replyMailto]).
	replyAll *replyAll

	// orig is the message that this is a copy of, with its contents at
	// one time, for saving it (see [SendMessage.snapshot]), whose draft
	// is the draft of this one.
	orig *SendMessage

	// seq is the number of the copy, and savedSeq is that of the latest
	// copy saved, under the lock of the app.
	seq, savedSeq int
}

// holder returns the message that holds the draft of this one:
// its original if it is a copy.
func (sm *SendMessage) holder() *SendMessage {
	if sm.orig != nil {
		return sm.orig
	}
	return sm
}

// snapshot returns a copy of the message with its contents now, with the
// given number, for saving it with the lock of the app, while it can
// change in its compose window, which has its own lock.
func (sm *SendMessage) snapshot(seq int) *SendMessage {
	cp := func(as []*mail.Address) []*mail.Address {
		res := make([]*mail.Address, 0, len(as))
		for _, ad := range as {
			if ad != nil {
				c := *ad
				res = append(res, &c)
			}
		}
		return res
	}
	return &SendMessage{Sender: sm.Sender, To: cp(sm.To), Cc: cp(sm.Cc), Bcc: cp(sm.Bcc),
		Subject: sm.Subject, Attachments: slices.Clone(sm.Attachments), body: sm.body,
		inReplyTo: sm.inReplyTo, references: slices.Clone(sm.references), quote: sm.quote,
		quoteHTML: sm.quoteHTML, orig: sm, seq: seq}
}

// MessageSender is the sender of a message being written: the account that
// it is from, and its signature, shown side by side, with the buttons for
// quoting the text after them (see [MessageSender.Widget]).
type MessageSender struct {

	// From is the account that the message is sent from.
	From SenderAccount

	// Signature is the signature of the message, which is that of the
	// account by default, and which is changed in the message when it is
	// changed (see [switchSignature]).
	Signature SignatureName

	// quote changes the quote level of the lines of the selection (or the
	// cursor) in the editor of the message by the given delta (see
	// [ChangeQuoteLevel]), if it is being written.
	quote func(delta int)
}

// Widget returns the line of the sender: its fields, side by side, and the
// buttons for quoting the text of the message at the end of it.
func (ms *MessageSender) Widget() core.Value {
	fm := core.NewForm()
	fm.Inline = true
	fm.Styler(func(s *styles.Style) {
		s.Wrap = true // the buttons go below on a narrow window
	})
	fm.Maker(func(p *tree.Plan) {
		if ms.quote == nil {
			return
		}
		tree.AddAt(p, "increase-quote", func(w *core.Button) {
			// icons, to fit on the line: their tooltips say what they do
			w.SetType(core.ButtonAction).SetIcon(icons.FormatIndentIncrease).SetShortcut("Command+'")
			w.SetTooltip("Increase quote: quote the selected lines, or the line of the cursor, one more level, with >")
			w.FirstStyler(func(s *styles.Style) { s.SetAbilities(true, abilities.SkipTab) })
			w.OnClick(func(e events.Event) { ms.quote(1) })
		})
		tree.AddAt(p, "decrease-quote", func(w *core.Button) {
			w.SetType(core.ButtonAction).SetIcon(icons.FormatIndentDecrease).SetShortcut("Command+Alt+'")
			w.SetTooltip("Decrease quote: quote the selected lines, or the line of the cursor, one less level")
			w.FirstStyler(func(s *styles.Style) { s.SetAbilities(true, abilities.SkipTab) })
			w.OnClick(func(e events.Event) { ms.quote(-1) })
		})
	})
	return fm
}

// SenderAccount is the account that a message is sent from, chosen from
// the accounts.
type SenderAccount string

func (sa SenderAccount) Widget() core.Value {
	ch := core.NewChooser()
	for _, account := range Settings.Emails() {
		text := account
		if theApp != nil { // with its name, as Name <address>
			text = addressText(&mail.Address{Name: theApp.senderName(account), Address: account})
		}
		// the text is markup: escaped, so that <address> is not taken as a tag
		ch.Items = append(ch.Items, core.ChooserItem{Value: SenderAccount(account), Text: html.EscapeString(text)})
	}
	return ch
}

// switchSender changes the signature of the given message being written in
// the given editor to the default one of the given new account, and its
// automatic Bcc from the given old account to it, as when its account is
// changed.
func switchSender(sm *SendMessage, ed *textcore.Editor, old, new string) {
	sig := Settings.DefaultSignatures[new]
	switchSignature(sm, ed, sm.Sender.Signature, sig)
	sm.Sender.Signature = sig
	if Settings.AutoBCC {
		for _, ad := range sm.Bcc {
			if ad != nil && strings.EqualFold(ad.Address, old) {
				ad.Address = new
			}
		}
	}
}

// switchSignature changes the given old signature of the given message being
// written in the given editor to the given new one, replacing its text, or
// adding the new one above any quoted text, as in a new message, if the old
// one is none.
func switchSignature(sm *SendMessage, ed *textcore.Editor, old, new SignatureName) {
	body := ed.Lines.String()
	os, ns := signatureNamed(old), signatureNamed(new)
	if os == ns {
		return
	}
	switch {
	case os != "" && strings.Contains(body, os):
		body = strings.Replace(body, os, ns, 1)
	case os == "" && ns != "":
		body = "\n\n" + ns + body
	}
	ed.Lines.SetString(body)
	sm.body = body
}

// Compose opens a dialog to send a new message.
func (a *App) Compose() { //types:add
	a.composeMessage = &SendMessage{}
	a.composeMessage.To = []*mail.Address{{}}
	a.compose("Compose")
}

// compose is the implementation of the email composition window for
// [App.composeMessage], which is called by other higher-level functions,
// returning its body. The message is saved as a draft as it is written,
// once it is changed, and when the window is closed, unless it is sent or
// discarded; closing a new message asks whether to save it as a draft or
// discard it.
func (a *App) compose(title string) *core.Body {
	sm := a.composeMessage
	if sm.draft == nil { // a new message
		from := a.currentEmail
		if from == "" && len(Settings.Accounts) > 0 {
			from = Settings.Accounts[0].Email
		}
		sm.Sender.From = SenderAccount(from)
		sm.Sender.Signature = Settings.DefaultSignatures[from]
		if Settings.AutoBCC { // shown, so that it can be removed for a message
			sm.Bcc = append(sm.Bcc, &mail.Address{Address: from})
		}
		if sig := signatureNamed(sm.Sender.Signature); sig != "" {
			// above any quoted message, as usual
			sm.body = "\n\n" + sig + sm.body
		}
	}
	// All of the compose windows have the same size, which is remembered
	// by the part of the title before the colon.
	b := core.NewBody(translate.Sprintf("Message: %s", title))
	b.Styler(func(s *styles.Style) {
		s.Min.Set(units.Ch(80), units.Ch(80))
	})
	form := core.NewForm(b).SetStruct(sm)
	ed := textcore.NewEditor(b)
	core.Bind(&sm.body, ed)
	sm.Sender.quote = func(delta int) { ChangeQuoteLevel(ed, delta) } // its buttons
	ed.Lines.SetLanguage(fileinfo.Markdown)
	ed.Lines.Settings.LineNumbers = false
	ed.Styler(func(s *styles.Style) {
		s.Grow.Set(1, 1)
	})

	// Saving the draft once it is changed. The compose window has its own
	// lock, so the message is copied with it, and saved with the lock of
	// the app, in order (see [SendMessage.snapshot]).
	initial := sm.contents()
	changed := sm.draft != nil
	done := false // sent or discarded
	seq := 0
	withApp := func(f func(c *SendMessage)) {
		sm.body = ed.Lines.String()
		seq++
		c := sm.snapshot(seq)
		go func() {
			a.AsyncLock()
			defer a.AsyncUnlock()
			if c.seq < sm.savedSeq {
				return // a later one is done
			}
			sm.savedSeq = c.seq
			f(c)
		}()
	}
	save := func() {
		sm.body = ed.Lines.String()
		if done || (!changed && sm.contents() == initial) {
			return
		}
		changed = true
		withApp(func(c *SendMessage) {
			err := a.saveDraft(c)
			core.ErrorSnackbar(a, err, "Error saving draft")
			if err == nil {
				a.removeServerDraft(c) // replaced by this one
			}
		})
	}
	var timer *time.Timer
	stopTimer := func() {
		if timer != nil {
			timer.Stop()
		}
	}
	change := func(e events.Event) { // after a pause in writing
		stopTimer()
		timer = time.AfterFunc(draftSaveDelay, func() {
			if b.AsyncLockIfShown() {
				defer b.AsyncUnlock()
				save()
			}
		})
	}
	// the + buttons for more recipients are clicked, not tabbed to, so that
	// Tab goes from To to the Subject
	form.FinalUpdater(func() {
		for w := range form.AllWidgets() {
			if w.AsTree().Name == "add-button" && w.AsWidget().Property("skip-tab") == nil {
				w.AsWidget().SetProperty("skip-tab", true)
				w.AsWidget().FirstStyler(func(s *styles.Style) {
					s.SetAbilities(true, abilities.SkipTab)
				})
			}
		}
	})
	sender, sig := string(sm.Sender.From), sm.Sender.Signature
	form.OnChange(func(e events.Event) {
		switch {
		case string(sm.Sender.From) != sender: // its signature and Bcc
			switchSender(sm, ed, sender, string(sm.Sender.From))
		case sm.Sender.Signature != sig:
			switchSignature(sm, ed, sig, sm.Sender.Signature)
		default:
			return
		}
		sender, sig = string(sm.Sender.From), sm.Sender.Signature
		form.Update()
	})
	// the working directory is that of a file just attached from the file
	// picker, where the next file picker starts
	attached := slices.Clone(sm.Attachments)
	form.OnChange(func(e events.Event) {
		for _, f := range sm.Attachments {
			if f != "" && !slices.Contains(attached, f) && !a.isForwarded(f) {
				core.SetWorkingDir(string(f))
			}
		}
		attached = slices.Clone(sm.Attachments)
	})
	form.OnChange(change)
	form.OnInput(change)
	ed.OnInput(change)
	ed.OnChange(change)
	b.OnClose(func(e events.Event) {
		stopTimer()
		save()
		if !changed && !done { // never saved: its attachments are not needed
			a.removeForwarded(sm.Attachments)
		}
	})
	discard := func() {
		stopTimer()
		done = true
		withApp(func(c *SendMessage) {
			if d := sm.draft; d != nil {
				a.deleteDraft(d)
				a.Update()
			}
			a.removeServerDraft(c)           // discarded too
			a.removeForwarded(c.Attachments) // also those added since it was saved
		})
	}
	// A new message that is closed without being sent asks whether to save
	// it as a draft (it is saved as it is written, in case of a crash, and
	// removed if not), so that drafts do not accumulate from messages that
	// are not sent; a draft being edited is saved.
	isNew := sm.draft == nil
	decided := false // to save it as a draft, with its button
	b.AddCloseDialog(func(d *core.Body) bool {
		sm.body = ed.Lines.String()
		if !isNew || done || decided || (!changed && sm.contents() == initial) {
			return false
		}
		d.SetTitle("Save draft?")
		core.NewText(d).SetType(core.TextSupporting).SetText("Save the message in Drafts, to finish it later, or discard it?")
		d.AddBottomBar(func(bar *core.Frame) {
			core.NewButton(bar).SetType(core.ButtonText).SetText("Discard").SetIcon(icons.Delete).
				SetTooltip("Delete the message, without saving it").OnClick(func(e events.Event) {
				discard()
				b.Close()
			})
			d.AddOK(bar).SetText("Save draft").SetTooltip("Save the message in Drafts, to finish and send it later").OnClick(func(e events.Event) {
				decided = true
				b.Close()
			})
		})
		return true
	})

	// files dropped on the message are attached, as the attachments of
	// other messages, dragged from them, also on the editor, before it
	// inserts their names
	a.attachDropped(sm, func(e events.Event, err error) {
		core.ErrorSnackbar(b, err, "Error attaching files")
		form.Update()
		change(e)
	}, b, ed)
	// files and images pasted in the editor (with the key or its menu)
	// are attached, as when dropped
	ed.PasteHandler = func(cb system.Clipboard) bool {
		ok, err := a.pasteAttachments(sm, cb)
		if !ok {
			return false
		}
		core.ErrorSnackbar(b, err, "Error attaching pasted files")
		form.Update()
		change(nil)
		return true
	}
	ed.PasteAvailable = pasteAvailable // as the Paste of its menu

	b.AddBottomBar(func(bar *core.Frame) {
		// including the attachments of the message replied to or forwarded
		inc := core.NewSwitch(bar).SetText("Attachments")
		inc.SetTooltip("Include the attachments of the message being replied to or forwarded")
		inc.SetChecked(slices.ContainsFunc(sm.Attachments, a.isForwarded))
		inc.SetEnabled(sm.original != nil && len(sm.original.parsed.attachments) > 0)
		inc.OnChange(func(e events.Event) {
			core.ErrorSnackbar(b, a.includeAttachments(sm, inc.IsChecked()), "Error including attachments")
			form.Update()
			change(e)
		})
		if sm.replyAll != nil { // a reply to a link, which can be to all
			all := core.NewButton(bar).SetType(core.ButtonText).SetText("Reply all").SetIcon(icons.ReplyAll)
			all.SetTooltip("Reply to all of the message, adding its sender and recipients")
			all.OnClick(func(e events.Event) {
				sm.addReplyAll()
				form.Update()
				change(e)
				all.SetEnabled(false).Update()
			})
		}
		core.NewButton(bar).SetType(core.ButtonText).SetText("Discard").SetIcon(icons.Delete).
			SetTooltip("Delete the message and its draft, and close the window").
			OnClick(func(e events.Event) {
				discard()
				b.Close()
			})
		b.AddCancel(bar).SetText("Save draft").
			SetTooltip("Close the window, keeping the message in Drafts, to finish and send it later").
			OnClick(func(e events.Event) {
				decided = true
			})
		b.AddOK(bar).SetText("Send").
			SetTooltip("Send the message now; if it cannot be sent, as when offline, it waits in the Outbox and is sent later").
			OnClick(func(e events.Event) {
				stopTimer()
				done = true
				withApp(func(c *SendMessage) {
					d, err := a.queue(c)
					if err != nil {
						core.ErrorSnackbar(a, err, "Error sending message (it is in Drafts)")
						return
					}
					a.removeServerDraft(c) // sent instead
					go a.sendOutboxShowing(d.Account)
				})
			})
	})
	b.RunWindowDialog(a)
	return b
}

// Send sends [App.composeMessage] now, putting it in the outbox first,
// where it stays if it cannot be sent, as when offline, to be sent in a
// later sync. It must be called with the lock of the window.
func (a *App) Send() error { //types:add
	d, err := a.queue(a.composeMessage)
	if err != nil {
		return err
	}
	if !a.startSending(d) {
		return nil
	}
	err = a.sendDraft(d)
	if err == nil {
		a.deleteDraft(d)
		a.SyncNow() // to show it in the sent mailbox
	}
	a.Update()
	if se, ok := errors.AsType[*smtp.SMTPError](err); ok {
		slog.Error("error sending message: SMTP error:", "code", se.Code, "enhancedCode", se.EnhancedCode, "message", se.Message)
	}
	return err
}

// contents returns the contents of the message, as text, for checking
// whether it has changed.
func (sm *SendMessage) contents() string {
	var b strings.Builder
	fmt.Fprintln(&b, sm.Sender.From, sm.Sender.Signature)
	for _, as := range [][]*mail.Address{sm.To, sm.Cc, sm.Bcc} {
		for _, ad := range as {
			if ad != nil {
				fmt.Fprintf(&b, "%s <%s>,", ad.Name, ad.Address)
			}
		}
		b.WriteString("\n")
	}
	fmt.Fprintln(&b, sm.Subject, sm.Attachments)
	b.WriteString(strings.TrimRight(sm.body, "\n")) // as the editor adds one
	return b.String()
}

// htmlMarkdown returns the markdown of the body of the given draft for its
// HTML: the body, with the lines of its signature that would be a list of
// one item, as "- Randy", as plain text on lines of their own (see
// [escapeLoneItems]).
func htmlMarkdown(d *draft) string {
	sig := signatureNamed(d.Signature)
	i := strings.Index(d.Body, sig)
	if sig == "" || i < 0 {
		return d.Body
	}
	first := strings.Count(d.Body[:i], "\n")
	return escapeLoneItems(d.Body, first, first+strings.Count(sig, "\n")+1)
}

// escapeLoneItems returns the given markdown with the lines from the given
// one up to the given end (as those of a signature) that would be lists of
// one item, without another item before or after them, as "- Randy",
// escaped, so that they are plain text, on lines of their own: with hard
// line breaks before and after them, as they are otherwise part of the
// paragraph of the lines around them, joined with them by spaces (as
// "Thanks,\n- Randy" was "Thanks, - Randy").
func escapeLoneItems(text string, from, to int) string {
	lines := strings.Split(text, "\n")
	item := func(i int) bool {
		if i < 0 || i >= len(lines) {
			return false
		}
		l := strings.TrimLeft(lines[i], " ")
		return len(l) >= 2 && strings.IndexByte("-*+", l[0]) >= 0 && (l[1] == ' ' || l[1] == '\t')
	}
	text1 := func(i int) bool { // a line of text, not blank
		return i >= 0 && i < len(lines) && strings.TrimSpace(lines[i]) != ""
	}
	escaped := slices.Clone(lines)
	breakAfter := func(i int) { // a hard line break at the end of the line
		if l := escaped[i]; !strings.HasSuffix(l, "  ") && !strings.HasSuffix(l, `\`) {
			escaped[i] = strings.TrimRight(l, " \t") + `\`
		}
	}
	for i := max(from, 0); i < min(to, len(lines)); i++ {
		if !item(i) || item(i-1) || item(i+1) {
			continue
		}
		l := lines[i]
		j := len(l) - len(strings.TrimLeft(l, " "))
		escaped[i] = l[:j] + `\` + l[j:]
		if text1(i - 1) {
			breakAfter(i - 1)
		}
		if text1(i + 1) {
			breakAfter(i)
		}
	}
	return strings.Join(escaped, "\n")
}

// buildMessage returns the message of the given draft, in MIME, with
// its text as plain text and HTML (from markdown), and its attachments.
// Attachments that cannot be read are an error if strict, and else left
// out, as for a draft that is still being written.
func buildMessage(d *draft, strict bool) ([]byte, error) {
	var b bytes.Buffer
	var h mail.Header
	h.SetDate(d.Date)
	h.SetAddressList("From", d.From)
	h.SetAddressList("To", nonEmpty(d.To))
	if cc := nonEmpty(d.Cc); len(cc) > 0 {
		h.SetAddressList("Cc", cc)
	}
	// the Bcc recipients are not in the header
	h.SetSubject(d.Subject)
	h.SetMessageID(d.MessageID)
	if d.InReplyTo != "" {
		h.SetMsgIDList("In-Reply-To", []string{d.InReplyTo})
	}
	if len(d.References) > 0 {
		h.SetMsgIDList("References", d.References)
	}

	mw, err := mail.CreateWriter(&b, h)
	if err != nil {
		return nil, err
	}
	utf8 := map[string]string{"charset": "utf-8"}
	md := htmlMarkdown(d)
	if text, ok := quotedHTMLOf(d); ok { // the text written, then the original
		if err := writeAlternatives(mw, d.Body, text, d.QuoteHTML); err != nil {
			return nil, err
		}
	} else if plainMarkdown(md) && !markdownEscape.MatchString(d.Body) { // only plain text, as written
		var ph mail.InlineHeader
		ph.SetContentType("text/plain", utf8)
		pw, err := mw.CreateSingleInline(ph)
		if err != nil {
			return nil, err
		}
		pw.Write([]byte(d.Body))
		if err := pw.Close(); err != nil {
			return nil, err
		}
	} else if err := writeAlternatives(mw, d.Body, md, ""); err != nil {
		return nil, err
	}

	for _, at := range d.Attachments {
		fname := string(at)
		if fname == "" {
			continue
		}
		ah := mail.AttachmentHeader{}
		ah.SetFilename(filepath.Base(fname))
		fi, err := fileinfo.NewFileInfo(fname)
		if err != nil {
			if !strict {
				continue
			}
			return nil, err
		}
		ah.SetContentType(fi.Mime, nil)
		aw, err := mw.CreateAttachment(ah)
		if err != nil {
			return nil, err
		}
		f, err := os.Open(fname)
		if err != nil {
			return nil, err
		}
		_, err = io.Copy(aw, f)
		f.Close()
		if err != nil {
			return nil, err
		}
		if err := aw.Close(); err != nil {
			return nil, err
		}
	}
	if err := mw.Close(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// writeAlternatives writes the given plain text of a message, and the HTML
// of the given markdown of it, followed by the given HTML (of a quote), as
// alternatives, to the given writer.
func writeAlternatives(mw *mail.Writer, plain, md, after string) error {
	utf8 := map[string]string{"charset": "utf-8"}
	iw, err := mw.CreateInline()
	if err != nil {
		return err
	}
	var ph mail.InlineHeader
	ph.SetContentType("text/plain", utf8)
	pw, err := iw.CreatePart(ph)
	if err != nil {
		return err
	}
	pw.Write([]byte(plain))
	if err := pw.Close(); err != nil {
		return err
	}
	var hh mail.InlineHeader
	hh.SetContentType("text/html", utf8)
	hw, err := iw.CreatePart(hh)
	if err != nil {
		return err
	}
	if err := mailMarkdown.Convert([]byte(md), hw); err != nil {
		return err
	}
	if _, err := hw.Write([]byte(after)); err != nil {
		return err
	}
	if err := hw.Close(); err != nil {
		return err
	}
	return iw.Close()
}

// plainMarkdown returns whether the given markdown of the text of a
// message has no formatting, so that it is sent as plain text, without
// HTML: only paragraphs of text, with line breaks, and quotes of them, as
// of the message that it replies to, with "> " in front of their lines,
// as in plain text.
func plainMarkdown(md string) bool {
	src := []byte(md)
	doc := mailMarkdown.Parser().Parse(text.NewReader(src))
	plain := true
	ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		switch n.(type) {
		case *ast.Document, *ast.Paragraph, *ast.Blockquote, *ast.TextBlock, *ast.Text:
		default:
			plain = false
		}
		if !plain {
			return ast.WalkStop, nil
		}
		return ast.WalkContinue, nil
	})
	return plain
}

// markdownEscape matches a backslash escape of markdown, as `\*`, which is
// formatting, as the backslash is not shown.
var markdownEscape = regexp.MustCompile(`\\[!-/:-@[-` + "`" + `{-~]`)

// nonEmpty returns the given addresses without the empty ones,
// as of new fields that are not filled in.
func nonEmpty(as []*mail.Address) []*mail.Address {
	var res []*mail.Address
	for _, a := range as {
		if a != nil && strings.TrimSpace(a.Address) != "" {
			res = append(res, a)
		}
	}
	return res
}

// recipients returns the addresses of the recipients of the given message
// from the given account, for SMTP: To, Cc, and Bcc, each once.
func recipients(from string, sm *SendMessage) []string {
	var res []string
	add := func(addr string) {
		if !slices.ContainsFunc(res, func(r string) bool { return strings.EqualFold(r, addr) }) {
			res = append(res, addr)
		}
	}
	for _, as := range [][]*mail.Address{sm.To, sm.Cc, sm.Bcc} {
		for _, a := range nonEmpty(as) {
			add(strings.TrimSpace(a.Address))
		}
	}
	return res
}

// newMessageID returns a new unique Message-ID (without angle brackets)
// for a message from the given address, with its domain, so that the ID
// does not include the name of this computer.
func newMessageID(from string) string {
	domain := "localhost"
	if _, d, ok := strings.Cut(from, "@"); ok && d != "" {
		domain = d
	}
	b := make([]byte, 16)
	rand.Read(b)
	return fmt.Sprintf("%d.%s@%s", time.Now().UnixNano(), base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b), domain)
}

// smtpAddress is the address of the SMTP server for sending messages.
var smtpAddress = "smtp.gmail.com:587"

// sendMail sends a message with SMTP, which tests replace.
var sendMail = smtp.SendMail

// forwardedDir returns the directory of the attachments of the messages
// replied to or forwarded that are included in messages being written,
// each in a directory of its own, until they are sent or discarded.
func (a *App) forwardedDir() string {
	return filepath.Join(a.dataDir(), "forwarded")
}

// isForwarded returns whether the given attachment is one of a message
// replied to or forwarded (see [App.forwardedDir]).
func (a *App) isForwarded(fname core.Filename) bool {
	return strings.HasPrefix(string(fname), a.forwardedDir()+string(filepath.Separator))
}

// removeForwarded removes the files of the given attachments that are
// of messages replied to or forwarded, once they are not needed.
func (a *App) removeForwarded(fnames []core.Filename) {
	for _, f := range fnames {
		if a.isForwarded(f) {
			os.RemoveAll(filepath.Dir(string(f)))
		}
	}
}

// deleteDraft removes the given draft, which is sent or discarded,
// with the files of its attachments from messages replied to or forwarded.
func (a *App) deleteDraft(d *draft) {
	a.removeDraft(d)
	a.removeForwarded(d.Attachments)
}

// includeAttachments adds the attachments of the message that the given
// message replies to or forwards to it, as files (see [App.forwardedDir]),
// or removes them.
func (a *App) includeAttachments(sm *SendMessage, include bool) error {
	if !include {
		a.removeForwarded(sm.Attachments)
		sm.Attachments = slices.DeleteFunc(sm.Attachments, a.isForwarded)
		return nil
	}
	if sm.original == nil || slices.ContainsFunc(sm.Attachments, a.isForwarded) {
		return nil
	}
	sm.Attachments = slices.DeleteFunc(sm.Attachments, func(f core.Filename) bool { return f == "" })
	if err := os.MkdirAll(a.forwardedDir(), 0o700); err != nil {
		return err
	}
	for _, at := range sm.original.parsed.attachments {
		dir, err := os.MkdirTemp(a.forwardedDir(), "")
		if err != nil {
			return err
		}
		name := filepath.Base(at.Filename)
		if name == "." || name == string(filepath.Separator) || name == "" {
			name = "attachment"
		}
		fname := filepath.Join(dir, name)
		if err := os.WriteFile(fname, at.Data, 0o600); err != nil {
			return err
		}
		sm.Attachments = append(sm.Attachments, core.Filename(fname))
	}
	return nil
}

// attachDropped makes the given widgets take drops of files, which are
// attached to the given message (see [App.dropAttachments]), calling the
// given function after each.
func (a *App) attachDropped(sm *SendMessage, done func(e events.Event, err error), ws ...core.Widget) {
	for _, w := range ws {
		wb := w.AsWidget()
		wb.Styler(func(s *styles.Style) { s.SetAbilities(true, abilities.Droppable) })
		wb.On(events.Drop, func(e events.Event) {
			ok, err := a.dropAttachments(sm, e.(*events.DragDrop))
			if !ok {
				return
			}
			e.SetHandled()
			done(e, err)
		})
	}
}

// dropAttachments attaches the files of the given drop to the given
// message, if it has any, returning whether it did: the attachments of
// other messages, which are in temporary files (see [attachmentsDir]), as
// copies (see [App.forwardedDir]), which are removed with it, and other
// files as they are.
func (a *App) dropAttachments(sm *SendMessage, de *events.DragDrop) (bool, error) {
	files := core.DroppedFiles(de)
	if len(files) == 0 {
		return false, nil
	}
	return true, a.attachFiles(sm, files)
}

// clipboardAttachments returns the files on the given clipboard (as
// copied in the Finder), if any, or else an image on it (as a screenshot
// or an image copied from a web page), which can be attached to a message.
func clipboardAttachments(cb system.Clipboard) (files []string, img *mimedata.Data) {
	if md := cb.Read([]string{fileinfo.TextURIList}); len(md) > 0 {
		for _, ln := range strings.Split(string(md[0].Data), "\n") {
			ln = strings.TrimSpace(ln)
			if ln == "" || strings.HasPrefix(ln, "#") {
				continue
			}
			u, err := url.Parse(ln)
			if err != nil || u.Scheme != "file" || u.Path == "" {
				continue
			}
			files = append(files, u.Path)
		}
		if len(files) > 0 {
			return files, nil
		}
	}
	md := cb.Read([]string{"image/png"})
	if len(md) == 0 || len(md[0].Data) == 0 || !strings.HasPrefix(md[0].Type, "image/") {
		return nil, nil
	}
	return nil, md[0]
}

// pasteAvailable returns whether there is something on the given clipboard
// to paste in a message: text, or files or an image, which are attached
// (see [App.pasteAttachments]).
func pasteAvailable(cb system.Clipboard) bool {
	if !cb.IsEmpty() {
		return true
	}
	files, img := clipboardAttachments(cb)
	return len(files) > 0 || img != nil
}

// pasteAttachments attaches the files on the given clipboard (as copied
// in the Finder) to the given message, as [App.dropAttachments] does, or
// else an image on it (as a screenshot or an image copied from a web
// page), as a PNG file (see [App.forwardedDir]), which is removed with the
// message, returning whether it did. Text on the clipboard is not attached.
func (a *App) pasteAttachments(sm *SendMessage, cb system.Clipboard) (bool, error) {
	files, img := clipboardAttachments(cb)
	if len(files) > 0 {
		return true, a.attachFiles(sm, files)
	}
	if img == nil {
		return false, nil
	}
	ext := ".png"
	if exts, _ := mime.ExtensionsByType(img.Type); len(exts) > 0 {
		ext = exts[0]
	}
	if err := os.MkdirAll(a.forwardedDir(), 0o700); err != nil {
		return true, err
	}
	dir, err := os.MkdirTemp(a.forwardedDir(), "")
	if err != nil {
		return true, err
	}
	// a name not used by the other attachments, as each pasted image is
	name := "image" + ext
	for i := 2; slices.ContainsFunc(sm.Attachments, func(f core.Filename) bool { return filepath.Base(string(f)) == name }); i++ {
		name = fmt.Sprintf("image-%d%s", i, ext)
	}
	fname := filepath.Join(dir, name)
	if err := os.WriteFile(fname, img.Data, 0o600); err != nil {
		return true, err
	}
	sm.Attachments = slices.DeleteFunc(sm.Attachments, func(f core.Filename) bool { return f == "" })
	sm.Attachments = append(sm.Attachments, core.Filename(fname))
	return true, nil
}

// attachFiles attaches the given files to the given message: the
// attachments of other messages, which are in temporary files (see
// [attachmentsDir]), as copies (see [App.forwardedDir]), which are
// removed with it, and other files as they are.
func (a *App) attachFiles(sm *SendMessage, files []string) error {
	sm.Attachments = slices.DeleteFunc(sm.Attachments, func(f core.Filename) bool { return f == "" })
	for _, f := range files {
		if attachmentsDir == "" || !strings.HasPrefix(f, attachmentsDir+string(filepath.Separator)) {
			sm.Attachments = append(sm.Attachments, core.Filename(f))
			continue
		}
		data, err := os.ReadFile(f)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(a.forwardedDir(), 0o700); err != nil {
			return err
		}
		dir, err := os.MkdirTemp(a.forwardedDir(), "")
		if err != nil {
			return err
		}
		fname := filepath.Join(dir, filepath.Base(f))
		if err := os.WriteFile(fname, data, 0o600); err != nil {
			return err
		}
		sm.Attachments = append(sm.Attachments, core.Filename(fname))
	}
	return nil
}
