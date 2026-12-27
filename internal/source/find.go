package source

import (
	"context"
	"errors"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/farzeni/skl/internal/selector"
	"github.com/farzeni/skl/internal/vault"
)

const (
	skillFile = "SKILL.md"
	// maxSkillFile bounds the SKILL.md files a lookup reads for their name.
	maxSkillFile = 1 << 20
)

// ErrNoSkill is a path or a name with no skill in the repo.
var ErrNoSkill = errors.New("no skill")

// noSkillError says what was looked for.
type noSkillError string

func (e noSkillError) Error() string { return string(e) }

// Is makes every noSkillError match ErrNoSkill.
func (e noSkillError) Is(target error) bool { return target == ErrNoSkill }

// AmbiguousError is a name that two or more skills in the repo have.
type AmbiguousError struct {
	Name  string
	Paths []string // the folders, those in skills/ first; "" is the repo's root
}

func (e *AmbiguousError) Error() string {
	n := strconv.Itoa(len(e.Paths))
	if len(e.Paths) == 2 {
		n = "two"
	}
	list := make([]string, len(e.Paths))
	for i, p := range e.Paths {
		if list[i] = show(p); p == "" {
			list[i] = "the repo's root"
		}
	}
	return fmt.Sprintf("%s skills named %s: %s", n, show(e.Name), strings.Join(list, ", "))
}

// Find returns the folder of the skill that p means, "" for the repo's root. If
// there's no SKILL.md at p and p is one word, it names a skill: one whose folder
// or frontmatter name is that word, at any depth (docs/reference/repos.md
// "Skills inside a repo"). It returns an ErrNoSkill error, or an *AmbiguousError
// if two skills have that name.
func (k *Checkout) Find(ctx context.Context, p string) (string, error) {
	skills, err := k.skills(ctx)
	if err != nil {
		return "", err
	}
	if slices.ContainsFunc(skills, func(s entry) bool { return s.path == p }) {
		return p, nil
	}
	if !selector.ValidName(p) {
		if p == "" {
			return "", noSkillError("no " + skillFile + " at the repo's root")
		}
		return "", noSkillError("no skill at " + show(p))
	}
	skills = slices.DeleteFunc(skills, func(s entry) bool { return !nameable(s.path) })
	found, err := k.named(ctx, skills, p)
	if err != nil {
		return "", err
	}
	switch len(found) {
	case 0:
		return "", noSkillError("no skill named " + p)
	case 1:
		return found[0], nil
	}
	slices.SortStableFunc(found, func(a, b string) int {
		inSkills := func(p string) int {
			if strings.HasPrefix(p, "skills/") {
				return 0
			}
			return 1
		}
		return inSkills(a) - inSkills(b)
	})
	return "", &AmbiguousError{Name: p, Paths: found}
}

// named returns the folders of the skills with this name, by the rules a name in
// the vault follows (docs/guide/skill-sets.md "Names and clashes"): an exact
// folder name, else a folder name in another case or Unicode form, else a
// frontmatter name. Only the last one needs the SKILL.md files.
func (k *Checkout) named(ctx context.Context, skills []entry, name string) ([]string, error) {
	want := selector.Fold(name)
	matches := func(match func(entry) bool) (paths []string) {
		for _, s := range skills {
			if match(s) {
				paths = append(paths, s.path)
			}
		}
		return paths
	}
	if found := matches(func(s entry) bool { return path.Base(s.path) == name }); found != nil {
		return found, nil
	}
	if found := matches(func(s entry) bool { return selector.Fold(path.Base(s.path)) == want }); found != nil {
		return found, nil
	}
	hashes := make([]string, len(skills))
	for i, s := range skills {
		hashes[i] = s.hash
	}
	files, err := k.read(ctx, hashes, maxSkillFile)
	if err != nil {
		return nil, err
	}
	return matches(func(s entry) bool {
		// One that can't be read has no name but its folder's, as in the vault.
		fm, err := vault.ParseFrontmatter(files[s.hash])
		return err == nil && selector.Fold(fm.Name) == want
	}), nil
}

// skills returns every folder that holds a SKILL.md, with that file's hash. A
// SKILL.md that is a link or a folder is no skill.
func (k *Checkout) skills(ctx context.Context) ([]entry, error) {
	entries, err := k.list(ctx)
	if err != nil {
		return nil, err
	}
	var skills []entry
	for _, e := range entries {
		if !e.isFile() {
			continue
		}
		if e.path == skillFile {
			skills = append(skills, entry{mode: e.mode, hash: e.hash})
		} else if dir, ok := strings.CutSuffix(e.path, "/"+skillFile); ok {
			skills = append(skills, entry{mode: e.mode, hash: e.hash, path: dir})
		}
	}
	return skills, nil
}

// nameable reports whether the lookup may return this folder: none of its parts
// is hidden, and the path can be typed, printed and read back as a reference.
func nameable(dir string) bool {
	if dir == "" {
		return true
	}
	for part := range strings.SplitSeq(dir, "/") {
		if strings.HasPrefix(part, ".") || strings.HasPrefix(part, "@") || strings.Contains(part, "#") ||
			!printable(part) || strings.ContainsFunc(part, unicode.IsSpace) {
			return false
		}
	}
	return true
}

func printable(s string) bool {
	return utf8.ValidString(s) && !strings.ContainsFunc(s, func(r rune) bool { return !unicode.IsPrint(r) })
}

// show is a name from someone else's repo as an error can print it: quoted if it
// holds something a terminal would act on.
func show(s string) string {
	if printable(s) {
		return s
	}
	return strconv.QuoteToGraphic(s)
}
