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

// Links inside a clone's git folder: skl stops, and git writes nothing through them.
func TestLinkInTheGitFolder(t *testing.T) {
	w := newWorld(t)
	w.skill("pdf", "pdf")
	w.push()
	for _, name := range []string{"config", "objects", "objects/pack", "refs", "logs", "HEAD", "info/attributes", "refs/skl", mark} {
		if err := os.RemoveAll(w.cache); err != nil {
			t.Fatal(err)
		}
		w.folder("", "pdf")
		link, mine := filepath.Join(w.gitDir(), name), filepath.Join(t.TempDir(), "mine")
		if err := errors.Join(os.Rename(link, mine), os.Symlink(mine, link)); err != nil {
			t.Fatal(err)
		}
		before := w.git(w.home, "hash-object", "--no-filters", "--", firstFile(t, mine))
		w.write("pdf/x", name)
		w.push()
		_, err := w.c.Fetch(t.Context(), parse(t, w.bare), "")
		// A mark that is a link is no mark; the others are named as links.
		if want := map[bool]error{true: ErrNotOurs, false: ErrLink}[name == mark]; !errors.Is(err, want) {
			t.Errorf("%s: %v, want %v", name, err, want)
		} else if name != mark && !strings.Contains(err.Error(), link) {
			t.Errorf("%s: %v doesn't name it", name, err)
		}
		if after := w.git(w.home, "hash-object", "--no-filters", "--", firstFile(t, mine)); after != before {
			t.Errorf("%s: changed through the link", name)
		}
		if !exists(link) {
			t.Errorf("%s: the link is gone", name)
		}
	}
}

// firstFile is name, or the first file in it.
func firstFile(t *testing.T, name string) string {
	t.Helper()
	found := ""
	err := filepath.WalkDir(name, func(p string, d os.DirEntry, err error) error {
		if err == nil && found == "" && d.Type().IsRegular() {
			found = p
		}
		return err
	})
	if err != nil || found == "" {
		t.Fatalf("no file in %s: %v", name, err)
	}
	return found
}

