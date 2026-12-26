package load

import (
	"cmp"
	"context"
	"os"
	"path/filepath"
	"slices"

	"github.com/farzeni/skl/internal/config"
	"github.com/farzeni/skl/internal/resolve"
	"github.com/farzeni/skl/internal/selector"
	"github.com/farzeni/skl/internal/state"
)

// Inspection is what the skills folders hold, against what's selected: what skl
// status reports. The folders decide what's loaded, through their .skl-copy.toml,
// as they do in Compute.
type Inspection struct {
	Dirs    []string // the skills folders it read
	Loaded  []Loaded // one per skill, however many targets hold it
	Gone    []Gone
	Skipped []Skip
	Foreign []string // someone else's skills that no Skip names, sorted
	Hidden  []Hidden // by name
}

// Loaded is one loaded skill.
type Loaded struct {
	Name    string // its folder
	Skill   string // the vault skill it came from, "" if its manifest can't say
	Changed bool   // some target's copy differs from what was copied
}

// Gone is a copy state.json lists and a selector still wants, with no folder.
type Gone struct {
	Name string
	Path string
}

// Hidden is a loaded skill that opencode doesn't see: it reads ~/.agents/skills
// first, and someone else's skill there has the name and other contents.
type Hidden struct {
	Name string // the loaded skill's folder
	Path string // the other skill's folder
}

// Inspect reads the folders of every target that's configured or holds a copy. It
// changes nothing, takes no lock and needs no vault commit: only Vault, Result,
// Current, Targets and HomeRoot of in count.
func Inspect(ctx context.Context, in Input) (*Inspection, error) {
	out := &Inspection{}
	loaded := map[Loaded]bool{} // by Name and Skill, with Changed false
	foreign := map[string]bool{}
	var skippedFolders []string
	for _, t := range allTargets(in.Targets, in.Current) {
		dir := SkillsDir(in.HomeRoot, t)
		out.Dirs = append(out.Dirs, dir)
		h, err := scan(dir)
		if err != nil {
			return nil, err
		}
		for _, c := range h.copies {
			tree, err := Tree(ctx, filepath.Join(dir, c.folder))
			if err != nil {
				return nil, err
			}
			key := Loaded{Name: c.folder, Skill: c.manifest.Source}
			loaded[key] = loaded[key] || tree != c.manifest.Tree
		}
		for _, name := range h.others {
			if isSkill(filepath.Join(dir, name)) {
				foreign[name] = true
			}
		}
		wanted := map[string]bool{}
		if slices.Contains(in.Targets, t) {
			res, skipped, err := h.skipping(ctx, in, t, dir)
			if err != nil {
				return nil, err
			}
			out.Skipped = append(out.Skipped, skipped...)
			for _, sk := range skipped {
				skippedFolders = append(skippedFolders, filepath.Base(sk.Path))
			}
			for _, s := range res.Skills {
				wanted[s.String()] = true
			}
		}
		out.Gone = append(out.Gone, gone(in.Current, t, dir, h, wanted)...)
	}
	for key, changed := range loaded {
		key.Changed = changed
		out.Loaded = append(out.Loaded, key)
	}
	sortLoaded(out.Loaded, in.Current)
	for name := range foreign {
		if !slices.Contains(skippedFolders, name) {
			out.Foreign = append(out.Foreign, name)
		}
	}
	slices.Sort(out.Foreign)
	var err error
	out.Hidden, err = hidden(ctx, in)
	return out, err
}

// hidden is the skills in the claude target that someone else's skill hides from
// opencode. With the agents target there is nothing to add: skl's copy is there, or
// a Skip says why it isn't.
func hidden(ctx context.Context, in Input) ([]Hidden, error) {
	if slices.Contains(in.Targets, config.Agents) {
		return nil, nil
	}
	claudeDir, agentsDir := SkillsDir(in.HomeRoot, config.Claude), SkillsDir(in.HomeRoot, config.Agents)
	loaded, err := scan(claudeDir)
	if err != nil {
		return nil, err
	}
	agents, err := scan(agentsDir)
	if err != nil {
		return nil, nil //nolint:nilerr // not a target: a folder no one can read hides nothing
	}
	var out []Hidden
	for _, c := range loaded.copies {
		ours := filepath.Join(claudeDir, c.folder)
		name, _ := readName(ours) // without one, the folder is its only name
		f, ok := agents.foreignFor(resolve.Skill{Folder: c.folder, Name: name})
		path := filepath.Join(agentsDir, f)
		if !ok || !isSkill(path) || sameFolder(ours, path) {
			continue
		}
		same, err := sameAsVault(ctx, path, in.Vault, c.manifest.Source)
		if err != nil {
			return nil, err
		}
		if !same {
			out = append(out, Hidden{Name: c.folder, Path: path})
		}
	}
	return out, nil
}

// sameFolder reports whether two paths are one folder, through links.
func sameFolder(a, b string) bool {
	ai, aerr := os.Stat(a)
	bi, berr := os.Stat(b)
	return aerr == nil && berr == nil && os.SameFile(ai, bi)
}

// gone is what t should hold by state.json, and a selector still wants, with
// nothing at its name. A name someone else's skill took is a Skip, not this.
func gone(current []state.Copy, t config.Target, dir string, h held, wanted map[string]bool) []Gone {
	var out []Gone
	for _, cp := range current {
		name := selector.Fold(cp.Name)
		_, owned := h.owned[name]
		_, other := h.foreign[name]
		if cp.Target == t && !owned && !other && wanted[cp.Skill] {
			out = append(out, Gone{Name: cp.Name, Path: filepath.Join(dir, cp.Name)})
		}
	}
	return out
}

// isSkill reports whether a folder someone else made is a skill: it holds a
// SKILL.md, through a link or not. A work folder next to a skill isn't one.
func isSkill(path string) bool {
	info, err := os.Stat(filepath.Join(path, "SKILL.md"))
	return err == nil && info.Mode().IsRegular()
}

// sortLoaded puts what state.json lists first, in its order, which is the order
// the selectors chose; the rest follow by name.
func sortLoaded(loaded []Loaded, current []state.Copy) {
	rank := func(l Loaded) int {
		i := slices.IndexFunc(current, func(c state.Copy) bool { return c.Name == l.Name && c.Skill == l.Skill })
		if i < 0 {
			return len(current)
		}
		return i
	}
	slices.SortFunc(loaded, func(a, b Loaded) int {
		return cmp.Or(cmp.Compare(rank(a), rank(b)), cmp.Compare(a.Name, b.Name), cmp.Compare(a.Skill, b.Skill))
	})
}
