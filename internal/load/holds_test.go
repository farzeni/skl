package load

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/farzeni/skl/internal/config"
)

// docs/guide/skills.md "Add a skill you made": "a folder without SKILL.md that holds
// skills, since skl imports only top-level skill folders".
func TestHoldsSkills(t *testing.T) {
	home := t.TempDir()
	claude, agents := SkillsDir(home, config.Claude), SkillsDir(home, config.Agents)
	skill := func(parts ...string) {
		t.Helper()
		dir := filepath.Join(parts...)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	link := func(to, at string) {
		t.Helper()
		if err := os.Symlink(to, at); err != nil {
			t.Fatal(err)
		}
	}
	skill(claude, "tools", "a")
	skill(claude, "tools", "x", "b")
	skill(claude, "tools", "x", "b", "examples") // inside a skill
	skill(claude, "tools", ".git", "c")          // hidden
	skill(home, "elsewhere")
	link(filepath.Join(home, "elsewhere"), filepath.Join(claude, "tools", "linked"))
	link(filepath.Join(claude, "tools"), filepath.Join(claude, "tools", "loop"))
	link(filepath.Join(claude, "tools"), filepath.Join(claude, "all"))
	skill(claude, "pdf")
	skill(claude, "pdf", "nested")
	if err := os.MkdirAll(filepath.Join(claude, "workspace", "out"), 0o755); err != nil {
		t.Fatal(err)
	}
	skill(agents, "more", "d")

	both := []config.Target{config.Claude, config.Agents}
	for _, tt := range []struct {
		name    string
		targets []config.Target
		dir     string
		n       int
	}{
		{"tools", both, claude, 3},
		{"Tools", both, claude, 3}, // names ignore case, as in import
		{"all", both, claude, 3},   // the folder itself is a link
		{"pdf", both, "", 0},       // a skill, whatever it holds
		{"workspace", both, "", 0}, // holds no skill
		{"nope", both, "", 0},      // not there
		{"more", both, agents, 1},  // in the second target
		{"more", both[:1], "", 0},  // a target that isn't on
	} {
		dir, n, err := HoldsSkills(t.Context(), home, tt.targets, tt.name)
		if err != nil || dir != tt.dir || n != tt.n {
			t.Errorf("HoldsSkills(%q, %v) = %q, %d, %v; want %q, %d", tt.name, tt.targets, dir, n, err, tt.dir, tt.n)
		}
	}

	// Ctrl-C stops the walk (CONTRIBUTING.md "Context").
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, n, err := HoldsSkills(ctx, home, both, "tools"); !errors.Is(err, context.Canceled) || n != 0 {
		t.Errorf("canceled HoldsSkills = %d, %v; want 0, context.Canceled", n, err)
	}
}
