package source

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/farzeni/skl/internal/load"
)

// docs/reference/repos.md "Skills inside a repo".
func TestFind(t *testing.T) {
	w := newWorld(t)
	w.skill("skills/pdf", "pdf")
	w.skill("skills/reader", "Reading")
	w.skill("a/b/c/deep", "deep")
	w.skill("skills/v1.2", "dotted")
	w.skill("my skills/spaced", "spaced")
	w.skill("skills/.hidden", "hidden-name")
	w.skill(".github/secret", "secret")
	w.skill("tools/csv", "pdf") // a frontmatter name loses to a folder name
	w.skill("x/Résumé", "x1")
	w.skill("x/UP", "x2")
	w.skill("y/up", "x3")
	w.skill("one/dup", "x4")
	w.skill("skills/dup", "x5")
	w.skill("two/dup", "x6")
	w.skill("one/twin", "x7")
	w.skill("skills/twin", "x8")
	w.skill("n/one", "shared")
	w.skill("n/two", "Shared")
	w.write("skills/broken/SKILL.md", "no frontmatter")
	w.write("skills/huge/SKILL.md", "---\nname: huge-name\n---\n"+strings.Repeat("x", maxSkillFile))
	w.write("skills/empty/README.md", "x")
	w.write("skills/folder/SKILL.md/x", "x")
	w.skill("top", "x9")
	w.skill("skills/top", "x10")
	w.push()
	k := w.fetch("")

	tests := []struct {
		name, path, want string
	}{
		{"as given", "skills/pdf", "skills/pdf"},
		{"as given, outside the grammar", "skills/v1.2", "skills/v1.2"},
		{"a folder", "pdf", "skills/pdf"},
		{"a folder in another case", "PDF", "skills/pdf"},
		{"a folder in another form", "re\u0301sume\u0301", "x/Résumé"},
		{"an exact folder first", "up", "y/up"},
		{"a frontmatter name", "reading", "skills/reader"},
		{"any depth", "deep", "a/b/c/deep"},
		{"by name, a folder outside the grammar", "dotted", "skills/v1.2"},
		{"no frontmatter", "broken", "skills/broken"},
		{"too large to read", "huge", "skills/huge"},
		{"a SKILL.md at the path wins", "top", "top"},
	}
	for _, tt := range tests {
		if got, err := k.Find(t.Context(), tt.path); err != nil || got != tt.want {
			t.Errorf("%s: Find(%q) = %q, %v, want %q", tt.name, tt.path, got, err, tt.want)
		}
	}
	// "hidden folders and names outside the grammar are skipped", and so is what
	// isn't a skill.
	for _, p := range []string{
		"hidden-name", "secret", ".hidden", "spaced", "v1.2", "huge-name", "empty", "folder", "nope", "",
		"skills/PDF", "wrong/pdf", "skills", "../pdf", "/pdf", "-pdf", "skills/pdf/",
	} {
		if got, err := k.Find(t.Context(), p); !errors.Is(err, ErrNoSkill) {
			t.Errorf("Find(%q) = %q, %v, want ErrNoSkill", p, got, err)
		}
	}
	// "If two skills in the repo have that name, skl stops and lists both paths"
	for name, want := range map[string]string{
		"twin":   "two skills named twin: skills/twin, one/twin",
		"dup":    "3 skills named dup: skills/dup, one/dup, two/dup",
		"Up":     "two skills named Up: x/UP, y/up",
		"shared": "two skills named shared: n/one, n/two",
	} {
		_, err := k.Find(t.Context(), name)
		if ae, ok := errors.AsType[*AmbiguousError](err); !ok || err.Error() != want || ae.Name != name {
			t.Errorf("Find(%q) = %v, want %q", name, err, want)
		}
	}
}

// A name no folder has reads every SKILL.md: in one fetch, not one for each.
func TestNamesComeInOneFetch(t *testing.T) {
	w := newWorld(t)
	for _, n := range []string{"a", "b", "c", "d", "e"} {
		w.skill("skills/"+n, "name-"+n)
	}
	w.push()
	k := w.fetch("")
	trace := filepath.Join(w.home, "trace")
	t.Setenv("GIT_TRACE", trace)
	if p, err := k.Find(t.Context(), "name-c"); err != nil || p != "skills/c" {
		t.Fatalf("Find = %q, %v", p, err)
	}
	fetches := 0
	for line := range strings.Lines(read(t, trace)) {
		if strings.Contains(line, "built-in: git") && strings.Contains(line, " fetch ") {
			fetches++
		}
	}
	if fetches != 1 {
		t.Errorf("%d fetches, want 1:\n%s", fetches, read(t, trace))
	}
}

