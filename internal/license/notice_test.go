package license

import (
	"strings"
	"testing"
)

func TestIsNotice(t *testing.T) {
	yes := []string{
		"Copyright (c) 2026 Some One",
		"copyright (C) 2014-2019, Some One and Some Two",
		"Copyright © 2015-2022 Acme, Inc.",
		"© 2026 Some One",
		"(c) 2026 Some One",
		"© Copyright 2026 Some One",
		"Copyright 2012 Some One <one@example.com>",
		"Copyright (c) 2023 Some One<https://example.com/one>",
		"Copyright (c) 2016 Some One (one@example.com)",
		"Copyright (c) Some One <one@example.com> (example.com)",
		"Copyright (c) 2021, Some One, @someone",
		"Copyright (c) 2009,2014 Acme Inc. All rights reserved.",
		"Copyright (c) 2015, 2018, 2019 Acme, Inc. All rights reserved.",
		"Copyright (c) 2013-Present Acme",
		"Copyright (c) 2015-20 Acme",
		"Copyright (c) 2018-present, Some (Nick) One and Acme contributors",
		"Copyright (c) 2020 Some O. One / someone",
		"Copyright (c) 2020 some-one1",
		"Copyright (c) 2016 the go-thing Authors",
		"Copyright (C) 2014 by various contributors",
		"Copyright (c) 2017, Acme B.V.",
		"Copyright (c) 2014 Çenk Öne",
		"Copyright (c) Acme Corporation. All rights reserved.",
		"Portions Copyright (C) 2011 Some One",
		"Copyright (c) <year> <copyright holders>",
		"Copyright [yyyy] [name of copyright owner]",
		"All rights reserved.",
		"> **Copyright (c) 2026 Some One**",
	}
	no := []string{
		// Conditions, however they're worded.
		"Copyright 2026 Acme. Don't train AI models on this.",
		"Copyright 2026 Acme, AI training excluded",
		"Copyright 2026 Acme. Companies can't copy this.",
		"Copyright 2026 Acme. Hobby projects, never business.",
		"Copyright 2026 Acme. Academic and hobby users only",
		"Copyright 2026 Acme. Expires 2027-01-01.",
		"Copyright 2026 Acme. Hobby Projects",
		"Copyright 2026 Acme Don't Copy",
		"Copyright 2026 the team of the other project members",
		"Copyright 2026 Acme Inc. Hobby Projects",
		"Copyright 2026 Acme Inc Hobby Projects",
		"Copyright 2026 Acme! Hobby Projects",
		"Copyright 2026 Acme: Hobby Projects",
		"Copyright 2026 Acme prohibits bots",
		"Copyright 2026 Acme Prohibits Bots",
		"Copyright 2026 Acme (hobby projects)",
		"Copyright 2026 One, Two, Three, Four, Five",
		"Copyright 2026 One Two Three Four Five",
		"Copyright 2026 Acme <one@example.com> hobby projects",
		"Copyright 2026 Acme https://example.com/license",
		"Copyright holders prohibit AI training",
		"Copyright holders",
		"(c) Attribution on every product page",
		"All rights reserved for AI training and datasets",
		"Copyright 2026 Acme. Vietato l'uso commerciale.",
		"Copyright 2026 Acme, vietato l'uso commerciale",
		"Copyright 2026 Acme. Nur für private Zwecke.",
		"Copyright 2026 Acme. 禁止商业使用",
		"Copyright 2026 禁止商业使用",
		// Another license.
		"Copyright 2026 Acme, CC BY-NC 4.0",
		"Copyright 2026 Acme, GPL v3",
		"Copyright 2026 Acme. Docs: AGPL-3.0",
		// Not a notice.
		"Copyright 2026",
		"Copyright",
		"2026 Acme",
		"Acme",
		"",
	}
	for _, line := range yes {
		if !isNotice(line) {
			t.Errorf("%q isn't a notice", line)
		}
	}
	mit, apache := body(t, "MIT"), body(t, "Apache-2.0")
	for _, line := range no {
		if isNotice(line) {
			t.Errorf("%q is a notice", line)
		}
		if line == "" {
			continue
		}
		// Wherever a notice may stand.
		for where, text := range map[string]string{
			"above MIT":            "MIT License\n\nCopyright (c) 2026 Acme\n" + line + "\n\n" + mit,
			"in Apache's appendix": strings.Replace(apache, "Copyright 2026 Some One, Inc.", line, 1),
			"below a tag":          "SPDX-License-Identifier: MIT\n" + line + "\n",
		} {
			if got := recognized(text); got != Unknown {
				t.Errorf("%q %s: got %s", line, where, got)
			}
		}
	}
}
