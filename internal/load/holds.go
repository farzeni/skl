package load

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/farzeni/skl/internal/config"
	"github.com/farzeni/skl/internal/selector"
)

// HoldsSkills finds, in the targets' folders, a folder named name that isn't a skill
// but has skills somewhere inside it. It returns the target's skills folder and how
// many it holds, or 0 if there is no such folder.
func HoldsSkills(homeRoot string, targets []config.Target, name string) (dir string, n int, err error) {
	for _, t := range targets {
		dir := SkillsDir(homeRoot, t)
		h, err := scan(dir)
		if err != nil {
			return "", 0, err
		}
		i := slices.IndexFunc(h.others, func(o string) bool { return selector.Fold(o) == selector.Fold(name) })
		if i < 0 {
			continue
		}
		path := filepath.Join(dir, h.others[i])
		if isSkill(path) {
			continue
		}
		if n := countSkills(path); n > 0 {
			return dir, n, nil
		}
	}
	return "", 0, nil
}

// countSkills counts the skills under root, at any depth. Hidden folders are skipped,
// and so is what's inside a skill. root may be a link, and so may a skill; no other
// link is followed, so a loop can't trap it. What can't be read isn't counted.
func countSkills(root string) int {
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		return 0
	}
	n := 0
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return nil // WalkDir goes on without the folder it couldn't read
		case path == root:
			return nil
		case !d.IsDir() && d.Type()&os.ModeSymlink == 0:
			return nil
		case strings.HasPrefix(d.Name(), "."):
		case isSkill(path):
			n++
		default:
			return nil
		}
		if d.IsDir() {
			return fs.SkipDir
		}
		return nil
	})
	return n
}
