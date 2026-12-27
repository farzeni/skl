// Package source reads other people's repos. It keeps one sparse, blob-less
// clone per repo in the cache (docs/design/architecture.md "Fetching from
// remotes", docs/reference/files.md "Local state"), finds a skill in it, and
// checks out that skill's folder.
//
// What a repo holds is untrusted. Paths come from git's trees, never from the
// disk, so a link can't lead a lookup out of the clone. No hook, filter or
// submodule of a repo or of the user's git config takes part in a checkout: the
// files on disk are the bytes in the commit. A folder that can't be copied
// whole, or that links outside itself, is refused (EntryError).
//
// Callers must hold skl's lock. Under it, calls for different repos may run at
// once, but two calls for the same repo must not overlap.
package source

import (
	"bytes"
	"context"
	"crypto/sha1" //nolint:gosec // the size of git's checksums, not a security check
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/farzeni/skl/internal/gitx"
	"github.com/farzeni/skl/internal/ref"
)

var (
	// ErrNoDefaultBranch is a repo with nothing to follow when no pin is
	// given: it's empty, or its HEAD names no branch.
	ErrNoDefaultBranch = errors.New("has no default branch")
	// ErrBadRepo is a repo whose host or path can't be a folder in the cache.
	ErrBadRepo = errors.New("can't be kept in the cache")
)

// PinError is a pin that names nothing in the repo.
type PinError struct{ Pin string }

func (e *PinError) Error() string { return "no tag, branch or commit named " + show(e.Pin) }

// PinKind is what a pin names, as .skl-origin.toml's ref_kind records it.
type PinKind string

// The kinds of pin. A reference without one follows the default branch.
const (
	NoPin  PinKind = ""
	Branch PinKind = "branch"
	Tag    PinKind = "tag"
	Commit PinKind = "commit"
)

// Cache is the folder that holds the clones, ~/.skl/cache.
type Cache struct {
	git *gitx.Git
	dir string
}

// New returns the cache in dir, an absolute path. The folder is made when
// something is fetched.
func New(git *gitx.Git, dir string) *Cache { return &Cache{git: git, dir: dir} }

// Checkout is a repo at one commit.
type Checkout struct {
	Commit string  // the full hash
	Kind   PinKind // what the pin named

	clone   *clone
	entries []entry // the commit's whole tree, once read
}

// Fetch asks the repo what pin names now ("" is its default branch) and brings
// that commit into the repo's clone, making the clone if there is none. A commit
// already there isn't fetched again. Its files stay on the remote until Find or
// Folder needs them.
//
// A repo that can't be reached is gitx.ErrUnreachable or gitx.ErrNoAccess, and a
// pin that names nothing a *PinError.
func (c *Cache) Fetch(ctx context.Context, repo ref.Repo, pin string) (*Checkout, error) {
	cl, err := c.clone(repo)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(c.dir, 0o755); err != nil {
		return nil, fmt.Errorf("cache: %w", err)
	}
	t, err := cl.resolve(ctx, pin)
	if err != nil {
		return nil, err
	}
	k := &Checkout{Kind: t.kind, clone: cl}
	err = cl.use(ctx, t, func() (err error) {
		k.Commit, err = cl.commit(ctx, t)
		return err
	})
	if err != nil {
		return nil, err
	}
	return k, nil
}

// clone is one repo's place in the cache. Its git folder is at
// cache/<host>/<path>/.git, and its files are inside that, in tree/: next to it
// they could take the place of another repo's clone, since one repo's path can
// lie inside another's (~/code and ~/code/skills).
type clone struct {
	git      *gitx.Git
	cache    string
	gitDir   string
	url      string // what git is given and keeps: no password
	settings []gitx.Setting
}

