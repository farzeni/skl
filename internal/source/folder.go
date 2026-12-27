package source

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/farzeni/skl/internal/gitx"
	"github.com/farzeni/skl/internal/selector"
)

// Folder is a skill's folder, checked out.
type Folder struct {
	// Dir holds the files exactly as they are in the commit. It is the clone's
	// own, so copy it before the next call for the same repo.
	Dir  string
	Path string // inside the repo; "" is its root
	Tree string // git's hash of the folder
}

// EntryError is something in a skill's folder that a copy can't keep as it is.
type EntryError struct {
	Path   string // inside the repo
	Reason string
}

func (e *EntryError) Error() string { return show(e.Path) + " " + e.Reason }

// Folder checks out the skill at p, a path Find returned, next to the folders
// checked out before. It returns an *EntryError, before it writes anything, if
// the folder holds a link that leads outside it, a submodule, or two names a disk
// may take for one.
func (k *Checkout) Folder(ctx context.Context, p string) (Folder, error) {
	entries, err := k.list(ctx)
	if err != nil {
		return Folder{}, err
	}
	f := Folder{Dir: filepath.Join(k.clone.tree(), filepath.FromSlash(p)), Path: p}
	for _, e := range entries {
		if e.mode == modeTree && e.path == p {
			f.Tree = e.hash
		}
	}
	skill := path.Join(p, skillFile)
	if f.Tree == "" || !slices.ContainsFunc(entries, func(e entry) bool { return e.path == skill && e.isFile() }) {
		return Folder{}, noSkillError("no skill at " + show(p))
	}
	if err := k.check(ctx, entries, p); err != nil {
		return Folder{}, err
	}
	if err := k.use(ctx, func() error { return k.clone.checkout(ctx, k.Commit, p) }); err != nil {
		return Folder{}, err
	}
	return f, nil
}

// use runs step on a clone that holds the commit.
func (k *Checkout) use(ctx context.Context, step func() error) error {
	t := target{pin: k.Commit, kind: Commit, hash: k.Commit}
	return k.clone.use(ctx, t, func() error {
		if _, err := k.clone.commit(ctx, t); err != nil {
			return err
		}
		return step()
	})
}

// checkout puts the commit's files on disk: those of the folders asked for so
// far, and p's.
func (cl *clone) checkout(ctx context.Context, commit, p string) error {
	if _, err := cl.run(ctx, "checkout", "--quiet", "--force", "--detach", commit); err != nil {
		return err
	}
	if err := cl.widen(ctx, p); err != nil {
		return err
	}
	// Nothing else, such as a file the system dropped there, is the author's.
	_, err := cl.run(ctx, "clean", "--quiet", "-ffdx")
	return err
}

// widen adds p to the sparse checkout.
func (cl *clone) widen(ctx context.Context, p string) error {
	sparse, err := cl.local(ctx, "config", "--type=bool", "--get", "core.sparseCheckout")
	if ge, ok := errors.AsType[*gitx.Error](err); ok && ge.Code != 1 || !ok && err != nil {
		return err
	}
	switch {
	case strings.TrimSpace(sparse) != "true":
		return nil // the whole repo is checked out already
	case p == "":
		_, err = cl.run(ctx, "sparse-checkout", "disable")
	default:
		_, err = cl.runInput(ctx, quotePath(p)+"\n", "sparse-checkout", "add", "--skip-checks", "--stdin")
	}
	return err
}

