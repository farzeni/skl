package license

import (
	"embed"
	"fmt"
	"regexp"
	"strings"
	"sync"
)

// texts/<SPDX id>.txt are the reference texts, byte for byte as published:
// some may be copied but not changed. What a reference leaves open is in
// openings. texts/README.md says where each comes from.
//
//go:embed texts/*.txt
var texts embed.FS

// opening is what differs between copies of a license.
type opening struct {
	titles []string // the headings a copy may have above the text
	from   string   // where the text starts, below the title and notice; "" is the top
	marks  []string // old, new, …: what to replace with a mark, each found once
}

// The marks:
//
//	%name    a holder's name, as isHolder reads it
//	%notice  a copyright notice, as isNotice reads it
//	%[ … %]  a part some copies don't have
var openings = map[string]opening{
	"MIT": {
		titles: []string{"MIT License", "The MIT License", "MIT License (MIT)", "The MIT License (MIT)", "MIT License (Expat)"},
		from:   "Permission is hereby granted",
		marks: []string{
			"this permission notice", "this permission notice %[ (including the next paragraph) %]",
			"THE AUTHORS OR COPYRIGHT HOLDERS", "%name",
			"USE OR OTHER DEALINGS IN THE SOFTWARE.", "USE OR OTHER DEALINGS IN THE SOFTWARE. %[ http://www.opensource.org/licenses/mit-license.php %]",
		},
	},
	"MIT-0": {
		titles: []string{"MIT No Attribution", "MIT No Attribution License", "MIT-0", "MIT No Attribution License (MIT-0)"},
		from:   "Permission is hereby granted",
		marks:  []string{"THE AUTHORS OR COPYRIGHT HOLDERS", "%name"},
	},
	"0BSD": {
		titles: []string{"BSD Zero Clause License", "Zero-Clause BSD", "0BSD", "BSD Zero Clause License (0BSD)"},
		from:   "Permission to use",
		marks:  iscMarks,
	},
	"ISC": {
		titles: []string{"ISC License", "The ISC License", "ISC License (ISC)"},
		from:   "Permission to use",
		marks:  iscMarks,
	},
	"BSD-2-Clause": {
		titles: []string{"BSD 2-Clause License", "The BSD 2-Clause License", `BSD 2-Clause "Simplified" License`, "Simplified BSD License", "BSD License"},
		from:   "Redistribution and use",
		marks:  bsdMarks,
	},
	"BSD-3-Clause": {
		titles: []string{
			"BSD 3-Clause License", "The BSD 3-Clause License", `BSD 3-Clause "New" or "Revised" License`,
			"New BSD License", "Revised BSD License", "BSD License",
		},
		from: "Redistribution and use",
		marks: append([]string{
			"the name of the copyright holder nor the names of its contributors",
			"the %[ name %] %[ names %] of %name nor the names of %[ its %] %[ the %] contributors",
		}, bsdMarks...),
	},
	"Zlib": {
		titles: []string{"zlib License", "The zlib License", "zlib/libpng license"},
		from:   "This software is provided",
	},
	"BSL-1.0": {
		titles: []string{"Boost Software License - Version 1.0 - August 17th, 2003", "Boost Software License 1.0 (BSL-1.0)"},
		from:   "Permission is hereby granted",
	},
	"Unlicense": {
		titles: []string{"The Unlicense", "Unlicense"},
		marks: []string{
			"For more information, please refer to <http://unlicense.org/>",
			"%[ For more information, please refer to <http://unlicense.org/> %]",
		},
	},
	"Apache-2.0": {marks: []string{
		"END OF TERMS AND CONDITIONS", "%[ END OF TERMS AND CONDITIONS %]",
		"APPENDIX: How to apply", "%[ %[ APPENDIX: How to apply",
		"Copyright [yyyy] [name of copyright owner]", "%] %notice %[ %notice %]",
		"See the License for the specific language governing permissions and limitations under the License.",
		"See the License for the specific language governing permissions and limitations under the License. %]",
	}},
	// Copies differ in the FSF's address, or have its URL, and may end where
	// the terms do.
	"GPL-2.0": {marks: []string{
		"<https://fsf.org/>", fsfAddress,
		"How to Apply These Terms", "%[ How to Apply These Terms",
		"see <https://www.gnu.org/licenses/>", fsfWrite,
		"<signature of Moe Ghoul>, 1 April 1989 Moe Ghoul, President of Vice", viceSignature + "1 April 1989 " + vicePresident,
		"use the GNU Lesser General Public License instead of this License.", "use the GNU Lesser General Public License instead of this License. %]",
	}},
	"LGPL-2.1": {marks: []string{
		"<https://fsf.org/>", fsfAddress,
		"How to Apply These Terms", "%[ How to Apply These Terms",
		"see <https://www.gnu.org/licenses/>", fsfWrite,
		"<signature of Moe Ghoul>, 1 April 1990 Moe Ghoul, President of Vice", viceSignature + "1 April 1990 " + vicePresident,
		"That's all there is to it!", "That's all there is to it! %]",
	}},
	"GPL-3.0": {marks: []string{
		"How to Apply These Terms", "%[ How to Apply These Terms",
		"<https://www.gnu.org/licenses/why-not-lgpl.html>.", "<https://www.gnu.org/licenses/why-not-lgpl.html>. %]",
	}},
	"AGPL-3.0": {marks: []string{
		"How to Apply These Terms", "%[ How to Apply These Terms",
		"For more information on this, and how to apply and follow the GNU AGPL, see <https://www.gnu.org/licenses/>.",
		"For more information on this, and how to apply and follow the GNU AGPL, see <https://www.gnu.org/licenses/>. %]",
	}},
	"CC-BY-4.0":       {marks: ccMarks},
	"CC-BY-SA-4.0":    {marks: ccMarks},
	"CC-BY-NC-4.0":    {marks: ccMarks},
	"CC-BY-ND-4.0":    {marks: ccMarks},
	"CC-BY-NC-SA-4.0": {marks: ccMarks},
	"CC-BY-NC-ND-4.0": {marks: ccMarks},
}

