package source

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/farzeni/skl/internal/gitx"
	"github.com/farzeni/skl/internal/load"
	"github.com/farzeni/skl/internal/ref"
)

// world is a throwaway HOME with a repo to learn from and an empty cache.
type world struct {
	t     *testing.T
	home  string
	work  string // the author's clone
	bare  string // the repo skl fetches from
	cache string
	log   *bytes.Buffer // git's commands, as SKL_DEBUG=1 prints them
	c     *Cache
}

func newWorld(t *testing.T) *world {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir()) // on macOS it's behind a link
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(home, ".gitconfig"))
	t.Setenv("GIT_SSH_COMMAND", "")
	t.Setenv("GIT_SSH", "")
	w := &world{
		t: t, home: home, log: &bytes.Buffer{},
		work:  filepath.Join(home, "author"),
		bare:  filepath.Join(home, "remotes", "agent-skills.git"),
		cache: filepath.Join(home, ".skl", "cache"),
	}
	w.config("user.name", "Ann Author")
	w.config("user.email", "ann@example.com")
	w.config("init.defaultBranch", "main")
	w.git(home, "init", "--quiet", w.work)
	w.git(home, "init", "--quiet", "--bare", w.bare)
	w.git(w.bare, "config", "uploadpack.allowFilter", "true")
	w.git(w.work, "remote", "add", "origin", w.bare)
	debug := slog.New(slog.NewTextHandler(w.log, &slog.HandlerOptions{Level: slog.LevelDebug}))
	w.c = New(gitx.New(debug), w.cache)
	return w
}

