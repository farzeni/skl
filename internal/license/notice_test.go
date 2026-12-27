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
		"Copyright (c) 2023 Some One<https://github.com/someone>",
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
		"Copyright (c) [year], [fullname]",
		// Holders that are SPDX families, or near a listed word, too.
		"Copyright (C) 2007 Free Software Foundation, Inc. <https://fsf.org/>",
		"Copyright 2026 MIT",
		"Copyright (c) 2026 The Apache Software Foundation",
		"Copyright (c) 2026 Intel Corporation",
		"Copyright (c) 2026 Python Software Foundation",
		"Copyright (c) 2026 Noah Trainor and Nora Allan",
		"Copyright (c) 2014 by Samuel One",
		"Copyright (c) 2026 Some Batiz-One",
		"Copyright (c) 2026 HashiCorp, Inc.",
		"Copyright (c) 2026 Some One <https://github.com/some-one>",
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
		"Copyright 2026 One-Two-Three-Four-Five",
		"Copyright 2026 Acme bars bots",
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
		"Copyright 2026 Acme, hobby-projects-exclusively",
		"Copyright 2026 Acme, hobbyists-exclusively",
		"Copyright 2026 Acme, hobby-projects-here",
		"Copyright 2026 Acme, noncommercially",
		"Copyright 2026 Acme, NonCommercialUse",
		"Copyright 2026 Acme, Non Commercial",
		"Copyright 2026 Acme, NoAI",
		"Copyright 2026 Acme, noai",
		"Copyright 2026 Acme, no-bots",
		"Copyright 2026 Acme, notraining",
		"Copyright 2026 Acme, permissive",
		"Copyright 2026 Acme, research",
		"Copyright 2026 Acme https://github.com/bots-go-away-now",
		"Copyright 2026 Acme, OnlyBots",
		"Copyright 2026 Acme, Training Prohibited",
		"Copyright 2026 Acme, EXCEPT BOTS",
		"Copyright 2026 Acme, Personal Use",
		"Copyright 2026 Acme, personaluse",
		"Copyright 2026 Acme, Research Projects",
		"Copyright 2026 Acme, Educational Projects",
		"Copyright 2026 Acme, Evaluation Copy",
		"Copyright 2026 Acme https://commonsclause.com",
		"Copyright 2026 Acme https://creativecommons.org/by-nc/4.0",
		"Copyright 2026 Acme https://acme.com/eula",
		"Copyright 2026 Acme https://acme.com/hobby",
		"Copyright 2026 Acme https://github.com/acme/hobby",
		"Copyright 2026 Acme https://github.com/no-ai",
		"Copyright 2026 Acme https://not-for-bots.com",
		"Copyright 2026 Acme https://bots-may-go-away.com",
		"Copyright 2026 Acme <no-ai@acme.com>",
		"Copyright 2026 Acme @NoAITraining",
		"Copyright 2026 Acme (hobbyists-exclusively.please)",
		// Another license.
		"Copyright 2026 Acme, CC BY-NC 4.0",
		"Copyright 2026 Acme, GPL v3",
		"Copyright 2026 Acme, GPLv3",
		"Copyright 2026 Acme (GPLv3)",
		"Copyright 2026 Acme GPLv2",
		"Copyright 2026 Acme, gplv3",
		"Copyright 2026 Acme, GPL3",
		"Copyright 2026 Acme, AGPLv3",
		"Copyright 2026 Acme, LGPLv3only",
		"Copyright 2026 Acme, MPLv2",
		"Copyright 2026 Acme, mplv2",
		"Copyright 2026 Acme, Apache2",
		"Copyright 2026 Acme, Apache-2.0",
		"Copyright 2026 Acme, MIT-0",
		"Copyright 2026 Acme, ELv2",
		"Copyright 2026 Acme, Elastic",
		"Copyright 2026 Acme, SSPL",
		"Copyright 2026 Acme, BUSL",
		"Copyright 2026 Acme, EUPL",
		"Copyright 2026 Acme, WTFPL",
		"Copyright 2026 Acme, OSL-3.0",
		"Copyright 2026 Acme, PolyForm Shield",
		"Copyright 2026 Acme, BY-NC-SA",
		"Copyright 2026 Acme, by-nc",
		"Copyright 2026 Acme, BY NC SA",
		"Copyright 2026 Acme, CC-BY",
		"Copyright 2026 Acme, CCBYNC",
		"Copyright 2026 Acme, BYNC",
		"Copyright 2026 Acme, MIT_CMU",
		"Copyright 2026 Acme https://mit-cmu.com",
		"Copyright 2026 Acme, Unicode-DFS",
		"Copyright 2026 Acme, X11-Extras",
		"Copyright 2026 Acme, WithOut Bots",
		"Copyright 2026 Acme, Creative Commons",
		"Copyright 2026 Acme, Commons Clause",
		"Copyright 2026 Acme / Licence",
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
	if isNotice("Copyright 2026 Acme " + strings.Repeat("the ", 2) + strings.Repeat(" ", maxNotice)) {
		t.Error("a notice of any length")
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

// No SPDX id passes for a holder, but for the single words in alsoNames.
func TestNoticeRefusesIDs(t *testing.T) {
	mit, bsd3 := body(t, "MIT"), body(t, "BSD-3-Clause")
	for id := range strings.FieldsSeq(licenseList) {
		if alsoNames[strings.ToLower(id)] {
			continue
		}
		for _, name := range []string{id, strings.ToLower(id), strings.ReplaceAll(id, "-", ""), "(" + id + ")", "@" + id} {
			if isNotice("Copyright 2026 Acme, " + name) {
				t.Errorf("%s reads as a holder", name)
			}
		}
		if got := recognized("Copyright 2026 Acme, " + id + "\n\n" + mit); got != Unknown {
			t.Errorf("%s above MIT: got %s", id, got)
		}
		if got := recognized(strings.ReplaceAll(bsd3, "Some One, Inc.", id)); got != Unknown {
			t.Errorf("%s as a name in BSD-3-Clause: got %s", id, got)
		}
	}
	for name := range alsoNames {
		if !families()[name] {
			t.Errorf("%s is an exception to nothing", name)
		}
	}
}