// settings keep a checkout to the bytes, modes and links in the commit, and git to
// the one repo it was asked for, whatever the user's git config says. What depends
// on the disk (core.ignoreCase, core.precomposeUnicode) is left as git found it.
var settings = []gitx.Setting{
	{Key: "core.autocrlf", Value: "false"},
	{Key: "core.eol", Value: "lf"},
	{Key: "core.fileMode", Value: "true"},
	{Key: "core.symlinks", Value: "true"},
	// Or a file edited in the cache could pass for the author's.
	{Key: "core.checkStat", Value: "default"},
	{Key: "core.ignoreStat", Value: "false"},
	{Key: "core.trustctime", Value: "true"},
	{Key: "sparse.expectFilesOutsideOfPatterns", Value: "false"},
	{Key: "core.hooksPath", Value: os.DevNull},
	{Key: "core.fsmonitor", Value: "false"},
	{Key: "core.protectHFS", Value: "true"},
	{Key: "core.protectNTFS", Value: "true"},
	{Key: "core.sparseCheckoutCone", Value: "true"},
	{Key: "submodule.recurse", Value: "false"},
	{Key: "fetch.recurseSubmodules", Value: "false"},
	{Key: "protocol.ext.allow", Value: "never"},
	// The commits skl uses are few, and no git may go on running after skl.
	{Key: "gc.auto", Value: "0"},
	{Key: "maintenance.auto", Value: "false"},
}

// attributes, in the clone's info/attributes, win over every .gitattributes in
// the repo: no line endings, keywords or encodings change, and no filter runs.
const attributes = "* -text -eol -ident -filter -working-tree-encoding\n"

func (c *Cache) clone(repo ref.Repo) (*clone, error) {
	rel, err := place(repo)
	if err != nil {
		return nil, err
	}
	cl := &clone{
		git:      c.git,
		cache:    c.dir,
		gitDir:   filepath.Join(c.dir, rel, ".git"),
		settings: settings,
	}
	full := remoteURL(repo)
	cl.url = withoutPassword(full)
	if cl.url != full {
		// git keeps the short URL and reaches the full one.
		cl.settings = append(slices.Clone(settings), gitx.Setting{Key: "url." + full + ".insteadOf", Value: cl.url})
	}
	return cl, nil
}

// place is the repo's folder in the cache: "<host>/<path> for a remote
// (<host>_<port> with a port, and without a user such as git@) and
// local/<absolute path> for a repo on this machine" (docs/reference/files.md
// "Local state"). It never leads out of the cache or into another clone's .git.
func place(repo ref.Repo) (string, error) {
	top := "local"
	if !repo.Local {
		top = repo.Host
		if u, err := url.Parse(repo.URL); err == nil && u.Port() != "" {
			top += "_" + u.Port()
		}
	}
	parts := append([]string{top}, strings.Split(strings.Trim(repo.Path, "/"), "/")...)
	for _, p := range parts {
		if p == "" || p == "." || p == ".." || strings.ContainsAny(p, "/\\\x00") || strings.EqualFold(p, ".git") {
			return "", fmt.Errorf("%s %w", repo.Input, ErrBadRepo)
		}
	}
	return filepath.Join(parts...), nil
}

// remoteURL is what git clones. A repo on this machine goes through file://,
// because git ignores filters for plain paths; git decodes %xx in such a URL.
func remoteURL(repo ref.Repo) string {
	if repo.Local && !strings.HasPrefix(repo.URL, "file://") {
		return "file://" + strings.ReplaceAll(repo.URL, "%", "%25")
	}
	return repo.URL
}

// withoutPassword drops what may be a secret from a URL: the password, and over
// HTTP the user too, which is where some hosts put a token. ssh needs its user.
func withoutPassword(s string) string {
	u, err := url.Parse(s)
	if err != nil || u.User == nil {
		return s // git's scp-like form has no password
	}
	if _, has := u.User.Password(); !has && u.Scheme == "ssh" {
		return s
	}
	if u.User = url.User(u.User.Username()); u.Scheme != "ssh" {
		u.User = nil
	}
	return u.String()
}

func (cl *clone) tree() string { return filepath.Join(cl.gitDir, "tree") }

// run runs git on the clone.
func (cl *clone) run(ctx context.Context, args ...string) (string, error) {
	return cl.runInput(ctx, "", args...)
}

func (cl *clone) runInput(ctx context.Context, input string, args ...string) (string, error) {
	args = append([]string{"--git-dir=" + cl.gitDir, "--work-tree=" + cl.tree()}, args...)
	return cl.git.RunWith(ctx, cl.tree(), input, cl.settings, args...)
}

