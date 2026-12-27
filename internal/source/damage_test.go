package source

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/farzeni/skl/internal/gitx"
)

func (w *world) gitDir() string {
	return filepath.Join(w.cache, "local", w.home, "remotes/agent-skills/.git")
}

func (w *world) packs() []string {
	w.t.Helper()
	packs, err := filepath.Glob(filepath.Join(w.gitDir(), "objects/pack/*.pack"))
	if err != nil || packs == nil {
		w.t.Fatalf("no packs: %v", err)
	}
	return packs
}

// A pack a crash emptied or cut short: skl makes the clone again. Git alone would
// fetch what the pack held over and over.
func TestDamagedPacks(t *testing.T) {
	cut := func(size int64) func(string) error {
		return func(p string) error { return errors.Join(os.Chmod(p, 0o644), os.Truncate(p, size)) }
	}
	damage := map[string]func(string) error{"gone": os.Remove, "empty": cut(0), "cut": cut(20)}
	for name, hurt := range damage {
		w := newWorld(t)
		w.c.git.Timeout = 5 * time.Second
		w.skill("skills/reader", "pdf")
		w.push()
		w.folder("", "skills/reader")
		for i := range len(w.packs()) + 1 { // each pack, then all
			t.Run(name+" "+strconv.Itoa(i), func(t *testing.T) {
				w.t = t
				if err := os.RemoveAll(w.cache); err != nil {
					t.Fatal(err)
				}
				w.folder("", "skills/reader")
				k := w.fetch("")
				packs := w.packs()
				slices.Sort(packs)
				if i < len(packs) {
					packs = packs[i : i+1]
				}
				for _, p := range packs {
					if err := hurt(p); err != nil {
						t.Fatal(err)
					}
				}
				start := time.Now()
				if p, err := k.Find(t.Context(), "pdf"); err != nil || p != "skills/reader" {
					t.Errorf("Find = %q, %v", p, err)
				}
				w.folder("", "skills/reader")
				if d := time.Since(start); d > 4*time.Second {
					t.Errorf("took %s", d)
				}
			})
		}
		w.t = t
	}
}

// docs/design/architecture.md "Fetching from remotes": "each git call times out
// after 30 seconds", also when git itself decides to fetch.
func TestSilentRemote(t *testing.T) {
	w := newWorld(t)
	w.skill("skills/pdf", "pdf")
	w.push()
	w.folder("", "skills/pdf")
	k := w.fetch("")
	// With their indexes, so only git can tell that the objects are gone.
	packs := filepath.Dir(w.packs()[0])
	if err := errors.Join(os.RemoveAll(packs), os.Mkdir(packs, 0o755)); err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0") // accepts, and never answers
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	k.clone.url = "git://" + l.Addr().String() + "/x/y"
	k.clone.git = gitx.New(nil)
	k.clone.git.Timeout = time.Second
	start := time.Now()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if _, err := k.Find(ctx, "pdf"); !errors.Is(err, gitx.ErrUnreachable) {
		t.Errorf("Find = %v, want ErrUnreachable", err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("took %s, with a timeout of 1s", d)
	}
}

// Nothing in a damaged cache makes skl return another commit, or write outside it.
func TestTamperedClone(t *testing.T) {
	w := newWorld(t)
	w.skill("pdf", "pdf")
	one := w.push()
	w.write("pdf/x", "x")
	two := w.push()
	w.folder("", "pdf")
	w.folder(one, "pdf")
	w.git(w.home, "--git-dir="+w.gitDir(), "update-ref", kept(two), one)
	if k := w.fetch(""); k.Commit != two {
		t.Errorf("a moved ref: got %s, want %s", k.Commit, two)
	}

	mine := filepath.Join(w.home, "mine")
	if err := errors.Join(os.Mkdir(mine, 0o755), os.WriteFile(filepath.Join(mine, "notes"), nil, 0o644),
		os.RemoveAll(filepath.Join(w.gitDir(), "tree")), os.Symlink(mine, filepath.Join(w.gitDir(), "tree"))); err != nil {
		t.Fatal(err)
	}
	w.folder("", "pdf")
	if entries, err := os.ReadDir(mine); err != nil || len(entries) != 1 || entries[0].Name() != "notes" {
		t.Errorf("a folder outside the cache holds %v, %v", entries, err)
	}

	// What a killed skl left goes, but not a clone being made now.
	stale, live := filepath.Join(w.cache, ".new-1"), filepath.Join(w.cache, ".new-2")
	old := time.Now().Add(-48 * time.Hour)
	if err := errors.Join(os.Mkdir(stale, 0o755), os.Mkdir(live, 0o755), os.Chtimes(stale, old, old), os.RemoveAll(w.gitDir())); err != nil {
		t.Fatal(err)
	}
	w.folder("", "pdf")
	if exists(stale) || !exists(live) {
		t.Errorf("stale kept: %v, live kept: %v", exists(stale), exists(live))
	}
}

// A repo with SHA-256 hashes has longer checksums, and its clone is as sound.
func TestSHA256Repo(t *testing.T) {
	w := newWorld(t)
	w.work, w.bare = filepath.Join(w.home, "a256"), filepath.Join(w.home, "b256")
	w.git(w.home, "init", "--quiet", "--object-format=sha256", w.work)
	w.git(w.home, "init", "--quiet", "--bare", "--object-format=sha256", w.bare)
	w.git(w.work, "remote", "add", "origin", w.bare)
	w.skill("pdf", "pdf")
	commit := w.push()
	for range 2 {
		k := w.fetch(commit)
		if f, err := k.Folder(t.Context(), "pdf"); err != nil || !exists(f.Dir, "SKILL.md") {
			t.Fatalf("Folder = %+v, %v", f, err)
		}
	}
	if n := strings.Count(w.log.String(), " clone "); n != 1 {
		t.Errorf("%d clones, want 1", n)
	}
}