// docs/reference/repos.md: "If the whole repo is one skill, end the reference
// with //".
func TestWholeRepo(t *testing.T) {
	w := newWorld(t)
	w.skill("", "pdf")
	w.write("docs/a/b.md", "b")
	w.skill("extra", "extra")
	w.push()
	k := w.fetch("")
	for _, p := range []string{"", "pdf"} {
		if got, err := k.Find(t.Context(), p); err != nil || got != "" {
			t.Errorf("Find(%q) = %q, %v, want the root", p, got, err)
		}
	}
	w.folder("", "extra")
	if f := w.folder("", ""); read(t, f.Dir, "docs/a/b.md") != "b" {
		t.Error("the root isn't whole")
	}
	w.folder("", "extra")
}

// A checkout holds the commit's bytes, whatever the repo's attributes and the
// user's git config say, and runs nothing.
func TestCheckoutIsInert(t *testing.T) {
	w := newWorld(t)
	ran := filepath.Join(w.home, "ran")
	hooks := filepath.Join(w.home, "hooks")
	if err := os.MkdirAll(hooks, 0o755); err != nil {
		t.Fatal(err)
	}
	w.skill("pdf", "pdf")
	w.write("pdf/run.sh", "echo $Id$\n")
	if err := os.Chmod(filepath.Join(w.work, "pdf/run.sh"), 0o755); err != nil {
		t.Fatal(err)
	}
	w.write("pdf/crlf.txt", "a\r\nb\n")
	w.write(".gitattributes", "*.md text eol=crlf\n*.sh ident filter=evil\n")
	w.write("pdf/.gitattributes", "* filter=evil\n")
	if err := os.Symlink("run.sh", filepath.Join(w.work, "pdf/link")); err != nil {
		t.Fatal(err)
	}
	w.push()
	for _, h := range []string{"post-checkout", "reference-transaction", "post-index-change"} {
		if err := os.WriteFile(filepath.Join(hooks, h), []byte("#!/bin/sh\necho "+h+" >>"+ran+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	w.config("core.hooksPath", hooks)
	w.config("filter.evil.smudge", "echo filter >>"+ran+"; cat")
	w.config("core.autocrlf", "true")
	w.config("core.fsmonitor", filepath.Join(hooks, "post-checkout"))
	w.config("submodule.recurse", "true")
	w.config("core.symlinks", "false")
	w.config("core.fileMode", "false")
	w.config("core.preferSymlinkRefs", "true")
	w.config("core.eol", "crlf")
	// What git sets for an skl that an alias runs under git -c, as git itself sets it.
	params := w.git(w.home, "-c", "core.symlinks=false", "-c", "core.hooksPath="+hooks, "-c", "core.autocrlf=true",
		"-c", `alias.x=!printf %s "$GIT_CONFIG_PARAMETERS"`, "x")
	if !strings.Contains(params, hooks) {
		t.Fatalf("git handed over %q", params)
	}
	t.Setenv("GIT_CONFIG_PARAMETERS", params)
	w.folder("", "pdf")
	f := w.folder("", "pdf") // again, on a clone made under these settings
	if exists(ran) {
		t.Errorf("something ran: %s", read(t, ran))
	}
	if to, err := os.Readlink(filepath.Join(f.Dir, "link")); err != nil || to != "run.sh" {
		t.Errorf("link → %q, %v", to, err)
	}
}

// What a copy can't keep as it is stops before anything is on disk.
func TestFolderRefuses(t *testing.T) {
	w := newWorld(t)
	w.skill("ok", "ok")
	w.push()
	md, x := w.blob("---\nname: x\n---\n"), w.blob("x")
	skill := "100644 blob " + md + "\tSKILL.md\n"
	link := func(name, to string) string { return "120000 blob " + w.blob(to) + "\t" + name + "\n" }
	sub := func(name, entries string) string { return "040000 tree " + w.subtree(entries) + "\t" + name + "\n" }

	outside := "s/l links outside the skill's folder"
	tests := []struct{ name, entries, want string }{
		{"absolute", link("l", "/etc/passwd"), outside},
		{"up", link("l", "../ok/SKILL.md"), outside},
		{"far up", link("l", "../../../../../config.toml"), outside},
		{"up after a name", link("l", "deep/../../x"), outside},
		{
			"up after a link", // up/../.. leaves the folder, though its text looks like it doesn't
			sub("d", sub("e", link("up", "../..")+link("x", "up/../.."))), "s/d/e/x links outside the skill's folder",
		},
		{"into .git", link("l", "a/.Git/config"), outside},
		{"huge target", link("l", strings.Repeat("a/", 4000)), outside},
		{"nested", sub("d", link("l", "../../x")), "s/d/l links outside the skill's folder"},
		{"submodule", "160000 commit " + strings.Repeat("a", 40) + "\tm\n", "s/m is a git submodule"},
		{"case", "100644 blob " + x + "\ta.md\n100644 blob " + x + "\tA.md\n", "s/a.md and s/A.md are one name on some disks"},
		{"form", "100644 blob " + x + "\t\u00e9\n100644 blob " + x + "\te\u0301\n", "s/\u00e9 and s/e\u0301 are one name on some disks"},
		{"a link and a folder", link("D", "e") + sub("d", "100644 blob "+x+"\tf\n"), "s/d and s/D are one name on some disks"},
		{"fine", link("l", "./d/f") + sub("d", "100644 blob "+x+"\tf\n"+link("up", "../SKILL.md")+link("top", "..")), ""},
	}
	for _, tt := range tests {
		w.tree(sub("s", skill+tt.entries))
		_, err := w.fetch("").Folder(t.Context(), "s")
		if tt.want == "" {
			if err != nil {
				t.Errorf("%s: %v", tt.name, err)
			}
			continue
		}
		if ee, ok := errors.AsType[*EntryError](err); !ok || ee.Error() != tt.want {
			t.Errorf("%s: %v, want %q", tt.name, err, tt.want)
		}
	}
	if exists(w.cache, "local", w.home, "remotes/agent-skills/.git/tree/s/l") != true {
		t.Error("the last, fine folder isn't checked out")
	}

	// The folders above count too: on a disk that ignores case they'd be merged.
	w.tree(sub("S", sub("p", skill)) + sub("s", sub("p", skill)))
	if _, err := w.fetch("").Folder(t.Context(), "s/p"); err == nil || err.Error() != "S and s are one name on some disks" {
		t.Errorf("clashing parents: %v", err)
	}
	// A path that goes through a link is no path in the repo.
	w.tree(link("etc", "/etc") + sub("s", link("SKILL.md", "/etc/passwd")) + sub("t", skill))
	k := w.fetch("")
	if paths := pathsOf(must(k.skills(t.Context()))); !slices.Equal(paths, []string{"t"}) {
		t.Errorf("skills = %q", paths)
	}
	for _, p := range []string{"s", "etc", "..", "../..", "t/..", "", ".git"} {
		if _, err := k.Folder(t.Context(), p); !errors.Is(err, ErrNoSkill) {
			t.Errorf("Folder(%q) = %v, want ErrNoSkill", p, err)
		}
	}
	// A repo with a .git folder in a commit never reaches the disk.
	w.tree(sub(".git", "100755 blob "+x+"\tconfig\n") + sub("s", skill))
	if f, err := w.fetch("").Folder(t.Context(), "s"); err == nil {
		t.Errorf("a .git folder in a commit: %+v", f)
	}
}

// Any other name in a repo is only a name: never a pattern, an option or text a
// terminal acts on.
func TestOddNames(t *testing.T) {
	w := newWorld(t)
	names := []string{"-rf", "!not", "a*b", "[x]", `q"uo\te`, "#hash", "sp ace", "é", "a\nb", "tab\tx", "--stdin"}
	for _, n := range names {
		w.skill("odd/"+n+"/pdf", "pdf")
		w.write("odd/"+n+"/pdf/"+n, "x")
	}
	w.skill("odd/axb/pdf", "pdf") // what a*b would match as a pattern
	w.push()
	k := w.fetch("")
	for _, n := range names {
		f, err := k.Folder(t.Context(), "odd/"+n+"/pdf")
		if err != nil {
			t.Errorf("%q: %v", n, err)
			continue
		}
		if got, err := load.Tree(t.Context(), f.Dir); err != nil || got != f.Tree {
			t.Errorf("%q: the files hash to %s, %v, want %s", n, got, err, f.Tree)
		}
	}
	if exists(k.clone.tree(), "odd/axb") {
		t.Error("a*b was taken for a pattern")
	}
	if got := (&EntryError{Path: "a\x1b[2J", Reason: "is odd"}).Error(); got != `"a\x1b[2J" is odd` {
		t.Errorf("an escape sequence in an error: %q", got)
	}
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}