// local runs a git that works only on what's in the clone. It never fetches what's
// missing: a damaged clone is made again instead.
func (cl *clone) local(ctx context.Context, args ...string) (string, error) {
	args = append([]string{"--git-dir=" + cl.gitDir, "--work-tree=" + cl.tree()}, args...)
	return cl.git.RunOffline(ctx, cl.tree(), cl.settings, args...)
}

// fetchFiles brings the files with these hashes in one go. It tells the server
// nothing about what's here (noop): the server would take the files of a commit
// skl has for files skl has, and send none.
func (cl *clone) fetchFiles(ctx context.Context, hashes string) error {
	_, err := cl.runInput(ctx, hashes, "-c", "fetch.negotiationAlgorithm=noop", "fetch", "--quiet", "--no-tags",
		"--no-write-fetch-head", "--filter=blob:none", "--stdin", "origin")
	return err
}

// target is what a pin names on the remote.
type target struct {
	pin  string
	kind PinKind
	hash string // "" for a shortened commit, which only the history can complete
}

var (
	fullHash  = regexp.MustCompile(`^(?:[0-9a-f]{40}|[0-9a-f]{64})$`)
	shortHash = regexp.MustCompile(`^[0-9a-f]{4,63}$`)
)

// resolve asks the remote what pin names. A full hash is always a commit, so no
// branch or tag can take its place. Then a tag wins over a branch, as in git.
func (cl *clone) resolve(ctx context.Context, pin string) (target, error) {
	args := []string{"ls-remote", "--", cl.url, "HEAD"}
	tag, branch := "refs/tags/"+pin, "refs/heads/"+pin
	if pin != "" {
		args = append(args, tag, tag+"^{}", branch)
	}
	out, err := cl.git.RunWith(ctx, cl.cache, "", cl.settings, args...)
	if err != nil {
		return target{}, err
	}
	refs := map[string]string{} // git also lists refs that only end like these
	for line := range strings.Lines(out) {
		if hash, name, ok := strings.Cut(strings.TrimSpace(line), "\t"); ok {
			refs[name] = hash
		}
	}
	t := target{pin: pin}
	if pin == "" {
		if t.hash = refs["HEAD"]; t.hash == "" {
			return t, ErrNoDefaultBranch
		}
		return t, nil
	}
	hex := strings.ToLower(pin)
	switch {
	case fullHash.MatchString(hex):
		t.kind, t.hash = Commit, hex
	case refs[tag+"^{}"] != "":
		t.kind, t.hash = Tag, refs[tag+"^{}"]
	case refs[tag] != "":
		t.kind, t.hash = Tag, refs[tag]
	case refs[branch] != "":
		t.kind, t.hash = Branch, refs[branch]
	case shortHash.MatchString(hex):
		t.kind, t.pin = Commit, hex
	default:
		return t, &PinError{Pin: pin}
	}
	return t, nil
}

// use runs step on the clone, making the clone first if there is none. If git
// can't work with a clone that was already there, such as one that a killed git
// left locked or half written, use makes it again and retries: the cache holds
// nothing that can't be fetched again.
func (cl *clone) use(ctx context.Context, t target, step func() error) error {
	_, err := os.Lstat(cl.gitDir)
	if err == nil {
		if err = cl.sound(); err == nil {
			err = cl.setURL(ctx)
		}
		if err == nil {
			err = step()
		}
		if !broken(ctx, err) {
			return err
		}
		if err := os.RemoveAll(cl.gitDir); err != nil {
			return fmt.Errorf("cache: %w", err)
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("cache: %w", err)
	}
	if err := cl.make(ctx, t); err != nil {
		return err
	}
	return step()
}

// errDamaged is a clone that skl didn't leave like this.
var errDamaged = errors.New("cache: a damaged clone")

// sound checks what git wouldn't. The files must be in a real folder: through a
// link, a checkout would write and delete outside the cache. And every pack must be
// whole: git doesn't notice one that a crash cut short, and fetches what it held
// over and over.
func (cl *clone) sound() error {
	for _, dir := range []string{cl.gitDir, cl.tree()} {
		if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
			return errDamaged
		}
	}
	indexes, err := filepath.Glob(filepath.Join(cl.gitDir, "objects", "pack", "*.idx"))
	if err != nil {
		return fmt.Errorf("cache: %w", err)
	}
	for _, idx := range indexes {
		if pack := strings.TrimSuffix(idx, ".idx") + ".pack"; !whole(pack, idx, sha1.Size) && !whole(pack, idx, sha256.Size) {
			return errDamaged
		}
	}
	return nil
}

