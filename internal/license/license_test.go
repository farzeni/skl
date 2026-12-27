package license

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

// text is a whole license file for a reference: its first title, a notice, and
// its text with every open place filled.
func text(t *testing.T, id string) string {
	t.Helper()
	body := body(t, id)
	if len(openings[id].titles) == 0 {
		return body
	}
	return openings[id].titles[0] + "\n\nCopyright (c) 2024-2026 Some One <one@example.com>. All rights reserved.\n\n" + body
}

func body(t *testing.T, id string) string {
	t.Helper()
	return strings.NewReplacer("%[ %notice %]", "", "%name", "Some One, Inc.", "%notice", "Copyright 2026 Some One, Inc.", "%[", "", "%]", "").
		Replace(openings[id].mark(id, published(t, id)))
}

func published(t *testing.T, id string) string {
	t.Helper()
	data, err := texts.ReadFile("texts/" + id + ".txt")
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func repo(files map[string]string) fs.FS {
	m := fstest.MapFS{"skills/pdf/SKILL.md": {Data: []byte("---\nname: pdf\n---\n")}}
	for name, data := range files {
		m[name] = &fstest.MapFile{Data: []byte(data)}
	}
	return m
}

func TestFind(t *testing.T) {
	mit, apache, gpl := text(t, "MIT"), text(t, "Apache-2.0"), text(t, "GPL-3.0")
	const inHouse = "© 2026 Some One. All rights reserved.\n\nYou may not copy these materials.\n"
	tests := []struct {
		name  string
		files map[string]string
		field string
		want  Found
	}{
		// "skl looks for a LICENSE* or COPYING* file in the skill's folder,
		// then at the root of the author's repo"
		{
			"the folder wins",
			map[string]string{"skills/pdf/LICENSE": apache, "LICENSE": mit},
			"",
			Found{"Apache-2.0", Folder, []string{"skills/pdf/LICENSE"}},
		},
		{"the root is next", map[string]string{"COPYING": gpl}, "", Found{"GPL-3.0", Root, []string{"COPYING"}}},
		{
			"a folder between them doesn't count",
			map[string]string{"skills/LICENSE": gpl, "LICENSE.md": mit},
			"",
			Found{"MIT", Root, []string{"LICENSE.md"}},
		},
		{
			"any case",
			map[string]string{"skills/pdf/License.txt": apache, "LICENSE": mit},
			"",
			Found{"Apache-2.0", Folder, []string{"skills/pdf/License.txt"}},
		},
		{
			"a folder of licenses isn't a file",
			map[string]string{"skills/pdf/LICENSES/MIT.txt": mit, "LICENSE": apache},
			"",
			Found{"Apache-2.0", Root, []string{"LICENSE"}},
		},

		// "If the first place with a license file has several, such as
		// LICENSE-MIT and LICENSE-APACHE, skl reads them all and records the
		// choice as one SPDX expression, MIT OR Apache-2.0."
		{
			"several files",
			map[string]string{"LICENSE-APACHE": apache, "LICENSE-MIT": mit},
			"",
			Found{"MIT OR Apache-2.0", Root, []string{"LICENSE-APACHE", "LICENSE-MIT"}},
		},
		{
			"only the first place counts",
			map[string]string{"skills/pdf/LICENSE": mit, "LICENSE-APACHE": apache},
			"",
			Found{"MIT", Folder, []string{"skills/pdf/LICENSE"}},
		},
		{
			"the same license twice",
			map[string]string{"LICENSE": mit, "LICENSE.md": mit},
			"",
			Found{"MIT", Root, []string{"LICENSE", "LICENSE.md"}},
		},
		{
			"one of them unknown",
			map[string]string{"LICENSE": mit, "LICENSE-assets": inHouse},
			"",
			Found{Unknown, Root, []string{"LICENSE", "LICENSE-assets"}},
		},

		// "Only when neither place has a license file does skl read the license
		// field in SKILL.md, and only if it's an SPDX id or expression, such as MIT."
		{"the field, no file", nil, "MIT", Found{"MIT", Frontmatter, nil}},
		{"an expression", nil, "mit or apache-2.0", Found{"MIT OR Apache-2.0", Frontmatter, nil}},
		{"a file beats the field", map[string]string{"LICENSE": gpl}, "MIT", Found{"GPL-3.0", Root, []string{"LICENSE"}}},
		{"an unknown file too", map[string]string{"LICENSE": inHouse}, "MIT", Found{Unknown, Root, []string{"LICENSE"}}},

		// "Any other text, such as Complete terms in LICENSE.txt, is ignored: a
		// file it points to is found in the folder first, and without one the
		// license is unknown."
		{
			"free text and its file",
			map[string]string{"skills/pdf/LICENSE.txt": inHouse, "LICENSE": mit},
			"Complete terms in LICENSE.txt",
			Found{Unknown, Folder, []string{"skills/pdf/LICENSE.txt"}},
		},
		{
			"free text and a known file",
			map[string]string{"skills/pdf/LICENSE.txt": apache},
			"Complete terms in LICENSE.txt",
			Found{"Apache-2.0", Folder, []string{"skills/pdf/LICENSE.txt"}},
		},
		{"free text alone", nil, "Complete terms in LICENSE.txt", Found{Unknown, Nowhere, nil}},
		{"a word that isn't an id", nil, "Proprietary", Found{Unknown, Nowhere, nil}},

		{"nothing", nil, "", Found{None, Nowhere, nil}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Find(t.Context(), repo(tt.files), "skills/pdf", tt.field)
			if err != nil {
				t.Fatal(err)
			}
			if got.ID != tt.want.ID || got.Place != tt.want.Place || !slices.Equal(got.Files, tt.want.Files) {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestFindAtRepoRoot(t *testing.T) {
	got, err := Find(t.Context(), repo(map[string]string{"LICENSE": text(t, "MIT")}), ".", "")
	if err != nil || got.ID != "MIT" || got.Place != Folder || !slices.Equal(got.Files, []string{"LICENSE"}) {
		t.Errorf("got %+v, %v", got, err)
	}
}

func TestFindErrors(t *testing.T) {
	if _, err := Find(t.Context(), repo(nil), "skills/gone", ""); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a missing folder: got %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Find(ctx, repo(map[string]string{"LICENSE": "x"}), "skills/pdf", ""); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled: got %v", err)
	}
}

// A repo's links may lead anywhere. In the repo they count as what they point
// to; out of it, as a license skl can't read.
func TestFindLinks(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "secret")
	write(t, outside, text(t, "MIT"))
	for _, tt := range []struct{ name, target, want string }{
		{"in the repo", "../../LICENSE", "Apache-2.0"},
		{"out of the repo", outside, Unknown},
		{"broken", "gone", Unknown},
		{"to a folder", "../../docs", "Apache-2.0"}, // so the root's is used
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			write(t, filepath.Join(dir, "LICENSE"), text(t, "Apache-2.0"))
			write(t, filepath.Join(dir, "docs", "a.md"), "")
			write(t, filepath.Join(dir, "skills", "pdf", "SKILL.md"), "")
			if err := os.Symlink(tt.target, filepath.Join(dir, "skills", "pdf", "LICENSE")); err != nil {
				t.Fatal(err)
			}
			root, err := os.OpenRoot(dir)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = root.Close() })
			got, err := Find(t.Context(), root.FS(), "skills/pdf", "MIT")
			if err != nil || got.ID != tt.want {
				t.Errorf("got %+v, %v, want %s", got, err, tt.want)
			}
		})
	}
}

