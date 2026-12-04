// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package mail

import (
	"path"
	"slices"
	"strings"

	"github.com/cogentcore/go-imap/v2"
)

// SearchScopes are the scopes of the searches of the messages: where they
// search, set with the switches below the search field while searching
// ([SettingsData.SearchScope]). The in: and account: terms of a search
// override them (see [App.newSearchScope]).
type SearchScopes int32 //enums:enum -trim-prefix Scope

const (
	// ScopeMailbox searches the mailbox being shown: the Trash only in
	// the Trash, and the inboxes of all of the accounts when Inboxes is
	// shown.
	ScopeMailbox SearchScopes = iota

	// ScopeAccount searches all of the mailboxes of the account being
	// shown (of all of the accounts when Inboxes is shown), except its
	// Trash, Spam, Drafts, and Outbox.
	ScopeAccount

	// ScopeEverywhere searches all of the mailboxes of all of the
	// accounts, except their Trash, Spam, Drafts, and Outbox.
	ScopeEverywhere
)

// searchScope is the scope of a search: the accounts and the mailboxes
// that it searches (see [App.newSearchScope]).
type searchScope struct {

	// accounts are the accounts searched.
	accounts []string

	// label is the mailbox searched in each of the accounts (as INBOX),
	// for [ScopeMailbox], or "" for in: or all of the mailboxes.
	label string

	// in is the mailbox of the in: term of the search, if any, as it is
	// typed (as trash), which is matched to the mailboxes of each account
	// by [App.mailboxMatches]; "anywhere" is all of the mailboxes, with
	// the Trash, Spam, Drafts, and Outbox.
	in string

	// account is the account: term of the search, if any.
	account string
}

// anywhere is the in: term of a search for all of the mailboxes, with the
// Trash, Spam, Drafts, and Outbox.
const anywhere = "anywhere"

// newSearchScope returns the scope of the given search, from the
// [SettingsData.SearchScope] and the mailbox being shown, overridden by
// its in: and account: terms (as in:trash, in:"Project X", in:anywhere,
// and account:work, which matches the accounts with it in their email
// addresses), and the search without those terms.
func (a *App) newSearchScope(search string) (*searchScope, string) {
	sc := &searchScope{}
	var rest []string
	for _, term := range searchTerms(search) {
		name, value, ok := strings.Cut(term, ":")
		value = strings.Trim(value, `"`)
		switch {
		case ok && strings.EqualFold(name, "in") && value != "":
			sc.in = value
		case ok && strings.EqualFold(name, "account") && value != "":
			sc.account = value
		default:
			rest = append(rest, term)
		}
	}
	scope := Settings.SearchScope
	if sc.in != "" && scope == ScopeMailbox { // a mailbox of the account
		scope = ScopeAccount
	}
	switch {
	case sc.account != "":
		for _, email := range Settings.Emails() {
			if strings.Contains(strings.ToLower(email), strings.ToLower(sc.account)) {
				sc.accounts = append(sc.accounts, email)
			}
		}
	case scope == ScopeEverywhere:
		sc.accounts = Settings.Emails()
	default:
		sc.accounts = a.listAccounts()
		if !a.allInboxes && a.searchEmail != "" { // not that of a message read
			sc.accounts = []string{a.searchEmail}
		}
	}
	if scope == ScopeMailbox && sc.account == "" {
		sc.label = a.showLabel
	} else if scope == ScopeMailbox && sc.in == "" { // that mailbox of the accounts
		sc.in = a.mailboxName(a.shownEmail(), a.showLabel)
	}
	return sc, strings.Join(rest, " ")
}

// inScope returns whether the given message of the given account is in
// the given scope of a search: in its mailbox, or in any but the Trash,
// Spam, Drafts, and Outbox.
func (a *App) inScope(email string, cm *CacheMessage, sc *searchScope) bool {
	switch {
	case sc.label != "":
		return a.hasLabelIn(email, cm, sc.label)
	case strings.EqualFold(sc.in, anywhere):
		return true
	case sc.in != "":
		for _, label := range a.searchLabels(email) {
			if a.mailboxMatches(email, label, sc.in) && a.hasLabelIn(email, cm, label) {
				return true
			}
		}
		return false
	}
	return a.onlyIn(email, cm) == "" && !a.isSpam(email, cm)
}

// searchLabels returns the labels of the mailboxes of the given account
// that can be searched with in:, with the local ones.
func (a *App) searchLabels(email string) []string {
	labels := slices.Clone(a.labels[email])
	for _, l := range []string{a.starredLabel(email), untaggedLabel, outboxLabel} {
		if !slices.Contains(labels, l) {
			labels = append(labels, l)
		}
	}
	return labels
}

// mailboxMatches returns whether the given mailbox of the given account is
// the one of the given in: term of a search: by its name, ignoring case,
// as it is shown (as Sent for [Gmail]/Sent Mail) or on the server, or its
// last part (as Projects for Work/Projects), or as the Trash or Spam (or
// Junk) of the account, whatever their names.
func (a *App) mailboxMatches(email, label, in string) bool {
	switch strings.ToLower(in) {
	case "trash":
		if label == a.trash[email] {
			return true
		}
	case "spam", "junk":
		if label == a.specialUse[email][imap.MailboxAttrJunk] {
			return true
		}
	}
	return strings.EqualFold(label, in) || strings.EqualFold(a.mailboxName(email, label), in) ||
		strings.EqualFold(path.Base(label), in)
}

// isSpam returns whether the given message of the given account is in its
// Spam (Junk) mailbox, with the labels it is getting, if any.
func (a *App) isSpam(email string, cm *CacheMessage) bool {
	junk := a.specialUse[email][imap.MailboxAttrJunk]
	return junk != "" && a.labeled(cm, junk)
}

// scopeFilter returns the filter of the search index of the given account
// for the given scope of a search: the keys of its messages in the scope,
// or those not in it, whichever are fewer, or nil for all of them.
func (a *App) scopeFilter(email string, sc *searchScope) *docFilter {
	var in, out []string
	for _, cm := range a.cache[email] {
		if a.inScope(email, cm, sc) {
			in = append(in, cm.key)
		} else {
			out = append(out, cm.key)
		}
	}
	if len(out) == 0 {
		return nil
	}
	if len(out) < len(in) {
		return &docFilter{keys: out, exclude: true}
	}
	return &docFilter{keys: in}
}

// title returns the title of the list of messages for the search with
// this scope, as "Search: Trash" or "Search: Sent in work@example.com".
func (sc *searchScope) title(a *App) string {
	where := ""
	switch {
	case sc.label != "" && a.allInboxes:
		where = "Inboxes"
	case sc.label != "":
		where = a.mailboxName(a.shownEmail(), sc.label)
	case strings.EqualFold(sc.in, anywhere):
		where = "anywhere"
	case sc.in != "":
		where = sc.in
		for _, email := range sc.accounts { // its name as shown, if it is found
			if i := slices.IndexFunc(a.searchLabels(email), func(l string) bool {
				return a.mailboxMatches(email, l, sc.in)
			}); i >= 0 {
				where = a.mailboxName(email, a.searchLabels(email)[i])
				break
			}
		}
	}
	if sc.label != "" {
		return "Search: " + where
	}
	accounts := strings.Join(sc.accounts, ", ")
	switch {
	case len(sc.accounts) == 0:
		accounts = "no account " + sc.account
	case len(sc.accounts) > 1 && len(sc.accounts) == len(Settings.Emails()):
		accounts = "all accounts"
	}
	if where == "" {
		return "Search: " + accounts
	}
	return "Search: " + where + " in " + accounts
}
