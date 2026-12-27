// Package license finds the license of a skill and says whether it may not fit
// a vault (docs/guide/learn.md "Licenses"). It never touches the network, and
// reads files only through the fs.FS it's given.
package license

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"slices"
	"strings"
)

// What stands for a license in place of an SPDX expression.
const (
	Unknown = "unknown" // there is one, but skl doesn't recognize it
	None    = "none"    // there is none
)

// Place is where a skill's license was found.
type Place int

// The places, in the order Find looks.
const (
	Nowhere     Place = iota
	Folder            // a license file in the skill's folder
	Root              // a license file at the root of the author's repo
	Frontmatter       // the license field in SKILL.md, with no license file
)

// Found is a skill's license.
type Found struct {
	ID    string // an SPDX id or expression, Unknown or None
	Place Place
	Files []string // the license files, as paths in the repo, sorted
}

// Find returns the license of the skill in dir, a slash-separated path in repo
// ("." is its root). field is the license field in the skill's SKILL.md, "" if
// it has none.
//
// The repo is someone else's, so its links may lead anywhere: pass an
// os.Root's FS, which doesn't follow them out of the repo.
func Find(ctx context.Context, repo fs.FS, dir, field string) (Found, error) {
	dir = path.Clean(dir)
	for _, at := range []struct {
		dir   string
		place Place
	}{{dir, Folder}, {".", Root}} {
		id, files, err := inDir(ctx, repo, at.dir)
		if err != nil {
			return Found{}, err
		}
		if len(files) > 0 {
			return Found{ID: id, Place: at.place, Files: files}, nil
		}
	}
	if strings.TrimSpace(field) == "" {
		return Found{ID: None}, nil
	}
	if e, ok := parse(field); ok {
		return Found{ID: e.String(), Place: Frontmatter}, nil
	}
	// Free text names a license, but not one skl can tell.
	return Found{ID: Unknown}, nil
}

// Own returns the license of a vault: what its license files say, else
// setting, the license in the config, which is an SPDX id or None.
func Own(ctx context.Context, vault fs.FS, setting string) (string, error) {
	id, files, err := inDir(ctx, vault, ".")
	if err != nil {
		return "", err
	}
	if len(files) > 0 && id != Unknown {
		return id, nil
	}
	return setting, nil
}

// inDir reads the license files directly in dir. Several are a choice, "MIT OR
// Apache-2.0"; if skl doesn't recognize one of them, it can't tell the choice.
func inDir(ctx context.Context, repo fs.FS, dir string) (id string, files []string, err error) {
	entries, err := fs.ReadDir(repo, dir)
	if err != nil {
		return "", nil, fmt.Errorf("license: %w", err)
	}
	var choice []expr
	known := true
	for _, e := range entries {
		if !isLicenseName(e.Name()) {
			continue
		}
		if err := ctx.Err(); err != nil {
			return "", nil, err
		}
		file := path.Join(dir, e.Name())
		text, isFile, err := read(repo, file, e)
		if err != nil {
			return "", nil, fmt.Errorf("license: %w", err)
		}
		if !isFile {
			continue
		}
		files = append(files, file)
		if e, ok := recognize(text); ok {
			choice = append(choice, e)
		} else {
			known = false
		}
	}
	switch {
	case len(files) == 0:
		return "", nil, nil
	case !known:
		return Unknown, files, nil
	}
	return anyOf(choice).String(), files, nil
}

// isLicenseName matches LICENSE* and COPYING*, in any case: skipping a
// license.md would report the repo's license, or none, instead of the skill's.
func isLicenseName(name string) bool {
	name = strings.ToUpper(name)
	return strings.HasPrefix(name, "LICENSE") || strings.HasPrefix(name, "COPYING")
}

// maxSize is well above the longest license skl knows, 35 KB. A longer file isn't
// read whole.
const maxSize = 128 << 10

// read returns a license file's text, "" if it can't be one, and false for a
// folder. A link that's broken or leaves the repo is a license file that skl
// can't recognize, not an error: the author's repo has it that way.
func read(repo fs.FS, file string, entry fs.DirEntry) (text string, isFile bool, err error) {
	isLink := entry.Type()&fs.ModeSymlink != 0
	info, err := fs.Stat(repo, file)
	switch {
	case err != nil && isLink:
		return "", true, nil
	case err != nil:
		return "", false, err
	case info.IsDir():
		return "", false, nil
	case !info.Mode().IsRegular():
		return "", true, nil
	}
	f, err := repo.Open(file)
	if err != nil {
		return "", false, err
	}
	data, err := io.ReadAll(io.LimitReader(f, maxSize+1))
	if err = errors.Join(err, f.Close()); err != nil {
		return "", false, err
	}
	if len(data) > maxSize {
		return "", true, nil
	}
	return string(data), true, nil
}

// permissive are the licenses that fit any vault, in the order of learn.md.
var permissive = []string{
	"MIT", "MIT-0", "0BSD", "BSD-2-Clause", "BSD-3-Clause", "Apache-2.0", "ISC", "Zlib", "BSL-1.0", "Unlicense", "CC0-1.0",
}

// Class is how a license stands to a vault's.
type Class int

// The classes. The last three may not fit the vault.
const (
	VaultsOwn Class = iota
	Permissive
	NonPermissive
	Unrecognized
	Missing
)

// MayNotFit reports whether skl asks before a skill with this license lands.
func (c Class) MayNotFit() bool { return c >= NonPermissive }

// Classify compares a license, a Found.ID, with the vault's own, as Own returns
// it. Of a choice (OR) one license has to fit, and of a combination (AND) all.
func Classify(id, vault string) Class {
	switch id {
	case None:
		return Missing
	case Unknown:
		return Unrecognized
	}
	e, ok := parse(id)
	if !ok {
		return Unrecognized
	}
	isPermissive := func(e expr) bool { return slices.Contains(permissive, e.id) }
	// A vault under a choice or a combination matches only as a whole.
	isOwn := func(expr) bool { return false }
	if v, ok := parse(vault); ok {
		isOwn = func(e expr) bool { return e.String() == v.String() }
	}
	switch {
	case isOwn(e):
		return VaultsOwn
	case e.fits(isPermissive):
		return Permissive
	case e.fits(func(e expr) bool { return isPermissive(e) || isOwn(e) }):
		return VaultsOwn
	}
	return NonPermissive
}
