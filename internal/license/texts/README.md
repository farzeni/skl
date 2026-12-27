# License texts

One file per license skl recognizes, named by its SPDX id, byte for byte as published. `recognize.go` compares a license file with these word by word, ignoring case, punctuation, layout and list numbers. A license that isn't here is `unknown`, and skl asks.

Don't edit these files: the GNU licenses, for one, may be copied but not changed, and a test checks their sha256. What may differ between copies, such as the title and the holder's name, is in `references.go`.

## Where they come from

Read 2026-12-27:

| Files | Source | Terms of the text |
|---|---|---|
| `GPL-2.0`, `GPL-3.0` | gnu.org | "Everyone is permitted to copy and distribute verbatim copies of this license document, but changing it is not allowed." |
| `LGPL-2.1`, `LGPL-3.0` | Debian's `/usr/share/common-licenses` | The same. |
| `AGPL-3.0` | [github/choosealicense.com](https://github.com/github/choosealicense.com), without the page's front matter | The same. |
| `CC-BY-*`, `CC0-1.0` | creativecommons.org `legalcode.txt` | CC0: Creative Commons dedicates the text of its licenses to the public domain. |
| `Apache-2.0` | apache.org | Published to be copied with the works it covers. |
| `MPL-2.0` | mozilla.org | Published to be copied with the works it covers. |
| the others | [SPDX license list](https://github.com/spdx/license-list-data) v3.29.0, `text/` | Published to be copied with the works they cover. |

They are used only to compare: none of them applies to skl.

`../spdx/licenses.txt` and `../spdx/exceptions.txt` are the ids in the same SPDX release:

```sh
jq -r '.licenses[].licenseId' json/licenses.json | LC_ALL=C sort > licenses.txt
jq -r '.exceptions[].licenseExceptionId' json/exceptions.json | LC_ALL=C sort > exceptions.txt
```
