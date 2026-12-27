package license

import (
	"embed"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync"
	"unicode"
)

// Recognizing a text is all or nothing: every word must be the reference's,
// but for the places a reference leaves open. A wrong license is worse than an
// unknown one, so an added sentence, a changed word or a second license in the
// file makes it unknown.

// texts/<SPDX id>.txt are the references; texts/README.md says where they come
// from and what their marks mean.
//
//go:embed texts/*.txt
var texts embed.FS

// titles are the headings a file may have above a license whose reference
// starts below them. Any other heading makes the text unknown.
var titles = map[string][]string{
	"MIT":          {"MIT License", "The MIT License", "MIT License (MIT)", "The MIT License (MIT)", "MIT License (Expat)"},
	"MIT-0":        {"MIT No Attribution", "MIT No Attribution License", "MIT-0", "MIT No Attribution License (MIT-0)"},
	"0BSD":         {"BSD Zero Clause License", "Zero-Clause BSD", "0BSD", "BSD Zero Clause License (0BSD)"},
	"BSD-2-Clause": {"BSD 2-Clause License", "The BSD 2-Clause License", `BSD 2-Clause "Simplified" License`, "Simplified BSD License", "BSD License"},
	"BSD-3-Clause": {
		"BSD 3-Clause License", "The BSD 3-Clause License", `BSD 3-Clause "New" or "Revised" License`,
		"New BSD License", "Revised BSD License", "BSD License",
	},
	"ISC":       {"ISC License", "The ISC License", "ISC License (ISC)"},
	"Zlib":      {"zlib License", "The zlib License", "zlib/libpng license"},
	"BSL-1.0":   {"Boost Software License - Version 1.0 - August 17th, 2003", "Boost Software License 1.0 (BSL-1.0)"},
	"Unlicense": {"The Unlicense", "Unlicense"},
}

// recognize returns the license a file's text is, or false if it isn't clearly
// one that skl knows.
func recognize(text string) (expr, bool) {
	lines := strings.Split(text, "\n")
	rests := map[string][]string{} // most references cut the same head
	for _, r := range references() {
		h := cutHead(lines, r.titles)
		if rests[h.rest] == nil {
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
		w := words(line)
		isTitle := slices.ContainsFunc(titles, func(t []string) bool { return slices.Equal(t, w) })
		if len(w) > 0 && !isTitle && !isNotice(line, w) {
			h.rest = strings.Join(lines[i:], "\n")
			return h
		}
	}
	return h
}

var noticeStart = regexp.MustCompile(`(?i)^[^\pL\pN©(]*((some )?(portions |modifications |original work |modified work )?copyright\b|©|\(c\)|all rights reserved\b)`)

// isNotice reports whether a line is a copyright notice and nothing more.
func isNotice(line string, w []string) bool {
	return noticeStart.MatchString(line) && len(w) <= 25 && !slices.ContainsFunc(w, isTerm)
}

// terms are words that a name or a notice doesn't hold but a condition would.
// An unlucky name only makes a text unknown.
var terms = func() map[string]bool {
	set := map[string]bool{}
	for w := range strings.FieldsSeq(`
		agree agreement allowed ask cannot commercial condition conditions confidential consent contact
		derivative derivatives distribute distributed distribution educational evaluation except fee for
		forbidden free grant granted if internal is license licensed licenses may modify must no non noncommercial nonprofit not only paid pay permission permitted personal private
		prohibited proprietary provided purpose purposes redistribute redistribution require required
		research restricted restrictions sell shall should subject terms to under unless use used without
		written`) {
		set[w] = true
	}
	return set
}()

func isTerm(word string) bool { return terms[word] }

// sameWords are spellings that differ between copies of the same license.
var sameWords = strings.NewReplacer("non-infringement", "noninfringement", "https:", "http:")

// words returns the words of a text in lower case, without punctuation, layout,
// list numbers and the sign ©.
func words(text string) []string {
	var out []string
	for field := range strings.FieldsSeq(sameWords.Replace(strings.ToLower(text))) {
		if isListNumber(field) {
			continue
		}
		out = append(out, strings.FieldsFunc(field, func(r rune) bool {
			return !unicode.IsLetter(r) && !unicode.IsNumber(r) && !unicode.IsMark(r)
		})...)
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

type reference struct {
	id     string
	titles [][]string // in words
	body   []token
}

// token is a piece of a reference: a word, or a mark.
type token struct {
	kind int
	word string // for literal
	end  int    // for open: how many tokens ahead its close is
}

const (
	literal = iota
	name    // %name: one to maxName words, none of them a term
	open    // %[ … %]: a part that may be missing
	closing
)

const maxName = 15

// match reports whether w is the whole text that p describes.
func match(p []token, w []string) bool {
	for i, t := range p {
		switch t.kind {
		case literal:
			if len(w) == 0 || w[0] != t.word {
				return false
			}
			w = w[1:]
		case name:
			for n := 1; n <= min(maxName, len(w)) && !isTerm(w[n-1]); n++ {
				if match(p[i+1:], w[n:]) {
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

var mark = regexp.MustCompile(`%(name|\[|\])`)

// tokens reads a reference.
func tokens(text string) []token {
	var out []token
	var opened []int
	add := func(text string) {
		for _, w := range words(text) {
			out = append(out, token{kind: literal, word: w})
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

// references reads the embedded texts, once, when first needed.
var references = sync.OnceValue(func() []reference {
	files, err := texts.ReadDir("texts")
	if err != nil {
		panic(err) // embedded: it can't fail
	}
	var out []reference
	for _, f := range files {
		data, err := texts.ReadFile(path.Join("texts", f.Name()))
		if err != nil {
			panic(err)
		}
		r := reference{id: strings.TrimSuffix(f.Name(), ".txt"), body: tokens(string(data))}
		for _, t := range titles[r.id] {
			r.titles = append(r.titles, words(t))
		}
		out = append(out, r)
	}
	return out
})
