package load

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/farzeni/skl/internal/config"
	"github.com/farzeni/skl/internal/resolve"
	"github.com/farzeni/skl/internal/state"
)

func (f *fixture) inspect(t *testing.T, current []state.Copy, skills ...resolve.Skill) *Inspection {
	t.Helper()
	got, err := Inspect(t.Context(), Input{
		Result: result(t, skills...), Current: current, Targets: []config.Target{config.Claude}, HomeRoot: f.home,
	})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// getting-started.md: "changed means your edits to pr-review aren't in the vault
// yet", and undoing the edit undoes it.
func TestInspectChanged(t *testing.T) {
	f := newFixture(t)
	skill := f.a
	current := f.load(t, skill)
	file := filepath.Join(f.skills(), "a", "SKILL.md")
	before, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}

	got := f.inspect(t, current, skill)
	want := []Loaded{{Name: "a", Skill: "g/a"}}
	if !slices.Equal(got.Loaded, want) {
		t.Fatalf("Loaded = %+v, want %+v", got.Loaded, want)
	}

	write(t, file, "edited\n", 0o644)
	want[0].Changed = true
	if got := f.inspect(t, current, skill); !slices.Equal(got.Loaded, want) {
		t.Errorf("edited: Loaded = %+v", got.Loaded)
	}

	write(t, file, string(before), 0o644)
	want[0].Changed = false
	if got := f.inspect(t, current, skill); !slices.Equal(got.Loaded, want) {
		t.Errorf("edit undone: Loaded = %+v", got.Loaded)
	}
}

func TestInspectGoneOnlyIfStillWanted(t *testing.T) {
	f := newFixture(t)
	skill := f.a
	current := f.load(t, skill)
	if err := os.RemoveAll(filepath.Join(f.skills(), "a")); err != nil {
		t.Fatal(err)
	}
	got := f.inspect(t, current, skill)
	if len(got.Loaded) != 0 || len(got.Gone) != 1 || got.Gone[0].Name != "a" {
		t.Errorf("wanted: %+v", got)
	}
	if got := f.inspect(t, current); len(got.Gone) != 0 {
		t.Errorf("no longer wanted: Gone = %+v", got.Gone)
	}
}

// skill-sets.md: "skl status keeps listing it as skipped until the name is free",
// once: a skipped skill's folder isn't repeated under "not in your vault".
func TestInspectForeign(t *testing.T) {
	f := newFixture(t)
	skills := f.skills()
	write(t, filepath.Join(skills, "a", "SKILL.md"), "---\nname: x\n---\n", 0o644)
	write(t, filepath.Join(skills, "mine", "SKILL.md"), "---\nname: mine\n---\n", 0o644)
	write(t, filepath.Join(skills, "mine-workspace", "notes.md"), "x", 0o644)
	write(t, filepath.Join(skills, ".hidden", "SKILL.md"), "x", 0o644)
	write(t, filepath.Join(skills, "README.md"), "x", 0o644)
	target := t.TempDir()
	write(t, filepath.Join(target, "SKILL.md"), "---\nname: linked\n---\n", 0o644)
	if err := os.Symlink(target, filepath.Join(skills, "linked")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(skills, "nowhere"), filepath.Join(skills, "dangling")); err != nil {
		t.Fatal(err)
	}

	got := f.inspect(t, nil, f.a)
	if !slices.Equal(got.Foreign, []string{"linked", "mine"}) {
		t.Errorf("Foreign = %q", got.Foreign)
	}
	if len(got.Skipped) != 1 || filepath.Base(got.Skipped[0].Path) != "a" {
		t.Errorf("Skipped = %+v", got.Skipped)
	}
	if !slices.Equal(got.Dirs, []string{skills}) {
		t.Errorf("Dirs = %q", got.Dirs)
	}
}