// whole reports whether a pack ends as its index says: a pack ends with its
// checksum, and an index with its pack's and then its own. size is a checksum's.
func whole(pack, idx string, size int64) bool {
	want, err := tail(idx, 2*size)
	if err != nil {
		return false
	}
	got, err := tail(pack, size)
	return err == nil && bytes.Equal(got, want[:size])
}

// tail is the last n bytes of a file.
func tail(name string, n int64) ([]byte, error) {
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	if _, err := f.Seek(-n, io.SeekEnd); err != nil {
		return nil, err
	}
	return io.ReadAll(f)
}

// broken reports whether err is git failing on the clone itself, as opposed to
// the remote, the user stopping it, or an answer such as a *PinError.
func broken(ctx context.Context, err error) bool {
	if errors.Is(err, errDamaged) {
		return true
	}
	_, isGit := errors.AsType[*gitx.Error](err)
	return isGit && ctx.Err() == nil && !errors.Is(err, context.Canceled) && !errors.Is(err, gitx.ErrUnreachable)
}

// setURL points the clone at the URL this reference gave: the same repo may have
// been cloned over another protocol.
func (cl *clone) setURL(ctx context.Context) error {
	out, err := cl.local(ctx, "config", "--get", "remote.origin.url")
	if err != nil || strings.TrimSuffix(out, "\n") == cl.url {
		return err
	}
	_, err = cl.local(ctx, "config", "remote.origin.url", cl.url)
	return err
}

// make clones the repo with nothing checked out. It works in a folder of its own
// and moves the result into place, so an interrupted clone is never found.
func (cl *clone) make(ctx context.Context, t target) (err error) {
	cl.sweep()
	tmp, err := os.MkdirTemp(cl.cache, ".new-")
	if err != nil {
		return fmt.Errorf("cache: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	args := []string{
		"clone", "--quiet", "--depth", "1", "--filter=blob:none", "--sparse", "--no-checkout",
		"--no-tags", "--template=", "--origin", "origin", "--no-reject-shallow",
	}
	if t.kind == Branch || t.kind == Tag {
		args = append(args, "--branch="+t.pin)
	}
	args = append(args, "--", cl.url, filepath.Join(tmp, "repo"))
	if _, err := cl.git.RunWith(ctx, cl.cache, "", cl.settings, args...); err != nil {
		return err
	}
	made := filepath.Join(tmp, "repo", ".git")
	for _, dir := range []string{filepath.Join(made, "info"), filepath.Join(made, "tree"), filepath.Dir(cl.gitDir)} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("cache: %w", err)
		}
	}
	if err := os.WriteFile(filepath.Join(made, "info", "attributes"), []byte(attributes), 0o644); err != nil {
		return fmt.Errorf("cache: %w", err)
	}
	if err := os.Rename(made, cl.gitDir); err != nil {
		return fmt.Errorf("cache: %w", err)
	}
	return nil
}

// sweep removes what a killed skl left of a clone it was making. The age leaves
// alone a clone being made now, for another repo.
func (cl *clone) sweep() {
	old, _ := filepath.Glob(filepath.Join(cl.cache, ".new-*"))
	for _, dir := range old {
		if info, err := os.Lstat(dir); err == nil && time.Since(info.ModTime()) > 24*time.Hour {
			_ = os.RemoveAll(dir)
		}
	}
}

// kept is the ref that marks a commit as fetched with its trees. Asking for the
// ref, not for the commit, tells whether it's here without git fetching it.
func kept(hash string) string { return "refs/skl/" + hash }