// quotePath writes a path in git's C-style quotes, so no name in a repo is taken
// for a pattern, an option or two lines.
func quotePath(p string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, c := range []byte(p) {
		switch {
		case c == '"' || c == '\\':
			b.WriteByte('\\')
			b.WriteByte(c)
		case c < ' ' || c == 0x7f:
			fmt.Fprintf(&b, `\%03o`, c)
		default:
			b.WriteByte(c)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// Modes in git's trees.
const (
	modeTree    = "040000"
	modeLink    = "120000"
	modeGitlink = "160000"
)

// entry is a file, folder, link or submodule in the commit.
type entry struct{ mode, hash, path string }

func (e entry) isFile() bool { return strings.HasPrefix(e.mode, "100") }

// list returns everything in the commit, folders included; the root is "". The
// trees came with the commit, so this is offline.
func (k *Checkout) list(ctx context.Context) ([]entry, error) {
	if k.entries != nil {
		return k.entries, nil
	}
	var root, out string
	err := k.use(ctx, func() (err error) {
		if root, err = k.clone.local(ctx, "rev-parse", "--verify", k.Commit+"^{tree}"); err != nil {
			return err
		}
		out, err = k.clone.local(ctx, "ls-tree", "-r", "-t", "-z", "--full-tree", k.Commit)
		return err
	})
	if err != nil {
		return nil, err
	}
	entries := []entry{{mode: modeTree, hash: strings.TrimSpace(root)}}
	for line := range strings.SplitSeq(strings.TrimSuffix(out, "\x00"), "\x00") {
		meta, name, ok := strings.Cut(line, "\t")
		if fields := strings.Fields(meta); ok && len(fields) == 3 {
			entries = append(entries, entry{mode: fields[0], hash: fields[2], path: name})
		}
	}
	k.entries = entries
	return entries, nil
}

// check refuses what can't be copied from the folder p as it is.
func (k *Checkout) check(ctx context.Context, entries []entry, p string) error {
	parents := map[string]string{} // folded → path, for p and the folders above it
	for dir := p; dir != "" && dir != "."; dir = path.Dir(dir) {
		parents[selector.Fold(dir)] = dir
	}
	inside := map[string]string{} // folded → path
	var links []entry
	depth := strings.Count(p, "/")
	for _, e := range entries {
		if !within(p, e.path) {
			if strings.Count(e.path, "/") > depth {
				continue
			}
			if dir, ok := parents[selector.Fold(e.path)]; ok && dir != e.path {
				return &EntryError{Path: e.path, Reason: "and " + show(dir) + " are one name on some disks"}
			}
			continue
		}
		folded := selector.Fold(e.path)
		if other, ok := inside[folded]; ok {
			return &EntryError{Path: e.path, Reason: "and " + show(other) + " are one name on some disks"}
		}
		inside[folded] = e.path
		switch e.mode {
		case modeGitlink:
			return &EntryError{Path: e.path, Reason: "is a git submodule"}
		case modeLink:
			links = append(links, e)
		}
	}
	if len(links) == 0 {
		return nil
	}
	hashes := make([]string, len(links))
	for i, l := range links {
		hashes[i] = l.hash
	}
	const maxTarget = 4096
	targets, err := k.read(ctx, hashes, maxTarget)
	if err != nil {
		return err
	}
	for _, l := range links {
		to, ok := targets[l.hash]
		rel := strings.TrimPrefix(strings.TrimPrefix(l.path, p), "/")
		if !ok || !staysInside(rel, string(to)) {
			return &EntryError{Path: l.path, Reason: "links outside the skill's folder"}
		}
	}
	return nil
}

// within reports whether name is inside the folder dir. "" is the root.
func within(dir, name string) bool {
	return name != "" && (dir == "" || strings.HasPrefix(name, dir+"/"))
}

// staysInside reports whether a link at rel, a path inside a folder, leads to
// something inside that folder. Only a target's first parts may be "..": after a
// name, which can itself be a link, ".." may lead anywhere.
func staysInside(rel, target string) bool {
	if target == "" || strings.HasPrefix(target, "/") || strings.ContainsRune(target, 0) {
		return false
	}
	up, named := 0, false
	for part := range strings.SplitSeq(target, "/") {
		switch {
		case part == "" || part == ".":
		case part == "..":
			if named {
				return false
			}
			up++
		case strings.EqualFold(part, ".git"):
			return false
		default:
			named = true
		}
	}
	return up <= strings.Count(rel, "/")
}

// read returns the files with these hashes, except those larger than limit. It
// fetches the missing ones in one go; git on its own would fetch each apart.
func (k *Checkout) read(ctx context.Context, hashes []string, limit int64) (files map[string][]byte, err error) {
	err = k.use(ctx, func() error {
		files, err = k.readFiles(ctx, hashes, limit)
		return err
	})
	return files, err
}

func (k *Checkout) readFiles(ctx context.Context, hashes []string, limit int64) (map[string][]byte, error) {
	files := map[string][]byte{}
	if len(hashes) == 0 {
		return files, nil
	}
	input := strings.Join(hashes, "\n") + "\n"
	if err := k.clone.fetchFiles(ctx, input); err != nil && !broken(ctx, err) {
		return nil, err
	}
	// If the server won't give files by hash, it sent them all with the commit;
	// else the next call says what's wrong.
	out, err := k.clone.runInput(ctx, input, "cat-file", "--batch-check=%(objectname) %(objectsize)")
	if err != nil {
		return nil, err
	}
	var small strings.Builder
	for line := range strings.Lines(out) {
		hash, size, _ := strings.Cut(strings.TrimSpace(line), " ")
		if n, err := strconv.ParseInt(size, 10, 64); err == nil && n <= limit {
			small.WriteString(hash + "\n")
		}
	}
	if small.Len() == 0 {
		return files, nil
	}
	out, err = k.clone.runInput(ctx, small.String(), "cat-file", "--batch=%(objectname) %(objectsize)")
	if err != nil {
		return nil, err
	}
	for rest := []byte(out); len(rest) > 0; {
		head, body, _ := bytes.Cut(rest, []byte("\n"))
		hash, size, _ := strings.Cut(string(head), " ")
		n, err := strconv.Atoi(size)
		if err != nil || n < 0 || n >= len(body) {
			return nil, fmt.Errorf("cache: reading git cat-file: %q", head)
		}
		files[hash], rest = body[:n], body[n+1:]
	}
	return files, nil
}