func write(t *testing.T, file, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

// "To know your vault's license, skl reads its LICENSE file, the same way it
// reads an author's, and uses the license setting only when there's no file it
// recognizes."
func TestOwn(t *testing.T) {
	template := func(name string) string {
		data, err := os.ReadFile("../vault/licenses/" + name)
		if err != nil {
			t.Fatal(err)
		}
		return strings.NewReplacer("<year>", "2026", "<holder>", "Some One").Replace(string(data))
	}
	tests := []struct {
		name, license, setting, want string
	}{
		{"init's MIT", template("MIT.txt"), "Apache-2.0", "MIT"},
		{"init's Apache-2.0", template("Apache-2.0.txt"), "MIT", "Apache-2.0"},
		{"init's tag", "SPDX-License-Identifier: GPL-3.0-or-later\n", "MIT", "GPL-3.0-or-later"},
		{"the full text pasted under it", "SPDX-License-Identifier: GPL-3.0-or-later\n\n" + text(t, "GPL-3.0"), "MIT", "GPL-3.0-or-later"},
		{"not recognized", "Ask me.\n", "MIT", "MIT"},
		{"no file", "", "MIT", "MIT"},
		{"no file and none", "", None, None},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			files := map[string]string{}
			if tt.license != "" {
				files["LICENSE"] = tt.license
			}
			if got, err := Own(t.Context(), repo(files), tt.setting); err != nil || got != tt.want {
				t.Errorf("got %q, %v, want %q", got, err, tt.want)
			}
		})
	}
}

