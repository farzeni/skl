# License texts

One file per license skl recognizes, named by its SPDX id. `recognize.go` compares a license file with these word by word, ignoring case, punctuation, layout and list numbers. A license that isn't here is `unknown`, and skl asks.

Marks:

- `%name` stands for one to 15 words, such as the holder's name, none of them a word a condition would use (`terms` in `recognize.go`).
- `%[ … %]` is a part some copies don't have.

The title and the copyright lines above a short license aren't in its file: titles are in `recognize.go`.

## Where they come from

Each publisher's own plain text, read 2026-12-27, with only the marks added:

| Files | Source | Terms of the text |
|---|---|---|
| `GPL-2.0`, `GPL-3.0` | gnu.org | Verbatim copies allowed. |
| `LGPL-2.1`, `LGPL-3.0`, `AGPL-3.0` | the FSF's texts, as github/choosealicense.com carries them | Verbatim copies allowed. |
| `CC-BY-*`, `CC0-1.0` | creativecommons.org `legalcode.txt` | CC0: Creative Commons dedicates the text of its licenses to the public domain. |
| `Apache-2.0` | apache.org | Published to be copied with the works it covers. |
| `MPL-2.0` | mozilla.org | Published to be copied with the works it covers. |
| the others | [SPDX license list](https://github.com/spdx/license-list-data) v3.29.0, `text/` | Published to be copied with the works they cover. |

They are the licenses' own words, used only to compare; none of them applies to skl. The marks are for the matcher: don't use these files as a license.

`../spdx/licenses.txt` and `../spdx/exceptions.txt` are the ids in the same SPDX release:

```sh
jq -r '.licenses[].licenseId' json/licenses.json | LC_ALL=C sort > licenses.txt
jq -r '.exceptions[].licenseExceptionId' json/exceptions.json | LC_ALL=C sort > exceptions.txt
```
