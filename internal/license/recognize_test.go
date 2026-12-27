package license

import (
	"crypto/sha256"
	"fmt"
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
				{"as published", published(t, r.id), r.id},
				{"filled in", whole, r.id},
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
		{"a condition where a name goes", strings.ReplaceAll(mit, "SHALL Some One, Inc. BE", "SHALL commercial users BE"), Unknown},
		{"a sentence where a name goes", strings.ReplaceAll(bsd3, `BY Some One, Inc. "AS IS"`, `BY Acme. No bots. This comes "AS IS"`), Unknown},
		{"more than names where a name goes", strings.ReplaceAll(bsd3, "of Some One, Inc. nor", "of Acme or its AI training partners nor"), Unknown},
		{"a license where a name goes", strings.ReplaceAll(bsd3, "Some One, Inc.", "Acme GPLv3"), Unknown},
		{"a URL where a name goes", strings.ReplaceAll(bsd3, "of Some One, Inc. nor", "of Acme https://example.com nor"), Unknown},
		{"a name run into the text", strings.ReplaceAll(bsd3, "of Some One, Inc. nor", "of Acme.nor"), Unknown},
		{"a long text where a name goes", strings.ReplaceAll(mit, "Some One", strings.Repeat("one ", 20)), Unknown},
		{"a long notice", "Copyright 2026 " + strings.Repeat("one ", 30) + "\n\n" + mit, Unknown},
		{"only a title", "MIT License\n\nCopyright 2026 One\n", Unknown},
		{"only a name", "MIT\n", Unknown},
		{"a link", "https://opensource.org/licenses/MIT\n", Unknown},
		{"two notices in Apache's appendix", strings.Replace(body(t, "Apache-2.0"), "Some One, Inc.", "One\n   Copyright 2019 Two", 1), "Apache-2.0"},
		{"empty", "", Unknown},
		{"struck through", strings.ReplaceAll(mit, "without restriction", "~~without restriction~~"), Unknown},
		{"in an HTML comment", "<!--\n" + mit + "\n-->\nAsk me first.\n", Unknown},
		{"in an HTML comment, all of it", "<!--\n" + mit + "\n-->\n", Unknown},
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

// The texts are byte for byte as published: the GNU licenses, for one, may be
// copied but not changed.
var checksums = map[string]string{
	"0BSD":            "e3f18c71e10d673590eb9856c1d79dd3b4b0d65404efb5e8584dbede7edd608b",
	"AGPL-3.0":        "8486a10c4393cee1c25392769ddd3b2d6c242d6ec7928e1414efff7dfb2f07ef",
	"Apache-2.0":      "cfc7749b96f63bd31c3c42b5c471bf756814053e847c10f3eb003417bc523d30",
	"BSD-2-Clause":    "f32fb3b417a194167cfad068223fc975ba96c5960513a10f66a3c28720aec1df",
	"BSD-3-Clause":    "5a93d5831e1297ab10fe643e1a631e83be392896da14ee2951285a79012df69d",
	"BSL-1.0":         "84c6ef3ea9e3254a54d0acf5d3e0c61ae011b8fef7dd6940591cf060e6380a8f",
	"CC-BY-4.0":       "9ba9550ad48438d0836ddab3da480b3b69ffa0aac7b7878b5a0039e7ab429411",
	"CC-BY-NC-4.0":    "41003d4a74749c0220e33dd415042164b5a1093ed401f36277234f772d22d3d0",
	"CC-BY-NC-ND-4.0": "38762e3777f4ec00a6f769062a7c3f704fb78ce08303ecff88558da4c49cf9ea",
	"CC-BY-NC-SA-4.0": "e66c269d4819aaab34b49ef5220c4ddab6756f21bb5180761a4eb8561f2b7bbd",
	"CC-BY-ND-4.0":    "9cc97638cf0185884ac800144b6246c7772f94ff2cc70686afa9574aaea4fa2b",
	"CC-BY-SA-4.0":    "28a9529c7d0bb4dc51f4bf5c116a3d16ef247a052f7591466768ddf563fd1cf5",
	"CC0-1.0":         "a2010f343487d3f7618affe54f789f5487602331c0a8d03f49e9a7c547cf0499",
	"GPL-2.0":         "edaef632cbb643e4e7a221717a6c441a4c1a7c918e6e4d56debc3d8739b233f6",
	"GPL-3.0":         "3972dc9744f6499f0f9b2dbf76696f2ae7ad8af9b23dde66d6af86c9dfb36986",
	"ISC":             "521c6f0ed8e64736684f89843d16a4df6b4b7449acbcfc6ca6630a3037ca8c53",
	"LGPL-2.1":        "20e50fe7aae3e56378ebf0417d9de904f55a0e61e4df315333e632a4d3555d95",
	"LGPL-3.0":        "e3a994d82e644b03a792a930f574002658412f62407f5fee083f2555c5f23118",
	"MIT-0":           "59746d6285ffa44bfc7ecada352aa5d6a20dc8eab418a60ce091cc739012c135",
	"MIT":             "b05785f9f18e6716bab63424b11454513b9943a222595b70411009202fc592b5",
	"MPL-2.0":         "3f3d9e0024b1921b067d6f7f88deb4a60cbe7a78e76c64e3f1d7fc3b779b9d04",
	"Unlicense":       "0bdebfeda07d45dada625ae1317c6f833186e798b171d0db640bcf32e92a8240",
	"Zlib":            "bfb1112d49db5b1daecdfef24bd7e2f3ea0bafb33aa67aa0ab51e2bf8407c03d",
}

func TestTextsUnchanged(t *testing.T) {
	if refs := references(); len(refs) != len(checksums) || len(openings) > len(checksums) {
		t.Errorf("%d texts, %d openings, %d checksums", len(refs), len(openings), len(checksums))
	}
	for id, want := range checksums {
		if got := fmt.Sprintf("%x", sha256.Sum256([]byte(published(t, id)))); got != want {
			t.Errorf("%s changed: sha256 %s", id, got)
		}
	}
}
