package source

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	// mark is a file skl writes into each clone and temporary folder it makes. What
	// doesn't hold it isn't skl's to delete.
	mark = "skl-cache"
	// tempPrefix names the folders clones are made in.
	tempPrefix = ".new-"
)

// cacheRoot is the cache folder, open. All that skl itself deletes, moves or writes
// in the cache goes through it. Names are relative to the cache, and none may lead
// through a link: the user may have linked a folder to repos of their own. os.Root
// holds even if a folder is swapped for a link after the check. git, which checks
// files out by path, has the check only.
type cacheRoot struct{ *os.Root }

func openRoot(dir string) (*cacheRoot, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("cache: %w", err)
	}
	return &cacheRoot{root}, nil
}

func (r *cacheRoot) close() { _ = r.Close() }

// noLinks returns an ErrLink error if name, or a folder on the way to it, is a
// link. What doesn't exist is fine.
func (r *cacheRoot) noLinks(name string) error {
	parts := strings.Split(name, string(filepath.Separator))
	for i := range parts {
		p := filepath.Join(parts[:i+1]...)
		info, err := r.Lstat(p)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return nil
		case err != nil:
			return fmt.Errorf("cache: %w", err)
		case info.Mode()&fs.ModeSymlink != 0:
			return fmt.Errorf("%s %w", filepath.Join(r.Name(), p), ErrLink)
		}
	}
	return nil
}

// noLinksIn is noLinks for a clone's git folder and everything in it but the files
// checked out in tree/: git would write through a link there. git makes none
// itself, except HEAD with core.preferSymlinkRefs, which skl pins to false.
func (r *cacheRoot) noLinksIn(gitDir string) error {
	tree := filepath.Join(gitDir, "tree")
	if err := r.noLinks(tree); err != nil {
		return err
	}
	return fs.WalkDir(r.FS(), filepath.ToSlash(gitDir), func(p string, e fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return fmt.Errorf("cache: %w", err)
		case e.Type()&fs.ModeSymlink != 0:
			return fmt.Errorf("%s %w", filepath.Join(r.Name(), filepath.FromSlash(p)), ErrLink)
		case p == filepath.ToSlash(tree):
			return fs.SkipDir
		}
		return nil
	})
}

// ours reports whether there is a folder called name, made by skl. One that skl
// didn't make is an ErrNotOurs error.
func (r *cacheRoot) ours(name string) (bool, error) {
	if err := r.noLinks(name); err != nil {
		return false, err
	}
	if _, err := r.Lstat(name); errors.Is(err, fs.ErrNotExist) {
		return false, nil
	} else if err != nil {
		return false, fmt.Errorf("cache: %w", err)
	}
	if info, err := r.Lstat(filepath.Join(name, mark)); err != nil || !info.Mode().IsRegular() {
		return false, fmt.Errorf("%s %w", filepath.Join(r.Name(), name), ErrNotOurs)
	}
	return true, nil
}

// remove deletes a clone or a temporary folder: the only way anything in the cache
// is deleted. It refuses one behind a link, and one that skl didn't make.
func (r *cacheRoot) remove(name string) error {
	if found, err := r.ours(name); err != nil || !found {
		return err
	}
	return r.discard(name)
}

// discard is remove after its checks. It first moves a clone aside in one step, so
// a kill never leaves half of one, without its mark, in its place.
func (r *cacheRoot) discard(name string) error {
	if !strings.HasPrefix(name, tempPrefix) {
		tmp, err := r.temp()
		if err != nil {
			return err
		}
		if err := r.Rename(name, filepath.Join(tmp, "old")); err != nil {
			return errors.Join(fmt.Errorf("cache: %w", err), r.discard(tmp))
		}
		name = tmp
	}
	if err := r.RemoveAll(name); err != nil {
		return fmt.Errorf("cache: %w", err)
	}
	return nil
}

// temp makes a folder for a clone in the making.
func (r *cacheRoot) temp() (string, error) {
	name := tempPrefix + rand.Text()
	if err := r.Mkdir(name, 0o755); err != nil {
		return "", fmt.Errorf("cache: %w", err)
	}
	return name, r.sign(name)
}

func (r *cacheRoot) sign(name string) error {
	if err := r.WriteFile(filepath.Join(name, mark), []byte("skl made this. It's safe to delete.\n"), 0o644); err != nil {
		return fmt.Errorf("cache: %w", err)
	}
	return nil
}

// place finishes a new clone, whose git folder is made, and moves it to name.
func (r *cacheRoot) place(made, name string) error {
	if err := r.noLinks(name); err != nil {
		return err
	}
	if err := r.sign(made); err != nil {
		return err
	}
	for _, dir := range []string{filepath.Join(made, "info"), filepath.Join(made, "tree"), filepath.Dir(name)} {
		if err := r.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("cache: %w", err)
		}
	}
	if err := r.WriteFile(filepath.Join(made, "info", "attributes"), []byte(attributes), 0o644); err != nil {
		return fmt.Errorf("cache: %w", err)
	}
	if err := r.Rename(made, name); err != nil {
		return fmt.Errorf("cache: %w", err)
	}
	return nil
}

// sweep removes what a killed skl left of a clone it was making. The age leaves
// alone a clone being made now, for another repo.
func (r *cacheRoot) sweep() {
	entries, err := fs.ReadDir(r.FS(), ".")
	if err != nil {
		return
	}
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), tempPrefix) {
			continue
		}
		if info, err := e.Info(); err == nil && time.Since(info.ModTime()) > 24*time.Hour {
			_ = r.remove(e.Name())
		}
	}
}