func TestClassify(t *testing.T) {
	type row struct {
		id, vault string
		want      Class
		asks      bool
	}
	tests := []row{
		// "That's when no license is found, when skl doesn't recognize it, or
		// when it isn't permissive and isn't your vault's own."
		{None, "MIT", Missing, true},
		{Unknown, "MIT", Unrecognized, true},
		{"CC-BY-NC-4.0", "MIT", NonPermissive, true},
		{"GPL-3.0", "GPL-3.0", VaultsOwn, false},
		{"MIT", "MIT", VaultsOwn, false},
		{"MIT", "GPL-3.0", Permissive, false},
		{"GPL-3.0-or-later", "GPL-3.0-only", NonPermissive, true},

		// "With a choice such as MIT OR GPL-3.0, skl asks only if no choice is
		// permissive or your vault's own."
		{"MIT OR GPL-3.0", "Apache-2.0", Permissive, false},
		{"GPL-3.0 OR MPL-2.0", "MPL-2.0", VaultsOwn, false},
		{"GPL-3.0 OR MPL-2.0", "MIT", NonPermissive, true},
		{"MIT AND CC-BY-NC-4.0", "MIT", NonPermissive, true},
		{"MIT AND ISC", "GPL-3.0", Permissive, false},
		{"MIT AND GPL-3.0", "GPL-3.0", VaultsOwn, false},

		// The list is exact: an exception or "or later" is another license.
		{"Apache-2.0 WITH LLVM-exception", "MIT", NonPermissive, true},
		{"Apache-2.0+", "MIT", NonPermissive, true},

		// A vault under several licenses matches only as a whole.
		{"MPL-2.0 OR GPL-3.0", "MPL-2.0 OR GPL-3.0", VaultsOwn, false},
		{"GPL-3.0", "MPL-2.0 OR GPL-3.0", NonPermissive, true},

		// "A vault with no license (license = none and no LICENSE file) has no
		// license of its own to match, so every license that isn't permissive
		// makes skl ask"
		{"GPL-3.0", None, NonPermissive, true},
		{"MIT", None, Permissive, false},
		{None, None, Missing, true},
	}
	// "These are permissive: MIT, MIT-0, 0BSD, BSD-2-Clause, BSD-3-Clause,
	// Apache-2.0, ISC, Zlib, BSL-1.0, Unlicense and CC0-1.0."
	for _, id := range []string{
		"MIT", "MIT-0", "0BSD", "BSD-2-Clause", "BSD-3-Clause", "Apache-2.0", "ISC", "Zlib", "BSL-1.0", "Unlicense", "CC0-1.0",
	} {
		tests = append(tests, row{id, None, Permissive, false})
	}
	for _, id := range []string{"BSD-4-Clause", "BSD-3-Clause-Clear", "CC-BY-4.0", "WTFPL", "BUSL-1.1", "PostgreSQL"} {
		tests = append(tests, row{id, None, NonPermissive, true})
	}
	for _, tt := range tests {
		got := Classify(tt.id, tt.vault)
		if got != tt.want || got.MayNotFit() != tt.asks {
			t.Errorf("Classify(%q, %q) = %v, asks %v; want %v, %v", tt.id, tt.vault, got, got.MayNotFit(), tt.want, tt.asks)
		}
	}
}