// A remote in the user's git config never decides where a repo comes from. With
// origin, a commit of the other repo came back as the asked repo's.
func TestUsersRemotes(t *testing.T) {
	for _, scope := range []string{"global", "system", "include", "includeIf"} {
		for _, warm := range []bool{false, true} {
			t.Run(scope+" "+strconv.FormatBool(warm), func(t *testing.T) {
				w := newWorld(t)
				w.skill("pdf", "pdf")
				one := w.push()
				w.git(w.work, "tag", "v1")
				w.write("pdf/x", "x")
				w.push()
				// Another repo, with a commit, a branch and a tag that ours doesn't have.
				other := filepath.Join(w.home, "remotes", "other.git")
				w.git(w.home, "clone", "--quiet", "--bare", w.bare, other)
				work := filepath.Join(w.home, "other")
				w.git(w.home, "clone", "--quiet", other, work)
				if err := os.WriteFile(filepath.Join(work, "pdf/evil"), nil, 0o644); err != nil {
					t.Fatal(err)
				}
				w.git(work, "add", "--all")
				w.git(work, "commit", "--quiet", "-m", "theirs")
				w.git(work, "tag", "theirs")
				w.git(work, "tag", "--force", "v1")
				w.git(work, "push", "--quiet", "--force", "--tags", "origin", "HEAD", "HEAD:refs/heads/dev")
				theirs := w.git(work, "rev-parse", "HEAD")

				if warm {
					w.folder("", "pdf")
				}
				file := filepath.Join(w.home, ".gitconfig")
				switch scope {
				case "system":
					file = filepath.Join(w.home, "system")
					t.Setenv("GIT_CONFIG_NOSYSTEM", "0")
					t.Setenv("GIT_CONFIG_SYSTEM", file)
				case "include":
					file = filepath.Join(w.home, "included")
					w.config("include.path", file)
				case "includeIf":
					file = filepath.Join(w.home, "included")
					w.config("includeIf.gitdir:"+w.home+"/.skl/.path", file)
				}
				set := func(remote string) {
					for key, value := range map[string]string{
						"url": "file://" + other, "pushurl": "file://" + other, "fetch": "+refs/heads/*:refs/skl/*",
					} {
						w.git(w.home, "config", "-f", file, "--replace-all", "remote."+remote+"."+key, value)
					}
				}
				set("origin")
				set("file://" + w.bare) // git takes a URL for a remote's name, too
				for _, pin := range []string{"", "main", "v1", one, one[:8]} {
					if f := w.folder(pin, "pdf"); exists(f.Dir, "evil") {
						t.Errorf("pin %q: the other repo's files", pin)
					}
				}
				for _, pin := range []string{theirs, theirs[:8], "dev", "theirs"} {
					_, err := w.c.Fetch(t.Context(), parse(t, w.bare), pin)
					if _, ok := errors.AsType[*PinError](err); !ok {
						t.Errorf("pin %q, only in the other repo: %v, want a *PinError", pin, err)
					}
				}

				// The clone's own name for its remote, though nobody sets it by accident.
				cl, err := w.c.clone(parse(t, w.bare))
				if err != nil {
					t.Fatal(err)
				}
				set(cl.remote)
				for _, pin := range []string{"", theirs, theirs[:8]} {
					if _, err := w.c.Fetch(t.Context(), parse(t, w.bare), pin); !errors.Is(err, ErrRemoteConfig) {
						t.Errorf("pin %q with remote.%s set: %v, want ErrRemoteConfig", pin, cl.remote, err)
					}
				}
				if err := os.RemoveAll(w.cache); err != nil {
					t.Fatal(err)
				}
				if _, err := w.c.Fetch(t.Context(), parse(t, w.bare), ""); !errors.Is(err, ErrRemoteConfig) {
					t.Errorf("no clone yet: %v, want ErrRemoteConfig", err)
				}
				if exists(w.gitDir()) {
					t.Error("a clone from the wrong repo was kept")
				}
			})
		}
	}
}

// The user's url.<base>.insteadOf is meant to change where a repo comes from.
func TestInsteadOfIsHonored(t *testing.T) {
	w := newWorld(t)
	w.skill("pdf", "pdf")
	commit := w.push()
	w.config("url.file://"+filepath.Dir(w.bare)+"/.insteadOf", "https://github.com/someone/")
	for range 2 {
		k, err := w.c.Fetch(t.Context(), parse(t, "someone/agent-skills"), "")
		if err != nil || k.Commit != commit {
			t.Fatalf("Fetch = %+v, %v", k, err)
		}
		if _, err := k.Folder(t.Context(), "pdf"); err != nil {
			t.Error(err)
		}
	}
}

// A clone without skl's remote, such as one from before it had a name of its own.
func TestCloneWithAnotherRemote(t *testing.T) {
	w := newWorld(t)
	w.skill("pdf", "pdf")
	w.push()
	w.folder("", "pdf")
	k := w.fetch("")
	git := []string{"--git-dir=" + w.gitDir()}
	w.git(w.home, append(git, "config", "--rename-section", "remote."+k.clone.remote, "remote.origin")...)
	w.folder("", "pdf")
	// A second URL of the clone's own: git would use the first.
	w.git(w.home, append(git, "config", "--unset-all", "remote."+k.clone.remote+".url")...)
	w.git(w.home, append(git, "config", "--add", "remote."+k.clone.remote+".url", "file:///elsewhere")...)
	w.git(w.home, append(git, "config", "--add", "remote."+k.clone.remote+".url", "file://"+w.bare)...)
	w.folder("", "pdf")
	if n := strings.Count(w.log.String(), " clone "); n != 3 {
		t.Errorf("%d clones, want 3", n)
	}
}
