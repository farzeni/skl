package license

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The open places in a license hold a copyright notice or a holder's name. A
// condition written there would change the license, so both are read by their
// shape, and anything that isn't clearly a name makes the text unknown.

var (
	allRights = regexp.MustCompile(`(?i)(^|[\s,.])all rights reserved\.?$`)
	workBy    = regexp.MustCompile(`(?i)^((some )?portions|modifications|(original|modified) work) `)
	copyright = regexp.MustCompile(`(?i)^copyright:? `)
	sign      = regexp.MustCompile(`(?i)^(©|\(c\)) ?`)
	years     = regexp.MustCompile(`(?i)^(19|20)\d\d( ?[-–,] ?((19|20)?\d\d|present|now))*[,.]? `)
	// What templates have where a notice goes.
	unfilled = regexp.MustCompile(`(?i)^[<\[{](year|yyyy)[>\]}],? [<\[{](full ?name|owner|author|copyright holders?|name of copyright owner)[>\]}]\.?$`)
)

// isNotice reports whether a line is a copyright notice and nothing more: a
// sign, years, holders, and "All rights reserved".
func isNotice(line string) bool {
	if len(line) > maxNotice {
		return false
	}
	line = strings.Join(strings.Fields(line), " ")
	line = strings.TrimRight(strings.TrimLeft(line, "#*/>_- "), "*_ ") // a comment, or Markdown
	bare := strings.TrimRight(allRights.ReplaceAllString(line, "$1"), " ,")
	if bare == "" {
		return line != "" // only "All rights reserved."
	}
	cut := func(re *regexp.Regexp) bool {
		at := re.FindStringIndex(bare)
		if at != nil {
			bare = bare[at[1]:]
		}
		return at != nil
	}
	cut(workBy)
	hasWord := cut(copyright)
	hasSign := cut(sign)
	if !hasWord {
		hasWord = cut(copyright) // "© Copyright 2026"
	}
	if unfilled.MatchString(bare) {
		return hasWord || hasSign
	}
	hasYears := cut(years)
	// "(c)" alone may number a list, and "Copyright" alone may start a sentence.
	return (hasWord && hasSign || (hasWord || hasSign) && hasYears) && isHolder(bare, true)
}

// What a holder can be at most: "One, Two, Three and Four", each of a few words.
const (
	maxHolders   = 4
	maxNameWords = 4
	maxSmall     = 5
	maxNotice    = 300 // bytes in a notice, all of it
)

var (
	// An email, a site, a user of a code host, @user, or (example.com). A path
	// may say anything, so no other URL counts.
	contact = regexp.MustCompile(`(?i)^[<(]?((mailto:)?[\w.+-]+@[\w-]+(\.[\w-]+)+|https?://[\w-]+(\.[\w-]+)+/?|` +
		`https?://(github\.com|gitlab\.com|bitbucket\.org|codeberg\.org)/[\w-]+/?|@[\w-]+)[>)]?$|^\([a-z0-9-]+(\.[a-z]{2,})+\)$`)
	glued    = regexp.MustCompile(`(\S)(<\S+>)`)
	nameWord = regexp.MustCompile(`^\pL[\pL\pM\pN.'’_-]*$`)
	initial  = regexp.MustCompile(`^\pL\.$|^(\pL+\.){2,}$`)
	company  = regexp.MustCompile(`(?i)^(inc|ltd|llc|corp|co|gmbh|b\.v)\.?$`)
)

// small are words that names hold in lower case.
var small = wordSet(`
	al author authors by contributor contributors copyright da de den der developers di du et holder holders
	its la le maintainers members of other others owner owners project team the van various von y`)

// isHolder reports whether text names a holder, or a few, and says nothing
// else. A name is a few capitalized words, or one word in lower case, such as a
// user name. contacts allows an email or a URL after it.
func isHolder(text string, contacts bool) bool {
	if hasTerm(text) {
		return false
	}
	fields := strings.Fields(glued.ReplaceAllString(text, "$1 $2"))
	holders, names, lower, smalls := 1, 0, 0, 0
	found, closed := false, false // closed: the name is over, as after "Inc."
	next := func() {
		holders++
		names, lower, closed = 0, 0, false
	}
	for i, field := range fields {
		switch strings.ToLower(field) {
		case "#", "*", ">", "//": // the start of a line in a comment or a quote
			continue
		case "and", "or", "&", "/", "-", "–":
			next()
			continue
		}
		w := strings.Trim(field, `"“”`)
		w, comma := strings.CutSuffix(w, ",")
		w = strings.Trim(w, `'"“”`)
		if contacts && strings.Count(w, "-") <= 2 && contact.MatchString(strings.TrimSuffix(w, ".")) {
			found, closed = true, true
		} else {
			if inner, ok := strings.CutPrefix(w, "("); ok && strings.HasSuffix(inner, ")") {
				w = strings.TrimSuffix(inner, ")") // "Yuxi (Evan) You"
			}
			isCompany := company.MatchString(w)
			if bare, ok := strings.CutSuffix(w, "."); ok && !isCompany && !initial.MatchString(w) {
				if i < len(fields)-1 {
					return false // a sentence follows
				}
				w = bare
			}
			if closed || !nameWord.MatchString(w) || !isCased(w) || isNegation(w) {
				return false
			}
			first, _ := utf8.DecodeRuneInString(w)
			switch {
			case small[strings.ToLower(w)]:
				smalls++
			case unicode.IsUpper(first):
				names += 1 + strings.Count(w, "-")
			case strings.Count(w, "-") > 1:
				return false
			default:
				lower++
			}
			found, closed = true, isCompany
		}
		if names+lower > maxNameWords || (lower > 0 && names+lower > 1) || smalls > maxSmall || holders > maxHolders {
			return false
		}
		if comma {
			next()
		}
	}
	return found
}

// isCased is false for scripts without capitals, where a name and a sentence
// look alike.
func isCased(w string) bool {
	return !strings.ContainsFunc(w, func(r rune) bool {
		return unicode.IsLetter(r) && !unicode.IsUpper(r) && !unicode.IsLower(r)
	})
}

// isNegation matches "Don't" and the like.
func isNegation(w string) bool {
	return strings.HasSuffix(strings.ToLower(strings.ReplaceAll(w, "’", "'")), "n't")
}