const (
	fsfAddress    = "%[ <https://fsf.org/> %] %[ 51 Franklin Street, Fifth Floor, Boston, MA 02110-1301 USA %]"
	fsfWrite      = "%[ see <https://www.gnu.org/licenses/> %] %[ write to the Free Software Foundation, Inc., 51 Franklin Street, Fifth Floor, Boston, MA 02110-1301 USA %]"
	viceSignature = "<signature of %[ Moe Ghoul %] %[ Ty Coon %]>, "
	vicePresident = "%[ Moe Ghoul %] %[ Ty Coon %], President of Vice"
)

var iscMarks = []string{
	"and/or distribute", "and %[ or %] distribute",
	"THE AUTHOR DISCLAIMS", "%name DISCLAIMS",
	"SHALL THE AUTHOR BE", "SHALL %name BE",
}

var bsdMarks = []string{
	"BY THE COPYRIGHT HOLDERS AND CONTRIBUTORS", "BY %name",
	"SHALL THE COPYRIGHT HOLDER OR CONTRIBUTORS BE", "SHALL %name BE",
}

const ccDedication = "The text of the Creative Commons public licenses is dedicated to the public domain under the CC0 Public Domain Dedication."

var ccMarks = []string{
	"wiki.creativecommons.org/Considerations_for_licensors", "%[ wiki.creativecommons.org/Considerations_for_licensors %]",
	"wiki.creativecommons.org/Considerations_for_licensees", "%[ wiki.creativecommons.org/Considerations_for_licensees %]",
	ccDedication, "%[ " + ccDedication + " %]",
}

type reference struct {
	id     string
	titles [][]string // in words
	body   []token
}

// references reads the embedded texts, once, when first needed. They are fixed
// when skl is built and every test reads them, so a mistake here panics.
var references = sync.OnceValue(func() []reference {
	files, err := texts.ReadDir("texts")
	if err != nil {
		panic(err)
	}
	var out []reference
	for _, f := range files {
		id := strings.TrimSuffix(f.Name(), ".txt")
		data, err := texts.ReadFile("texts/" + f.Name())
		if err != nil {
			panic(err)
		}
		o := openings[id]
		r := reference{id: id, body: tokens(o.mark(id, string(data)))}
		for _, t := range o.titles {
			r.titles = append(r.titles, plain(words(t)))
		}
		out = append(out, r)
	}
	return out
})

// mark cuts and marks a published text.
func (o opening) mark(id, text string) string {
	at := strings.Index(text, o.from)
	if at < 0 {
		panic(fmt.Sprintf("license: %s has no %q", id, o.from))
	}
	text = text[at:]
	for i := 0; i < len(o.marks); i += 2 {
		// Its words, however the text is wrapped.
		old := regexp.MustCompile(strings.ReplaceAll(regexp.QuoteMeta(o.marks[i]), " ", `\s+`))
		if n := len(old.FindAllString(text, -1)); n != 1 {
			panic(fmt.Sprintf("license: %s has %q %d times", id, o.marks[i], n))
		}
		text = old.ReplaceAllLiteralString(text, o.marks[i+1])
	}
	return text
}
