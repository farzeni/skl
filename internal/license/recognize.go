package license

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// Recognizing a text is all or nothing: every word must be the reference's,
// but for the places a reference leaves open. A wrong license is worse than an
// unknown one, so an added sentence, a changed word or a second license in the
// file makes it unknown.

// struck is Markdown for words taken back.
var struck = regexp.MustCompile(`~~[^\s~]`)

// recognize returns the license a file's text is, or false if it isn't clearly
// one that skl knows.
func recognize(text string) (expr, bool) {
	lines := strings.Split(text, "\n")
	if struck.MatchString(text) || slices.ContainsFunc(lines, func(l string) bool {
		return strings.Contains(l, "<!--") && !tagLine.MatchString(l)
	}) {
		return expr{}, false // words that a reader of the page doesn't see as valid, or at all
	}
	rests := map[string][]word{} // most references cut the same head
	for _, r := range references() {
		h := cutHead(lines, r.titles)
		if _, ok := rests[h.rest]; !ok {
			rests[h.rest] = words(h.rest)
		}
		if !match(r.body, rests[h.rest]) {
			continue
		}
		if h.tag == "" {
			return expr{id: r.id}, true
		}
		// The text can't tell GPL-3.0-only from -or-later; a tag above it can.
		e, ok := parse(h.tag)
		same := slices.Contains([]string{r.id, r.id + "+", r.id + "-only", r.id + "-or-later"}, e.id)
		return e, ok && same
	}
	// What skl init writes for most licenses: only the tag.
	if h := cutHead(lines, nil); h.tag != "" && len(words(h.rest)) == 0 {
		return parse(h.tag)
	}
	return expr{}, false
}

// head is what stands above a license's text.
type head struct {
	tag  string // the expression after SPDX-License-Identifier:
	rest string // the text below
}

var tagLine = regexp.MustCompile(`^\W*SPDX-License-Identifier:(.*?)(?:-->|\*/)?\s*$`)

// cutHead cuts titles, copyright notices and an SPDX tag off the top.
func cutHead(lines []string, titles [][]string) head {
	var h head
	for i, line := range lines {
		if m := tagLine.FindStringSubmatch(line); m != nil && h.tag == "" {
			h.tag = strings.TrimSpace(m[1])
			continue
		}
		w := plain(words(line))
		isTitle := slices.ContainsFunc(titles, func(t []string) bool { return slices.Equal(t, w) })
		if len(w) > 0 && !isTitle && !isNotice(line) {
			h.rest = strings.Join(lines[i:], "\n")
			return h
		}
	}
	return h
}

// sameWords are spellings that differ between copies of the same license.
var sameWords = strings.NewReplacer("non-infringement", "noninfringement", "https:", "http:")

// word is a word of a text, in lower case.
type word struct {
	text string
	// raw is the text as written since the last word, if a space separates the
	// two. It's "" inside a run such as "and/or" or a URL.
	raw string
}

// words returns the words of a text, without punctuation, layout, list numbers
// and the sign ©.
func words(text string) []word {
	var out []word
	raw := ""
	for field := range strings.FieldsSeq(text) {
		raw += " " + field
		lower := sameWords.Replace(strings.ToLower(field))
		if isListNumber(lower) {
			continue
		}
		for _, w := range strings.FieldsFunc(lower, func(r rune) bool {
			return !unicode.IsLetter(r) && !unicode.IsNumber(r) && !unicode.IsMark(r)
		}) {
			out = append(out, word{w, raw})
			raw = ""
		}
	}
	return out
}

func plain(ws []word) []string {
	out := make([]string, len(ws))
	for i, w := range ws {
		out[i] = w.text
	}
	return out
}

// isListNumber matches "1.", "(b)", "iv)" and the like: copies number, reletter
// and drop them.
func isListNumber(field string) bool {
	n := strings.TrimPrefix(field, "(")
	if !strings.HasSuffix(n, ".") && !strings.HasSuffix(n, ")") {
		return false
	}
	n = n[:len(n)-1]
	switch {
	case n == "":
		return false
	case strings.Trim(n, "0123456789") == "":
		return len(n) <= 2
	case strings.Trim(n, "ivx") == "":
		return true
	}
	return len(n) == 1 && n[0] >= 'a' && n[0] <= 'z'
}

// token is a piece of a reference: a word, or a mark.
type token struct {
	kind int
	word string // for literal
	end  int    // for open: how many tokens ahead its close is
}

const (
	literal = iota
	name    // %name
	notice  // %notice
	open    // %[
	closing // %]
)

// maxOpen is how many words a name or a notice has at most.
const maxOpen = 20

// match reports whether w is the whole text that p describes.
func match(p []token, w []word) bool {
	for i, t := range p {
		switch t.kind {
		case literal:
			if len(w) == 0 || w[0].text != t.word {
				return false
			}
			w = w[1:]
		case name, notice:
			raw := ""
			for n := 1; n <= min(maxOpen, len(w)); n++ {
				raw += w[n-1].raw
				if n < len(w) && w[n].raw == "" {
					continue // inside a run
				}
				ok := t.kind == name && isHolder(raw, false) || t.kind == notice && isNotice(raw)
				if ok && match(p[i+1:], w[n:]) {
					return true
				}
			}
			return false
		case open:
			if match(p[i+t.end+1:], w) {
				return true
			}
		}
	}
	return len(w) == 0
}

var mark = regexp.MustCompile(`%(name|notice|\[|\])`)

// tokens reads a reference.
func tokens(text string) []token {
	var out []token
	var opened []int
	add := func(text string) {
		for _, w := range words(text) {
			out = append(out, token{kind: literal, word: w.text})
		}
	}
	for {
		at := mark.FindStringIndex(text)
		if at == nil {
			add(text)
			return out
		}
		add(text[:at[0]])
		switch text[at[0]:at[1]] {
		case "%name":
			out = append(out, token{kind: name})
		case "%notice":
			out = append(out, token{kind: notice})
		case "%[":
			opened = append(opened, len(out))
			out = append(out, token{kind: open})
		case "%]":
			start := opened[len(opened)-1]
			opened = opened[:len(opened)-1]
			out[start].end = len(out) - start
			out = append(out, token{kind: closing})
		}
		text = text[at[1]:]
	}
}