// commit makes sure t's commit and its trees are in the clone, and returns its
// full hash.
func (cl *clone) commit(ctx context.Context, t target) (string, error) {
	if t.hash == "" {
		return cl.search(ctx, t)
	}
	if c, err := cl.held(ctx, t); c != "" || err != nil {
		return c, err
	}
	// A new clone already holds the tip it was made at.
	if c, err := cl.peel(ctx, "HEAD"); err != nil {
		return "", err
	} else if c == t.hash {
		_, err := cl.local(ctx, "update-ref", kept(c), c)
		return c, err
	}
	err := cl.fetch(ctx, t.hash)
	switch {
	case err == nil:
		c, err := cl.held(ctx, t)
		if err == nil && c == "" {
			err = errDamaged
		}
		return c, err
	case broken(ctx, err):
		// There's no such commit, or the server only gives out what its
		// branches and tags name.
		return cl.search(ctx, t)
	}
	return "", err
}

// held is t's commit if it was fetched before, else "". A hash that is here but
// stands for no commit is a *PinError.
func (cl *clone) held(ctx context.Context, t target) (string, error) {
	if got, err := cl.parse(ctx, kept(t.hash)); err != nil || got != t.hash {
		return "", err
	}
	c, err := cl.peel(ctx, t.hash)
	if err != nil || c != "" {
		return c, err
	}
	if _, err := cl.local(ctx, "cat-file", "-e", t.hash); err != nil {
		return "", err // the ref is here and what it names isn't
	}
	return "", &PinError{Pin: t.pin} // a tag or a hash of something else
}

// fetch brings one commit and its trees.
func (cl *clone) fetch(ctx context.Context, hash string, extra ...string) error {
	args := append([]string{"fetch", "--quiet", "--no-tags", "--no-write-fetch-head", "--depth", "1", "--filter=blob:none"}, extra...)
	_, err := cl.run(ctx, append(args, "origin", "+"+hash+":"+kept(hash))...)
	return err
}

// search looks for a commit in the history of every branch and tag, for a
// shortened hash or a server that won't give out a commit by its hash. It fetches
// the commits only, by the hashes of the tips: branch names can clash on a
// case-insensitive disk.
func (cl *clone) search(ctx context.Context, t target) (string, error) {
	out, err := cl.run(ctx, "ls-remote", "--heads", "--tags", "--refs", "origin")
	if err != nil {
		return "", err
	}
	var tips strings.Builder
	for line := range strings.Lines(out) {
		hash, _, _ := strings.Cut(line, "\t")
		tips.WriteString(hash + "\n")
	}
	if tips.Len() == 0 {
		return "", &PinError{Pin: t.pin}
	}
	const all = "2147483647" // git's own "infinite" depth
	if _, err := cl.runInput(ctx, tips.String(), "fetch", "--quiet", "--no-tags", "--no-write-fetch-head",
		"--depth", all, "--filter=tree:0", "--stdin", "origin"); err != nil {
		return "", err
	}
	name := t.pin
	if t.hash != "" {
		name = t.hash
		// Unlike rev-parse, cat-file has a timeout: for a whole hash that isn't
		// here, git asks the remote once more.
		if _, err := cl.run(ctx, "cat-file", "-e", name+"^{commit}"); err != nil {
			if broken(ctx, err) {
				err = &PinError{Pin: t.pin}
			}
			return "", err
		}
	}
	c, err := cl.peel(ctx, name)
	if err != nil {
		return "", err
	}
	if c == "" {
		return "", &PinError{Pin: t.pin}
	}
	// The commit came without its trees, so git must not count it as here.
	if err := cl.fetch(ctx, c, "--refetch"); err != nil {
		if !broken(ctx, err) {
			return "", err
		}
		// Not given out by its hash. A server like that rarely filters either,
		// so the trees came with the history.
		if _, err := cl.local(ctx, "update-ref", kept(c), c); err != nil {
			return "", err
		}
	}
	return c, nil
}

// peel is the commit name stands for, or "" if there is none.
func (cl *clone) peel(ctx context.Context, name string) (string, error) {
	return cl.parse(ctx, name+"^{commit}")
}

// parse is the hash rev names, or "" if there is none.
func (cl *clone) parse(ctx context.Context, rev string) (string, error) {
	out, err := cl.local(ctx, "rev-parse", "--verify", "--quiet", rev)
	if ge, ok := errors.AsType[*gitx.Error](err); ok && ge.Code == 1 {
		return "", nil
	}
	return strings.TrimSpace(out), err
}
