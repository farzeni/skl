package license

import (
	"regexp"
	"strings"
	"sync"
	"unicode"
)

// A license's name or a condition can have the shape of a holder's name: "Acme,
// GPLv3", "Acme, Commercial Use Prohibited". So a notice or a name that holds
// one of the words below makes the text unknown. An unlucky name only makes skl
// ask.
//
// These lists are the end point, on purpose. A few words that look like a name
// and hold none of these, such as "Copyright 2026 Acme, Hobby Projects", are read
// as a holder.

// stems match anywhere in the text, spaces and punctuation left out: each is too
// long, or too odd, to turn up in a name.
var stems = regexp.MustCompile(`gpl|licen[sc]|copyleft|commonsclause|creativecommons|polyform|` +
	`commercial|noncomm|prohibit|restrict|forbid|exclusiv|exclud|proprietar|permiss|permit|` +
	`educat|evaluat|personaluse|redistribut|training`)

// starts match the start of a word. "NoAI" and "no-ai" are two words.
var starts = regexp.MustCompile(`^(permi|research)`)

// terms match a whole word.
var terms = wordSet(`
	agree agreement allow allowed allows ask cannot condition conditions confidential consent contact denied deny derivative
	derivatives distribute distributed distribution eula except expire expires fee for grant granted if
	internal is may modify must nc nd never no noai non nonfree nonprofit not only paid pay private provided
	purpose purposes require required requires sa sell shall should subject terms to train trained trains under unless until use
	used without written`)

// ccName is a Creative Commons license in one word: CC, CCBYNC, BY-NC-SA.
var ccName = regexp.MustCompile(`^(cc(by)?|by(nc|nd|sa))(nc|nd|sa)*$`)

// alsoNames are the only exceptions: SPDX ids, or families of ids, of one word
// that are holders too, or plain words. They count as a license only as part of
// a longer id or with a number: "MIT-CMU", "Apache2".
var alsoNames = wordSet(`
	adacore adobe advanced amd any apache app barr bitstream bittorrent blessing boehm borceux brian buddy cal
	caldera cern check cmu community condor cornell crossword cube curl dec doc docbook esa fair ferguson freebsd
	furuseth game generic glide graphics gutmann hp hyphen ibm icu iec info inner intel ipa iso jam jasper jpl
	json kastrup knuth lal linux loop lucida mackerras magaz martin mcphee mit multics naist nasa naumen net nicta
	nist nokia openssl openvision pixar plexus postgresql python php rsa ruby sax sendmail sgi sl sleepycat sofa
	spencer sun symlinks tcl tcp tmate torque tu ubuntu ucar ucl umich unicode vim vixie watcom widget wordnet
	xerox zed zend zimbra`)

// families are the first parts of the SPDX ids: gpl, osl, elastic. The list is
// the one in spdx/, so nothing is looked up when skl runs.
var families = sync.OnceValue(func() map[string]bool {
	set := map[string]bool{}
	for id := range lists().licenses {
		family, _, _ := strings.Cut(id, "-")
		for _, f := range []string{family, strings.TrimRight(family, "0123456789.")} { // x11, 0bsd
			if len(f) > 1 {
				set[f] = true
			}
		}
	}
	return set
})

// wholeIDs are the SPDX ids as squash leaves them, and the same without digits:
// unicodedfs2016 and unicodedfs.
var wholeIDs = sync.OnceValue(func() map[string]bool {
	set := map[string]bool{}
	for id := range lists().licenses {
		set[squash(id)] = true
		if bare := letters(id); len(bare) > 2 {
			set[bare] = true
		}
	}
	return set
})

// isID reports whether a word is an SPDX id, whatever its case, hyphens and
// punctuation, and not one of alsoNames.
func isID(word string) bool {
	w := squash(word)
	return wholeIDs()[w] && !alsoNames[w]
}

func wordSet(list string) map[string]bool {
	set := map[string]bool{}
	for w := range strings.FieldsSeq(list) {
		set[w] = true
	}
	return set
}

var (
	version  = regexp.MustCompile(`(^|[^A-Za-z]|[A-Z])[vV][0-9]|[0-9]\.[0-9]`) // GPLv3, 3.0
	numbered = regexp.MustCompile(`([a-z]+)-?[0-9]`)                           // apache2, mit-0
)

// hasTerm reports whether a notice or a name holds a license's name or a word
// of a condition, also inside a URL, an email or a joined word.
func hasTerm(text string) bool {
	if stems.MatchString(letters(text)) {
		return true
	}
	for field := range strings.FieldsSeq(text) {
		if version.MatchString(field) || ccName.MatchString(letters(field)) || isID(field) {
			return true
		}
		// The parts of a URL or an email, then those of a name with hyphens.
		for _, part := range strings.FieldsFunc(field, func(r rune) bool { return !isAlnum(r) && r != '-' }) {
			if isID(part) {
				return true
			}
			for w := range strings.SplitSeq(strings.ToLower(part), "-") {
				if families()[w] && !alsoNames[w] {
					return true
				}
			}
		}
		for _, m := range numbered.FindAllStringSubmatch(strings.ToLower(field), -1) {
			if families()[strings.TrimSuffix(m[1], "v")] {
				return true
			}
		}
		for _, run := range strings.FieldsFunc(field, func(r rune) bool { return !unicode.IsLetter(r) }) {
			for _, w := range append(splitCase(run), strings.ToLower(run)) {
				if terms[w] || starts.MatchString(w) || families()[w] && !alsoNames[w] {
					return true
				}
			}
		}
	}
	return false
}

func isAlnum(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) }

// squash returns only the letters and digits of a text, in lower case.
func squash(text string) string {
	return strings.Map(func(r rune) rune {
		if !isAlnum(r) {
			return -1
		}
		return unicode.ToLower(r)
	}, text)
}

// letters returns only the letters of a text, in lower case.
func letters(text string) string {
	return strings.Map(func(r rune) rune {
		if !unicode.IsLetter(r) {
			return -1
		}
		return unicode.ToLower(r)
	}, text)
}

// splitCase returns the words of a joined one, in lower case: NoAITraining is
// no, ai and training.
func splitCase(run string) []string {
	var out []string
	r := []rune(run)
	start := 0
	for i := 1; i < len(r); i++ {
		up := unicode.IsUpper(r[i])
		if up && !unicode.IsUpper(r[i-1]) || up && i+1 < len(r) && unicode.IsLower(r[i+1]) {
			out = append(out, strings.ToLower(string(r[start:i])))
			start = i
		}
	}
	return append(out, strings.ToLower(string(r[start:])))
}
