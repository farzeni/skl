package license

import (
	"cmp"
	_ "embed" // the SPDX ids
	"slices"
	"strings"
	"sync"
)

// expr is an SPDX license expression: a license, or op over parts.
type expr struct {
	id    string // a license as listed, with "+" or " WITH <exception>" if given
	op    string // "", "AND" or "OR"
	parts []expr // two or more, none with the same op
}

// maxExpr bounds what parse reads: a repo can put anything in a license field.
const maxExpr = 1000

// parse reads an SPDX id or expression. Every id must be on the SPDX lists, or
// "Proprietary" would pass for one; so a LicenseRef-, which only its author can
// explain, isn't read either. Ids match in any case and come out as listed.
func parse(s string) (expr, bool) {
	if len(s) > maxExpr {
		return expr{}, false
	}
	p := parser{words: strings.Fields(strings.NewReplacer("(", " ( ", ")", " ) ").Replace(s))}
	e, ok := p.list("OR")
	return e, ok && len(p.words) == 0
}

type parser struct{ words []string }

// take drops the next word if it is w. Operators are upper case, or lower case
// since SPDX 3.
func (p *parser) take(w string) bool {
	if len(p.words) == 0 || (p.words[0] != w && p.words[0] != strings.ToLower(w)) {
		return false
	}
	p.words = p.words[1:]
	return true
}

// list reads parts joined by op. AND binds tighter than OR.
func (p *parser) list(op string) (expr, bool) {
	next := p.license
	if op == "OR" {
		next = func() (expr, bool) { return p.list("AND") }
	}
	var parts []expr
	for {
		e, ok := next()
		if !ok {
			return expr{}, false
		}
		parts = append(parts, e)
		if !p.take(op) {
			return join(op, parts), true
		}
	}
}

func (p *parser) license() (expr, bool) {
	if p.take("(") {
		e, ok := p.list("OR")
		return e, ok && p.take(")")
	}
	if len(p.words) == 0 {
		return expr{}, false
	}
	name, plus := strings.CutSuffix(p.words[0], "+")
	id, ok := lists().licenses[strings.ToLower(name)]
	if !ok {
		return expr{}, false
	}
	p.words = p.words[1:]
	if plus {
		id += "+"
	}
	if p.take("WITH") {
		if len(p.words) == 0 {
			return expr{}, false
		}
		exception, ok := lists().exceptions[strings.ToLower(p.words[0])]
		if !ok {
			return expr{}, false
		}
		p.words = p.words[1:]
		id += " WITH " + exception
	}
	return expr{id: id}, true
}

// join makes one expression of parts, without repeats.
func join(op string, parts []expr) expr {
	var flat []expr
	for _, e := range parts {
		inner := []expr{e}
		if e.op == op {
			inner = e.parts
		}
		for _, e := range inner {
			if !slices.ContainsFunc(flat, func(o expr) bool { return o.String() == e.String() }) {
				flat = append(flat, e)
			}
		}
	}
	if len(flat) == 1 {
		return flat[0]
	}
	return expr{op: op, parts: flat}
}

// anyOf is the choice between the licenses of several files. The permissive
// ones come first, so that it reads "MIT OR Apache-2.0" whatever the files are
// called.
func anyOf(choice []expr) expr {
	rank := func(e expr) int {
		if i := slices.Index(permissive, e.id); i >= 0 {
			return i
		}
		return len(permissive)
	}
	slices.SortStableFunc(choice, func(a, b expr) int {
		return cmp.Or(cmp.Compare(rank(a), rank(b)), cmp.Compare(a.String(), b.String()))
	})
	return join("OR", choice)
}

func (e expr) String() string {
	if e.op == "" {
		return e.id
	}
	var b strings.Builder
	for i, part := range e.parts {
		if i > 0 {
			b.WriteString(" " + e.op + " ")
		}
		if e.op == "AND" && part.op == "OR" {
			b.WriteString("(" + part.String() + ")")
		} else {
			b.WriteString(part.String())
		}
	}
	return b.String()
}

// fits reports whether e can be met with licenses that are ok.
func (e expr) fits(ok func(expr) bool) bool {
	inner := func(part expr) bool { return part.fits(ok) }
	switch {
	case ok(e):
		return true
	case e.op == "OR":
		return slices.ContainsFunc(e.parts, inner)
	case e.op == "AND":
		return !slices.ContainsFunc(e.parts, func(part expr) bool { return !inner(part) })
	}
	return false
}

//go:embed spdx/licenses.txt
var licenseList string

//go:embed spdx/exceptions.txt
var exceptionList string

type spdxLists struct{ licenses, exceptions map[string]string } // lower case → as listed

var lists = sync.OnceValue(func() spdxLists {
	index := func(list string) map[string]string {
		ids := map[string]string{}
		for id := range strings.FieldsSeq(list) {
			ids[strings.ToLower(id)] = id
		}
		return ids
	}
	return spdxLists{index(licenseList), index(exceptionList)}
})