func (w *world) git(dir string, args ...string) string {
	w.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		w.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (w *world) config(key, value string) {
	w.t.Helper()
	w.git(w.home, "config", "--global", key, value)
}

func (w *world) write(name, text string) {
	w.t.Helper()
	p := filepath.Join(w.work, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		w.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) skill(dir, name string) {
	w.t.Helper()
	w.write(filepath.Join(dir, "SKILL.md"), "---\nname: "+name+"\ndescription: x\n---\n")
}

// push commits everything and pushes it, tags included. It returns the commit.
func (w *world) push() string {
	w.t.Helper()
	w.git(w.work, "add", "--all")
	w.git(w.work, "commit", "--quiet", "--allow-empty", "-m", "change")
	w.git(w.work, "push", "--quiet", "--tags", "origin", "HEAD")
	return w.git(w.work, "rev-parse", "HEAD")
}

// tree pushes a commit whose root tree has exactly these entries, in mktree's
// form, for what a normal work tree can't hold.
func (w *world) tree(entries string) {
	w.t.Helper()
	cmd := exec.Command("git", "mktree", "--missing")
	cmd.Dir, cmd.Stdin = w.work, strings.NewReader(entries)
	out, err := cmd.Output()
	if err != nil {
		w.t.Fatal(err)
	}
	commit := w.git(w.work, "commit-tree", "-m", "made", strings.TrimSpace(string(out)))
	w.git(w.work, "push", "--quiet", "--force", "origin", commit+":refs/heads/main")
}

func (w *world) blob(text string) string {
	w.t.Helper()
	p := filepath.Join(w.home, "blob")
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		w.t.Fatal(err)
	}
	return w.git(w.work, "hash-object", "-w", p)
}

func (w *world) subtree(entries string) string {
	w.t.Helper()
	cmd := exec.Command("git", "mktree", "--missing")
	cmd.Dir, cmd.Stdin = w.work, strings.NewReader(entries)
	out, err := cmd.Output()
	if err != nil {
		w.t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}

func parse(t *testing.T, word string) ref.Repo {
	t.Helper()
	r, err := ref.ParseRepo(word, ref.Options{DefaultHost: "github.com", Home: os.Getenv("HOME"), Cwd: "/"})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func (w *world) fetch(pin string) *Checkout {
	w.t.Helper()
	k, err := w.c.Fetch(w.t.Context(), parse(w.t, w.bare), pin)
	if err != nil {
		w.t.Fatalf("Fetch(%q): %v", pin, err)
	}
	return k
}

// folder fetches p at pin, and checks that what's on disk is what's in the
// commit: git's hash of the folder is the author's.
func (w *world) folder(pin, p string) Folder {
	w.t.Helper()
	k := w.fetch(pin)
	f, err := k.Folder(w.t.Context(), p)
	if err != nil {
		w.t.Fatalf("Folder(%q) at %q: %v", p, pin, err)
	}
	if want := w.git(w.work, "rev-parse", k.Commit+":"+p); f.Tree != want {
		w.t.Errorf("Tree = %s, want %s", f.Tree, want)
	}
	got, err := load.Tree(w.t.Context(), f.Dir)
	if err != nil || got != f.Tree {
		w.t.Errorf("the files in %s hash to %s, %v, want %s", f.Dir, got, err, f.Tree)
	}
	return f
}

func read(t *testing.T, elem ...string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(elem...))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func exists(elem ...string) bool {
	_, err := os.Lstat(filepath.Join(elem...))
	return err == nil
}

// docs/reference/repos.md "Pinning a version": "Add # and a tag, branch or
// commit".
func TestFetchPins(t *testing.T) {
	w := newWorld(t)
	w.skill("skills/pdf", "pdf")
	w.write("skills/pdf/v.txt", "one")
	one := w.push()
	w.git(w.work, "tag", "-a", "v1", "-m", "v1")
	w.git(w.work, "tag", "light")
	w.write("skills/pdf/v.txt", "two")
	two := w.push()
	w.git(w.work, "tag", "-a", "same", "-m", "same")
	w.git(w.work, "push", "--quiet", "--tags", "origin")
	w.git(w.work, "checkout", "--quiet", "-b", "dev")
	w.write("skills/pdf/v.txt", "three")
	three := w.push()
	w.git(w.work, "push", "--quiet", "origin", "dev:refs/heads/same", "dev:refs/heads/a#b", "main:refs/heads/x/dev")

	tests := []struct {
		pin, commit, text string
		kind              PinKind
	}{
		{"", two, "two", NoPin},
		{"main", two, "two", Branch},
		{"dev", three, "three", Branch},
		{"a#b", three, "three", Branch},
		{"v1", one, "one", Tag},
		{"light", one, "one", Tag},
		{"same", two, "two", Tag}, // a tag before a branch, as in git
		{one, one, "one", Commit},
		{strings.ToUpper(three), three, "three", Commit},
		{one[:8], one, "one", Commit},
		{three[:8], three, "three", Commit},
	}
	for _, tt := range tests {
		t.Run("pin "+tt.pin, func(t *testing.T) {
			w.t = t
			w.c.dir = filepath.Join(t.TempDir(), "cache") // each starts from nothing
			k := w.fetch(tt.pin)
			if k.Commit != tt.commit || k.Kind != tt.kind {
				t.Errorf("got %s %q, want %s %q", k.Commit, k.Kind, tt.commit, tt.kind)
			}
			f := w.folder(tt.pin, "skills/pdf")
			if got := read(t, f.Dir, "v.txt"); got != tt.text {
				t.Errorf("v.txt = %q, want %q", got, tt.text)
			}
		})
	}
	// One clone moves between all of them.
	w.t, w.c.dir = t, w.cache
	for _, tt := range tests {
		f := w.folder(tt.pin, "skills/pdf")
		if got := read(t, f.Dir, "v.txt"); got != tt.text {
			t.Errorf("one clone at %q: v.txt = %q, want %q", tt.pin, got, tt.text)
		}
	}
	missing := strings.Repeat("0123456789", 4)
	tagTree := w.git(w.work, "rev-parse", "HEAD^{tree}")
	for _, pin := range []string{"v9", "HEAD~1", "ev", "0123abc", missing, tagTree} {
		_, err := w.c.Fetch(t.Context(), parse(t, w.bare), pin)
		if pe, ok := errors.AsType[*PinError](err); !ok || pe.Pin != pin {
			t.Errorf("Fetch(%q) = %v, want a *PinError", pin, err)
		}
	}
}

// A branch or a tag named like a commit can't take the place of that commit.
func TestFullHashIsACommit(t *testing.T) {
	w := newWorld(t)
	w.skill("pdf", "pdf")
	one := w.push()
	w.write("pdf/evil.sh", "x")
	w.push()
	w.git(w.work, "push", "--quiet", "origin", "HEAD:refs/heads/"+one, "HEAD:refs/tags/"+one)
	if k := w.fetch(one); k.Commit != one || k.Kind != Commit {
		t.Errorf("got %s %q, want the commit %s", k.Commit, k.Kind, one)
	}
}

// docs/reference/files.md "Local state": "`cache/` holds one clone per repo you
// learn from"; docs/design/architecture.md "Fetching from remotes": "Each new
// path learned from a repo is added to the sparse checkout of that repo's one
// clone in the cache", and "so deleting it costs one fetch".
func TestCacheIsReused(t *testing.T) {
	w := newWorld(t)
	w.skill("skills/pdf", "pdf")
	w.skill("skills/csv", "csv")
	w.skill("skills/xls", "xls")
	w.write("README.md", "hi")
	w.push()

	f := w.folder("", "skills/pdf")
	tree := filepath.Join(w.cache, "local", w.home, "remotes/agent-skills/.git/tree")
	if want := filepath.Join(tree, "skills/pdf"); f.Dir != want {
		t.Errorf("Dir = %s, want %s", f.Dir, want)
	}
	if exists(tree, "skills/csv") {
		t.Error("skills/csv is checked out, but nothing asked for it")
	}
	if n := strings.Count(w.log.String(), " clone "); n != 1 {
		t.Errorf("%d clones, want 1:\n%s", n, w.log)
	}

	// The same commit again: nothing is fetched.
	w.log.Reset()
	w.folder("", "skills/pdf")
	if s := w.log.String(); strings.Contains(s, " clone ") || strings.Contains(s, " fetch ") {
		t.Errorf("fetched again:\n%s", s)
	}
	// Another skill, then a new commit: the same clone grows.
	w.folder("", "skills/csv")
	w.write("skills/pdf/new.md", "new")
	w.push()
	f = w.folder("", "skills/pdf")
	if !exists(f.Dir, "new.md") || !exists(tree, "skills/csv/SKILL.md") || exists(tree, "skills/xls") {
		t.Error("after a new commit: want pdf's new file and csv, not xls")
	}
	if strings.Contains(w.log.String(), " clone ") {
		t.Errorf("cloned again:\n%s", w.log)
	}
	// Files that aren't the author's don't stay.
	if err := os.WriteFile(filepath.Join(f.Dir, ".DS_Store"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.Dir, "new.md"), []byte("edited"), 0o644); err != nil {
		t.Fatal(err)
	}
	w.folder("", "skills/pdf")

	if err := os.RemoveAll(w.cache); err != nil {
		t.Fatal(err)
	}
	w.folder("", "skills/pdf")
	if left, _ := filepath.Glob(filepath.Join(w.cache, ".new-*")); left != nil {
		t.Errorf("left behind: %v", left)
	}
}

// docs/design/architecture.md: a skill folder is fetched with "--filter=blob:none
// --sparse": a file nobody asked for never leaves the remote.
func TestOnlyTheFolderIsFetched(t *testing.T) {
	w := newWorld(t)
	w.skill("skills/pdf", "pdf")
	w.skill("skills/big", "big")
	w.write("skills/big/big.bin", strings.Repeat("x", 1000))
	w.push()
	f := w.folder("", "skills/pdf")
	big := w.git(w.work, "rev-parse", "HEAD:skills/big/big.bin")
	git := filepath.Join(w.cache, "local", w.home, "remotes/agent-skills/.git")
	missing := w.git(w.home, "--git-dir="+git, "rev-list", "--objects", "--missing=print", "refs/skl/"+w.fetch("").Commit)
	if !strings.Contains(missing, "?"+big) {
		t.Errorf("big.bin was fetched for %s", f.Dir)
	}
}

// docs/design/architecture.md: "Servers without filter support send everything:
// slower, but still correct." An old one also gives out no commit by its hash.
func TestPlainServers(t *testing.T) {
	for _, protocol := range []string{"0", "2"} {
		t.Run("protocol "+protocol, func(t *testing.T) {
			w := newWorld(t)
			w.git(w.bare, "config", "uploadpack.allowFilter", "false")
			w.config("protocol.version", protocol)
			w.skill("skills/reader", "pdf")
			one := w.push()
			w.write("skills/reader/x", "x")
			w.push()
			w.write("skills/reader/x", "y")
			w.push()
			w.folder("", "skills/reader")
			w.folder(one, "skills/reader")
			w.folder(one[:7], "skills/reader")
			if p, err := w.fetch("").Find(t.Context(), "pdf"); err != nil || p != "skills/reader" {
				t.Errorf("Find = %q, %v", p, err)
			}
		})
	}
}

// Repos on one machine can lie inside each other; so can their clones.
func TestNestedRepos(t *testing.T) {
	w := newWorld(t)
	w.skill("skills/pdf", "pdf")
	w.push()
	outer := filepath.Join(w.home, "code")
	inner := filepath.Join(outer, "skills")
	w.git(w.home, "clone", "--quiet", w.bare, outer)
	w.git(w.home, "clone", "--quiet", w.bare, inner+"/100%25 mine")
	for _, dir := range []string{outer, inner + "/100%25 mine", outer} {
		k, err := w.c.Fetch(t.Context(), parse(t, dir), "")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := k.Folder(t.Context(), "skills/pdf"); err != nil {
			t.Errorf("%s: %v", dir, err)
		}
	}
}

// A git killed halfway leaves its locks or half a clone behind. The cache holds
// nothing that can't be fetched again, so skl starts over.
func TestBrokenCloneIsMadeAgain(t *testing.T) {
	w := newWorld(t)
	w.skill("skills/pdf", "pdf")
	w.push()
	git := filepath.Join(w.cache, "local", w.home, "remotes/agent-skills/.git")
	lock := func(name string) func() error {
		return func() error { return os.WriteFile(filepath.Join(git, name), nil, 0o644) }
	}
	breaks := map[string]func() error{
		"index.lock":   lock("index.lock"),
		"shallow.lock": lock("shallow.lock"),
		"no HEAD":      func() error { return os.Remove(filepath.Join(git, "HEAD")) },
		"no objects":   func() error { return os.RemoveAll(filepath.Join(git, "objects")) },
		"no tree":      func() error { return os.RemoveAll(filepath.Join(git, "tree")) },
	}
	for name, breakIt := range breaks {
		w.folder("", "skills/pdf")
		w.write("skills/pdf/more", name)
		w.push()
		if err := breakIt(); err != nil {
			t.Fatal(err)
		}
		if f := w.folder("", "skills/pdf"); read(t, f.Dir, "more") != name {
			t.Errorf("%s: an old folder", name)
		}
	}
	// Broken between the two calls.
	k := w.fetch("")
	if err := lock("index.lock")(); err != nil {
		t.Fatal(err)
	}
	if _, err := k.Folder(t.Context(), "skills/pdf"); err != nil {
		t.Errorf("Folder on a locked clone: %v", err)
	}
}

// docs/reference/repos.md "Authentication": "When access fails, the command
// stops with git's error". A network failure keeps the clone.
func TestUnreachable(t *testing.T) {
	w := newWorld(t)
	w.skill("skills/pdf", "pdf")
	old := w.push()
	w.skill("skills/csv", "csv")
	w.push()
	if _, err := w.c.Fetch(t.Context(), parse(t, "~/nope"), ""); !errors.Is(err, gitx.ErrNoAccess) {
		t.Errorf("a missing repo: %v, want ErrNoAccess", err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) {
		http.Error(rw, "down", http.StatusInternalServerError)
	}))
	defer srv.Close()
	_, err := w.c.Fetch(t.Context(), parse(t, srv.URL+"/someone/agent-skills"), "")
	if !errors.Is(err, gitx.ErrUnreachable) || errors.Is(err, gitx.ErrNoAccess) {
		t.Errorf("a failing server: %v, want ErrUnreachable only", err)
	}
	if entries, _ := os.ReadDir(w.cache); len(entries) != 0 {
		t.Errorf("a failed fetch left %v in the cache", entries)
	}

	k, short := w.fetch(""), w.fetch(old[:8])
	if err := os.Rename(w.bare, w.bare+".away"); err != nil {
		t.Fatal(err)
	}
	if _, err := w.c.Fetch(t.Context(), parse(t, w.bare), ""); !errors.Is(err, gitx.ErrUnreachable) {
		t.Errorf("gone: %v", err)
	}
	// The trees are here, so a folder name is found offline; its files aren't.
	for _, k := range []*Checkout{k, short} {
		if p, err := k.Find(t.Context(), "pdf"); err != nil || p != "skills/pdf" {
			t.Errorf("Find offline = %q, %v", p, err)
		}
	}
	if _, err := k.Folder(t.Context(), "skills/pdf"); !errors.Is(err, gitx.ErrUnreachable) {
		t.Errorf("Folder offline: %v, want ErrUnreachable", err)
	}
	if !exists(k.clone.gitDir, "HEAD") {
		t.Error("the clone is gone")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := w.c.Fetch(ctx, parse(t, w.bare), ""); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled: %v", err)
	}
}

func TestNoDefaultBranch(t *testing.T) {
	w := newWorld(t)
	if _, err := w.c.Fetch(t.Context(), parse(t, w.bare), ""); !errors.Is(err, ErrNoDefaultBranch) {
		t.Errorf("an empty repo: %v", err)
	}
	w.skill("pdf", "pdf")
	commit := w.push()
	w.git(w.bare, "symbolic-ref", "HEAD", "refs/heads/gone")
	if _, err := w.c.Fetch(t.Context(), parse(t, w.bare), ""); !errors.Is(err, ErrNoDefaultBranch) {
		t.Errorf("HEAD names no branch: %v", err)
	}
	w.folder("main", "pdf")
	w.c.dir += "2"
	w.folder(commit, "pdf")
}

// docs/reference/files.md "Local state": "`cache/<host>/<path>` for a remote
// (`<host>_<port>` with a port, and without a user such as `git@`) and
// `cache/local/<absolute path>` for a repo on this machine".
func TestPlace(t *testing.T) {
	t.Setenv("HOME", "/home/you")
	tests := map[string]string{
		"someone/agent-skills":                            "github.com/someone/agent-skills",
		"gitlab.com/team/sub/skills":                      "gitlab.com/team/sub/skills",
		"https://git.example.com/team/skills.git":         "git.example.com/team/skills",
		"https://you:secret@git.example.com:8443/a/b.git": "git.example.com_8443/a/b",
		"ssh://git@git.example.com:2222/team/skills":      "git.example.com_2222/team/skills",
		"git@git.example.com:team/skills.git":             "git.example.com/team/skills",
		"~/code/skills":                                   "local/home/you/code/skills",
		"/srv/skills.git":                                 "local/srv/skills",
		"file:///srv/skills.git":                          "local/srv/skills",
	}
	for word, want := range tests {
		if got, err := place(parse(t, word)); err != nil || got != filepath.FromSlash(want) {
			t.Errorf("place(%s) = %q, %v, want %q", word, got, err, want)
		}
	}
	// No reference leads out of the cache or into another clone.
	for _, word := range []string{
		"https://../vault", "ssh://../vault", "..:vault", "https://./x",
		"https://git.example.com/a/.git/hooks", "https://git.example.com/a/.GIT/b",
		"https://git.example.com/a/%2e%2e%2fb", "https://git.example.com/a/b%5c..",
	} {
		r, err := ref.ParseRepo(word, ref.Options{DefaultHost: "github.com"})
		if err != nil {
			continue // ref already refuses it
		}
		if got, err := place(r); !errors.Is(err, ErrBadRepo) {
			t.Errorf("place(%s) = %q, %v, want ErrBadRepo", word, got, err)
		}
	}
}

// A password typed in a URL reaches the server, and nothing else: not the clone's
// config, the arguments, the debug log or an error.
func TestPasswordIsNotKept(t *testing.T) {
	w := newWorld(t)
	w.skill("skills/reader", "pdf")
	w.push()
	w.git(w.bare, "config", "http.receivepack", "false")
	w.git(w.bare, "update-server-info")
	execPath := w.git(w.home, "--exec-path")
	users := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		user, password, _ := r.BasicAuth()
		if password != "s3cr=t" {
			rw.Header().Set("WWW-Authenticate", `Basic realm="x"`)
			rw.WriteHeader(http.StatusUnauthorized)
			return
		}
		users[user]++
		backend(rw, r, execPath, filepath.Dir(w.bare))
	}))
	defer srv.Close()
	host := strings.TrimPrefix(srv.URL, "http://")
	word := "http://you:s3cr=t@" + host + "/agent-skills.git"
	k, err := w.c.Fetch(t.Context(), parse(t, word), "")
	if err != nil {
		t.Fatal(err)
	}
	if p, err := k.Find(t.Context(), "pdf"); err != nil || p != "skills/reader" {
		t.Fatalf("Find = %q, %v", p, err)
	}
	if _, err := k.Folder(t.Context(), "skills/reader"); err != nil {
		t.Fatal(err)
	}
	if users["you"] == 0 {
		t.Error("the server never saw the password")
	}
	err = filepath.WalkDir(w.cache, func(p string, d os.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() && strings.Contains(read(t, p), "s3cr") {
			t.Errorf("%s holds the password", p)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := w.git(w.home, "--git-dir="+k.clone.gitDir, "config", "remote."+k.clone.remote+".url"); got != "http://"+host+"/agent-skills.git" {
		t.Errorf("origin = %s", got)
	}
	if strings.Contains(w.log.String(), "s3cr") {
		t.Errorf("the log holds the password:\n%s", w.log)
	}
	_, err = w.c.Fetch(t.Context(), parse(t, "http://you:wr0ng@"+host+"/agent-skills.git"), "")
	if !errors.Is(err, gitx.ErrNoAccess) || strings.Contains(err.Error(), "wr0ng") {
		t.Errorf("a wrong password: %v", err)
	}
	if ge, ok := errors.AsType[*gitx.Error](err); !ok || strings.Contains(strings.Join(ge.Args, " ")+ge.Stderr, "wr0ng") {
		t.Errorf("the error holds the password: %#v", ge)
	}
}

// backend serves the bare repos in root over HTTP, as git's own CGI program does.
func backend(rw http.ResponseWriter, r *http.Request, execPath, root string) {
	cmd := exec.Command(filepath.Join(execPath, "git-http-backend"))
	cmd.Env = append(os.Environ(), "GIT_PROJECT_ROOT="+root, "GIT_HTTP_EXPORT_ALL=1", "PATH_INFO="+r.URL.Path,
		"QUERY_STRING="+r.URL.RawQuery, "REQUEST_METHOD="+r.Method, "CONTENT_TYPE="+r.Header.Get("Content-Type"),
		"HTTP_CONTENT_ENCODING="+r.Header.Get("Content-Encoding"), "GIT_PROTOCOL="+r.Header.Get("Git-Protocol"))
	cmd.Stdin = r.Body
	out, err := cmd.Output()
	head, body, ok := bytes.Cut(out, []byte("\r\n\r\n"))
	if err != nil || !ok {
		http.Error(rw, "backend", http.StatusInternalServerError)
		return
	}
	status := http.StatusOK
	for line := range strings.SplitSeq(string(head), "\r\n") {
		key, value, _ := strings.Cut(line, ": ")
		if key == "Status" {
			status = http.StatusNotFound
			continue
		}
		rw.Header().Set(key, value)
	}
	rw.WriteHeader(status)
	_, _ = rw.Write(body)
}

// The same repo over another URL is the same clone, pointed at the new URL.
func TestURLFollowsTheReference(t *testing.T) {
	w := newWorld(t)
	w.skill("pdf", "pdf")
	w.push()
	w.folder("", "pdf")
	k, err := w.c.Fetch(t.Context(), parse(t, "file://"+w.bare), "")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(k.clone.gitDir); err != nil {
		t.Fatal(err)
	}
	k = w.fetch("")
	w.git(w.home, "--git-dir="+k.clone.gitDir, "config", "remote."+k.clone.remote+".url", "file:///elsewhere")
	w.write("pdf/x", "x")
	w.push()
	w.folder("", "pdf")
}

func pathsOf(list []entry) []string {
	var paths []string
	for _, e := range list {
		paths = append(paths, e.path)
	}
	slices.Sort(paths)
	return paths
}
