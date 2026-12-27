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
	if _, err := w.c.Fetch(t.Context(), parse(t, w.bare), ""); !errors.Is(err, ErrLink) {
		t.Errorf("tree is a link: %v, want ErrLink", err)
	}
	if entries, err := os.ReadDir(mine); err != nil || len(entries) != 1 || entries[0].Name() != "notes" {
		t.Errorf("a folder outside the cache holds %v, %v", entries, err)
	}

	// What a killed skl left goes, but not a clone being made now, nor what skl
	// didn't make.
	stale, live, other := filepath.Join(w.cache, ".new-1"), filepath.Join(w.cache, ".new-2"), filepath.Join(w.cache, ".new-3")
	old := time.Now().Add(-48 * time.Hour)
	if err := errors.Join(os.RemoveAll(w.gitDir()), os.Mkdir(stale, 0o755), os.Mkdir(live, 0o755), os.Mkdir(other, 0o755),
		os.WriteFile(filepath.Join(stale, mark), nil, 0o644), os.WriteFile(filepath.Join(live, mark), nil, 0o644),
		os.Chtimes(stale, old, old), os.Chtimes(other, old, old)); err != nil {
		t.Fatal(err)
	}
	w.folder("", "pdf")
	if exists(stale) || !exists(live) || !exists(other) {
		t.Errorf("kept: stale %v, live %v, not ours %v", exists(stale), exists(live), exists(other))
	}
}

// A repo where the clone would be, without skl's mark: skl changes nothing, whether
// the repo works or not.
func TestRepoThatIsntOurs(t *testing.T) {
	w := newWorld(t)
	w.skill("pdf", "pdf")
	w.push()
	repo := filepath.Dir(w.gitDir())
	w.git(w.home, "clone", "--quiet", w.bare, repo)
	w.git(repo, "commit", "--quiet", "--allow-empty", "-m", "not pushed")
	head := w.git(repo, "rev-parse", "HEAD")
	for _, broken := range []bool{false, true} {
		if broken {
			if err := os.Rename(filepath.Join(repo, ".git/HEAD"), filepath.Join(repo, ".git/HEAD.away")); err != nil {
				t.Fatal(err)
			}
		}
		_, err := w.c.Fetch(t.Context(), parse(t, w.bare), "")
		if !errors.Is(err, ErrNotOurs) || !strings.Contains(err.Error(), w.gitDir()) {
			t.Errorf("Fetch = %v, want ErrNotOurs", err)
		}
	}
	if err := os.Rename(filepath.Join(repo, ".git/HEAD.away"), filepath.Join(repo, ".git/HEAD")); err != nil {
		t.Fatal(err)
	}
	if got := w.git(repo, "rev-parse", "HEAD"); got != head || w.git(repo, "status", "--porcelain") != "" {
		t.Errorf("the repo changed: %s, want %s", got, head)
	}
}

// A folder swapped for a link after remove's checks and before the delete: os.Root
// still doesn't leave the cache.
func TestSwappedForALink(t *testing.T) {
	w := newWorld(t)
	w.skill("pdf", "pdf")
	w.push()
	w.folder("", "pdf")
	root, err := openRoot(w.cache)
	if err != nil {
		t.Fatal(err)
	}
	defer root.close()
	rel, err := filepath.Rel(w.cache, w.gitDir())
	if err != nil {
		t.Fatal(err)
	}
	if found, err := root.ours(rel); err != nil || !found {
		t.Fatalf("ours = %v, %v", found, err)
	}
	remotes := filepath.Join(w.cache, "local", w.home, "remotes")
	mine := filepath.Join(w.home, "mine")
	if err := errors.Join(os.Rename(remotes, mine), os.Symlink(mine, remotes)); err != nil {
		t.Fatal(err)
	}
	if err := root.discard(rel); err == nil {
		t.Error("discard went through the link")
	}
	if !exists(mine, "agent-skills/.git/HEAD") || !exists(mine, "agent-skills/.git", mark) {
		t.Error("deleted outside the cache")
	}
	if left, _ := filepath.Glob(filepath.Join(w.cache, tempPrefix+"*")); left != nil {
		t.Errorf("left behind: %v", left)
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

// A link inside the cache may lead to the user's own clones: skl leaves what's
// behind it alone. The cache itself may be a link.
func TestLinkInTheCache(t *testing.T) {
	w := newWorld(t)
	w.skill("pdf", "pdf")
	w.push()
	mine := filepath.Join(w.home, "mine")
	w.git(w.home, "clone", "--quiet", w.bare, filepath.Join(mine, "remotes/agent-skills"))
	// Marked, so that only the check for links protects it.
	if err := os.WriteFile(filepath.Join(mine, "remotes/agent-skills/.git", mark), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	local := filepath.Join(w.cache, "local")
	for link, to := range map[string]string{
		filepath.Join(local, w.home):                         mine,
		filepath.Join(local, w.home, "remotes"):              filepath.Join(mine, "remotes"),
		filepath.Join(local, w.home, "remotes/agent-skills"): filepath.Join(mine, "remotes/agent-skills"),
		w.gitDir(): filepath.Join(mine, "remotes/agent-skills/.git"),
	} {
		if err := errors.Join(os.RemoveAll(local), os.MkdirAll(filepath.Dir(link), 0o755), os.Symlink(to, link)); err != nil {
			t.Fatal(err)
		}
		if _, err := w.c.Fetch(t.Context(), parse(t, w.bare), ""); !errors.Is(err, ErrLink) || !strings.Contains(err.Error(), link) {
			t.Errorf("a link at %s: %v, want ErrLink", link, err)
		}
		if got := w.git(filepath.Join(mine, "remotes/agent-skills"), "status", "--porcelain"); got != "" {
			t.Errorf("the user's clone changed: %s", got)
		}
	}
	// To another place, still missing: nothing is written there.
	empty := filepath.Join(w.home, "empty")
	if err := errors.Join(os.RemoveAll(local), os.Mkdir(empty, 0o755), os.Symlink(empty, local)); err != nil {
		t.Fatal(err)
	}
	if _, err := w.c.Fetch(t.Context(), parse(t, w.bare), ""); !errors.Is(err, ErrLink) {
		t.Errorf("a link to an empty folder: %v, want ErrLink", err)
	}
	if entries, _ := os.ReadDir(empty); len(entries) != 0 {
		t.Errorf("written through the link: %v", entries)
	}

	if err := errors.Join(os.RemoveAll(w.cache), os.Symlink(empty, w.cache)); err != nil {
		t.Fatal(err)
	}
	w.folder("", "pdf")
	w.folder("", "pdf")

	// So may ~/.skl.
	skl := filepath.Dir(w.cache)
	if err := errors.Join(os.Rename(skl, skl+"2"), os.Symlink(skl+"2", skl)); err != nil {
		t.Fatal(err)
	}
	w.folder("", "pdf")
}