// What state.json lists comes first, in its order; a copy it doesn't list follows.
func TestInspectOrder(t *testing.T) {
	f := newFixture(t)
	a, b := f.a, f.b
	current := f.load(t, a, b)
	slices.Reverse(current)
	write(t, filepath.Join(f.skills(), "zzz", manifestFile), "source = \"old/zzz\"\n", 0o644)
	got := f.inspect(t, current, b, a)
	var names []string
	for _, l := range got.Loaded {
		names = append(names, l.Name)
	}
	if want := []string{current[0].Name, current[1].Name, "zzz"}; !slices.Equal(names, want) {
		t.Errorf("order = %q, want %q", names, want)
	}
}

// skill-sets.md "Skills skl didn't create": "With the agents target, skl skips its own
// copy for such a folder the same way, and warns ... only when the contents differ."
// What's compared is the skill that would have loaded there.
func TestSkipSame(t *testing.T) {
	const theirs = "---\nname: x\n---\n"
	x := resolve.Skill{Group: "o", Folder: "x"}
	other := resolve.Skill{Group: "o", Folder: "a"}
	named := resolve.Skill{Group: "g", Folder: "b", Name: "x"}
	for _, tt := range []struct {
		name   string
		target config.Target
		folder string // someone else's, holding theirs
		vault  string // the vault skill that holds theirs too
		skills []resolve.Skill
		want   map[string]bool // each skipped skill → Same
	}{
		{"same", config.Agents, "a", "g/a", []resolve.Skill{{Group: "g", Folder: "a"}}, map[string]bool{"g/a": true}},
		{"other contents", config.Agents, "a", "o/a", []resolve.Skill{{Group: "g", Folder: "a"}}, map[string]bool{"g/a": false}},
		{"the claude target always warns", config.Claude, "a", "g/a", []resolve.Skill{{Group: "g", Folder: "a"}}, map[string]bool{"g/a": false}},
		{"the winner is the same", config.Agents, "a", "o/a", []resolve.Skill{{Group: "g", Folder: "a"}, other}, map[string]bool{"g/a": true, "o/a": true}},
		{"only the loser is the same", config.Agents, "a", "g/a", []resolve.Skill{{Group: "g", Folder: "a"}, other}, map[string]bool{"g/a": true, "o/a": false}},
		{"another skill needs the folder's other name", config.Agents, "a", "g/b", []resolve.Skill{{Group: "g", Folder: "a"}, named}, map[string]bool{"g/a": false, "g/b": true}},
		{"no vault folder to compare", config.Agents, "x", "g/a", []resolve.Skill{x}, map[string]bool{"o/x": false}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			write(t, filepath.Join(f.vault, "o/a/SKILL.md"), "other\n", 0o644)
			write(t, filepath.Join(f.vault, tt.vault, "SKILL.md"), theirs, 0o644)
			write(t, filepath.Join(SkillsDir(f.home, tt.target), tt.folder, "SKILL.md"), theirs, 0o644)
			in := Input{Vault: f.vault, Result: result(t, tt.skills...), Targets: []config.Target{tt.target}, HomeRoot: f.home}
			plan, err := Compute(t.Context(), in)
			if err != nil {
				t.Fatal(err)
			}
			seen, err := Inspect(t.Context(), in)
			if err != nil {
				t.Fatal(err)
			}
			for by, skips := range map[string][]Skip{"Compute": plan.Skipped, "Inspect": seen.Skipped} {
				got := map[string]bool{}
				for _, s := range skips {
					got[s.Skill.String()] = s.Same
				}
				if !maps.Equal(got, tt.want) {
					t.Errorf("%s: %v, want %v", by, got, tt.want)
				}
			}
			if len(seen.Foreign) != 0 {
				t.Errorf("Foreign = %q", seen.Foreign)
			}
		})
	}
}

// Without the agents target, ~/.agents/skills is only looked at for the warning: one
// skl can't read, or that is no folder, doesn't stop the report.
func TestInspectHiddenUnreadable(t *testing.T) {
	f := newFixture(t)
	current := f.load(t, f.a)
	write(t, SkillsDir(f.home, config.Agents), "a file", 0o644)
	if got := f.inspect(t, current, f.a); len(got.Hidden) != 0 || len(got.Loaded) != 1 {
		t.Errorf("%+v", got)
	}
}
