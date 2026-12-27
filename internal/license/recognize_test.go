package license

import (
	"slices"
	"strings"
	"testing"
)

func recognized(text string) string {
	if e, ok := recognize(text); ok {
		return e.String()
	}
	return Unknown
}

// Every reference is recognized as itself, and as nothing once it says anything
// more, less or else.
func TestRecognizeReferences(t *testing.T) {
	refs := references()
	if len(refs) != 23 {
		t.Errorf("%d references", len(refs))
	}
	for _, id := range permissive {
		if !slices.ContainsFunc(refs, func(r reference) bool { return r.id == id }) {
			t.Errorf("no text for %s, a permissive license", id)
		}
	}
	for _, r := range refs {
		t.Run(r.id, func(t *testing.T) {
			t.Parallel()
			if _, ok := lists().licenses[strings.ToLower(r.id)]; !ok {
				t.Error("not an SPDX id")
			}
			whole := text(t, r.id)
			fields := strings.Fields(body(t, r.id))
			middle := len(fields) / 2
			with := func(word string) string {
				return strings.Join(slices.Concat(fields[:middle], []string{word}, fields[middle:]), " ")
			}
			for _, tt := range []struct{ name, text, want string }{
				{"as published", whole, r.id},
				{"no title or notice", body(t, r.id), r.id},
				{"rewrapped, in capitals", strings.ToUpper(strings.Join(fields, " ")), r.id},
				{"Windows line ends and a BOM", "\uFEFF" + strings.ReplaceAll(whole, "\n", "\r\n"), r.id},
				{"its tag above", "SPDX-License-Identifier: " + r.id + "\n" + whole, r.id},
				{"another tag above", "SPDX-License-Identifier: WTFPL\n" + whole, Unknown},
				{"a condition below", whole + "\nNon-commercial use only.\n", Unknown},
				{"a condition above", "Non-commercial use only.\n" + whole, Unknown},
				{"a condition in the notice", "Copyright 2026 Some One. Not for commercial use.\n" + body(t, r.id), Unknown},
				{"a word more", with("not"), Unknown},
				{"a word less", strings.Join(slices.Delete(slices.Clone(fields), 20, 21), " "), Unknown},
				{"half of it", strings.Join(fields[:middle], " "), Unknown},
				{"another license below", whole + "\n" + "Do what you want with it.\n", Unknown},
			} {
				if got := recognized(tt.text); got != tt.want {
					t.Errorf("%s: got %s, want %s", tt.name, got, tt.want)
				}
			}
		})
	}
}

func TestRecognize(t *testing.T) {
	mit, bsd2, bsd3 := body(t, "MIT"), body(t, "BSD-2-Clause"), body(t, "BSD-3-Clause")
	for _, tt := range []struct{ name, text, want string }{
		{"several notices", "The MIT License (MIT)\n=====\n\nCopyright (c) 2019 One\nPortions copyright © 2020 Two and contributors\n(c) 2021 Three\nAll rights reserved.\n" + mit, "MIT"},
		{"an unfilled notice", "MIT License\n\nCopyright (c) [year] [fullname]\n\n" + mit, "MIT"},
		{"in Markdown", "# MIT License\n\n**Copyright (c) 2026 One**\n\n> " + strings.ReplaceAll(mit, "\n", "\n> "), "MIT"},
		{"another license's title", "BSD 2-Clause License\n\n" + bsd3, Unknown},
		{"another holder in the text", strings.ReplaceAll(bsd3, "nor the names of", "nor any names of"), Unknown},
		{"two licenses", "MIT License\n\n" + mit + "\n---\n\n" + bsd2, Unknown},
		{"a condition where a name goes", strings.ReplaceAll(mit, "SHALL Some One, Inc. BE", "SHALL commercial use BE"), Unknown},
		{"a long text where a name goes", strings.ReplaceAll(mit, "Some One", strings.Repeat("one ", 20)), Unknown},
		{"a long notice", "Copyright 2026 " + strings.Repeat("one ", 30) + "\n\n" + mit, Unknown},
		{"only a title", "MIT License\n\nCopyright 2026 One\n", Unknown},
		{"only a name", "MIT\n", Unknown},
		{"a link", "https://opensource.org/licenses/MIT\n", Unknown},
		{"empty", "", Unknown},
		{"a tag", "SPDX-License-Identifier: EUPL-1.2\n", "EUPL-1.2"},
		{"a tag in a comment", "<!-- SPDX-License-Identifier: MIT OR Apache-2.0 -->\n", "MIT OR Apache-2.0"},
		{"a tag and a notice", "SPDX-FileCopyrightText\nSPDX-License-Identifier: MIT\n", Unknown},
		{"a tag that isn't an id", "SPDX-License-Identifier: LicenseRef-mine\n", Unknown},
		{"two tags", "SPDX-License-Identifier: MIT\nSPDX-License-Identifier: GPL-3.0-only\n", Unknown},
		{"a tag and other text", "SPDX-License-Identifier: MIT\n\nAsk me first.\n", Unknown},
	} {
		if got := recognized(tt.text); got != tt.want {
			t.Errorf("%s: got %s, want %s", tt.name, got, tt.want)
		}
	}
}

// A file far longer than any license isn't read whole.
func TestTooLong(t *testing.T) {
	long := text(t, "MIT") + strings.Repeat("\n", maxSize)
	got, err := Find(t.Context(), repo(map[string]string{"LICENSE": long}), "skills/pdf", "")
	if err != nil || got.ID != Unknown {
		t.Errorf("got %+v, %v", got, err)
	}
}
