package license

import (
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	for in, want := range map[string]string{
		"MIT":                   "MIT",
		" mit ":                 "MIT",
		"apache-2.0":            "Apache-2.0",
		"GPL-3.0":               "GPL-3.0",
		"LGPL-2.1+":             "LGPL-2.1+",
		"MIT OR Apache-2.0":     "MIT OR Apache-2.0",
		"(MIT or Apache-2.0)":   "MIT OR Apache-2.0",
		"MIT OR (ISC OR MIT)":   "MIT OR ISC",
		"MIT AND (ISC OR Zlib)": "MIT AND (ISC OR Zlib)",
		"MIT AND ISC OR Zlib":   "MIT AND ISC OR Zlib",
		"GPL-2.0-only WITH Classpath-exception-2.0": "GPL-2.0-only WITH Classpath-exception-2.0",

		"":                              "",
		"Proprietary":                   "",
		"Apache 2.0":                    "",
		"Apache License 2.0":            "",
		"MIT, see LICENSE":              "",
		"MIT/Apache-2.0":                "",
		"MIT OR":                        "",
		"OR MIT":                        "",
		"(MIT":                          "",
		"MIT)":                          "",
		"MIT ISC":                       "",
		"MIT Or ISC":                    "",
		"MIT WITH":                      "",
		"MIT WITH MIT":                  "",
		"LicenseRef-mine":               "",
		"NOASSERTION":                   "",
		"none":                          "",
		"Complete terms in LICENSE.txt": "",
		strings.Repeat("(", 1<<20):      "",
	} {
		got := ""
		if e, ok := parse(in); ok {
			got = e.String()
		}
		if got != want {
			t.Errorf("parse(%.40q) = %q, want %q", in, got, want)
		}
	}
}
