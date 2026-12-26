// Package redact hides the password of a repo URL in text that is about to be
// printed. It is the one place that decides where a password starts and ends:
// ui runs it on every line, and ref and gitx on what they keep or log.
package redact

import (
	"regexp"
	"strings"
)

const hidden = "xxxxx"

var (
	// userStart is a URL up to the colon that may start a password:
	// scheme://user: or scheme://host:, an IPv6 host included.
	userStart = regexp.MustCompile(`://(?:[^\s/?#:\[]|\[[0-9A-Fa-f:.]*\])*:`)
	// port is what follows that colon when it can be a host's port.
	port = regexp.MustCompile(`^[0-9]{0,5}(?:[\s/?#'",.:;)]|$)`)
	// portPath is a port and the start of a path.
	portPath = regexp.MustCompile(`^[0-9]+/`)
	// nextURL starts another URL, so the text before it is judged on its own.
	nextURL = regexp.MustCompile(`[\s'"(][A-Za-z][A-Za-z0-9+.-]*://`)
	// A skill set, as .../@name after a repo or @name and -@name among
	// selectors: what stands before its @, and from the @ on.
	setBefore = regexp.MustCompile(`(?:[\s/]|\s-)$`)
	setAfter  = regexp.MustCompile(`^@[\pL\pN_-]+(?:[\s#,]|$)`)
)

// URLs replaces the password of every URL in s with xxxxx and keeps the user:
// https://you:xxxxx@host/path. Text without a password stays as it is.
//
// The password need not be escaped, so the text need not parse as a URL. It
// ends at the last @ that can end it, one that doesn't start a skill set's
// name. An @ further on, in a path or a pin, is taken for that end: hiding
// part of a path is better than showing part of a password.
//
// A number and a path after the colon are read as a port and a path, not as a
// password, unless a later @ in the same word has a / after it: a pin or a set
// has an @ of its own (https://host:8443/x#pkg@1.2.0). So a password that starts
// with digits and a slash is shown in a URL with no path after the host
// (https://you:123/pw@host), which can't be a repo, and may be if it also holds
// a space.
func URLs(s string) string {
	var b strings.Builder
	for {
		m := userStart.FindStringIndex(s)
		if m == nil {
			b.WriteString(s)
			return b.String()
		}
		b.WriteString(s[:m[1]])
		user, rest := s[m[0]+len("://"):m[1]-1], s[m[1]:]
		if at := passwordEnd(user, rest); at >= 0 {
			b.WriteString(hidden)
			rest = rest[at:]
		}
		s = rest
	}
}

// passwordEnd is the index in rest, the text after "scheme://user:", of the @
// that ends the password, or -1 if there is no password.
func passwordEnd(user, rest string) int {
	if rest == "" || strings.ContainsAny(rest[:1], " \t\r\n") || strings.HasSuffix(user, "'") || strings.HasSuffix(user, `"`) {
		return -1 // the colon is the sentence's: 'https://host': not found
	}
	if strings.HasPrefix(rest, hidden+"@") {
		return len(hidden) // already hidden
	}
	if port.MatchString(rest) {
		// Only an @ in the same word makes the number part of a password.
		word := rest
		if i := strings.IndexAny(rest, " \t\r\n"); i >= 0 {
			word = rest[:i]
		}
		// After a port and a path, only an @ with a / after it, as before a
		// host and its path, or one that ends the word, which starts no name.
		// https://host:8443/x#pkg@1.2.0 has neither.
		if portPath.MatchString(word) && !strings.HasSuffix(word, "@") {
			word = word[:strings.LastIndex(word, "/")+1]
		}
		if lastEnd(word) < 0 {
			return -1
		}
	}
	if m := nextURL.FindStringIndex(rest); m != nil && strings.Contains(rest[:m[0]], "@") {
		rest = rest[:m[0]]
	}
	if at := lastEnd(rest); at >= 0 {
		return at
	}
	// Every @ can start a skill set's name. After a user that already ended
	// (ssh://git@host:path/@name), it does.
	if strings.Contains(user, "@") {
		return -1
	}
	return strings.LastIndex(rest, "@")
}

// lastEnd is the index of the last @ in s that doesn't start a skill set's
// name, or -1.
func lastEnd(s string) int {
	for at := strings.LastIndex(s, "@"); at >= 0; at = strings.LastIndex(s[:at], "@") {
		if !setBefore.MatchString(s[:at]) || !setAfter.MatchString(s[at:]) {
			return at
		}
	}
	return -1
}
