package redact

import (
	"regexp"
	"testing"
)

// docs/reference/repos.md "How a reference is stored": "skl drops the password
// and keeps the user". What skl prints follows the same rule.
func TestURLs(t *testing.T) {
	for _, tt := range []struct{ in, want string }{
		{"https://you:s3cret@git.example.com/you/skills", "https://you:xxxxx@git.example.com/you/skills"},
		{"ssh://git:s3cret@git.example.com:2222/team/skills", "ssh://git:xxxxx@git.example.com:2222/team/skills"},
		{"https://you:@git.example.com/x", "https://you:xxxxx@git.example.com/x"},
		{"https://:s3cret@git.example.com/x", "https://:xxxxx@git.example.com/x"},
		{"https://you@example.com:s3cret@git.example.com/x", "https://you@example.com:xxxxx@git.example.com/x"},
		{"https://you:s3cret@[::1]:8443/x", "https://you:xxxxx@[::1]:8443/x"},
		{"-https://you:s3cret@h/a/b//pdf", "-https://you:xxxxx@h/a/b//pdf"},

		// A character that should have been escaped.
		{"https://you:sec'ret@h/x", "https://you:xxxxx@h/x"},
		{`'https://you:sec'\''ret@h/x'`, "'https://you:xxxxx@h/x'"}, // as a hint quotes it
		{`https://you:sec"ret@h/x`, "https://you:xxxxx@h/x"},
		{"https://you:sec/ret@h/x", "https://you:xxxxx@h/x"},
		{"https://you:sec#ret@h/x", "https://you:xxxxx@h/x"},
		{"https://you:sec?ret@h/x", "https://you:xxxxx@h/x"},
		{"https://you:sec@ret@h/x", "https://you:xxxxx@h/x"},
		{"https://you:sec@a/b#c'ret@h/x", "https://you:xxxxx@h/x"},
		{"https://you:sec ret@h/x", "https://you:xxxxx@h/x"},
		{"https://you:s@c ret@h/x", "https://you:xxxxx@h/x"},
		{"https://you:sec:ret@h/x", "https://you:xxxxx@h/x"},
		{"https://you:sec%ret@h/x", "https://you:xxxxx@h/x"},
		{"https://you:a://b@h/x", "https://you:xxxxx@h/x"},
		{"https://you:123/ret@h/x", "https://you:xxxxx@h/x"}, // not a port
		{"https://you:123#ret@h/x", "https://you:xxxxx@h/x"},
		{"https://you:123@h/x", "https://you:xxxxx@h/x"},
		{"https://you:11/@ @h/x", "https://you:xxxxx@h/x"},

		// In a sentence, and more than one.
		{"fatal: unable to access 'https://you:s3cret@h/x/': refused", "fatal: unable to access 'https://you:xxxxx@h/x/': refused"},
		{"a https://u:1@h/x and http://v:2@k/y", "a https://u:xxxxx@h/x and http://v:xxxxx@k/y"},
		{"a https://h/x and http://v:2@k/y", "a https://h/x and http://v:xxxxx@k/y"},

		// A skill set after the URL isn't the password's end.
		{"https://you:s3cret@h/x/@backend", "https://you:xxxxx@h/x/@backend"},
		{"https://you:s3cret@h/x/@backend#v1", "https://you:xxxxx@h/x/@backend#v1"},
		{"skl init https://you:s3cret@h/x @base -@team", "skl init https://you:xxxxx@h/x @base -@team"},
		// An @ that can't be told from the password's end hides more.
		{"https://you:s3cret@h/x#v1@y", "https://you:xxxxx@y"},
		{"https://you:123/ret@h/x#v1@y", "https://you:xxxxx@y"},

		// No password: nothing changes.
		{"https://you@h/you/skills", ""},
		{"ssh://git@h:2222/team/skills", ""},
		{"ssh://git@h:team/skills", ""},
		{"ssh://git@h:team/skills/@backend", ""},
		{"git@h:team/skills.git", ""},
		{"git@h:team/a:b@c", ""},
		{"you/skills#dev", ""},
		{"https://h/a:b@c", ""},
		{"https://h:8443/team/skills/@backend", ""},
		{"https://h:8443/team/skills/@backend#v1", ""},
		{"skl init https://h:8443/you/skills @base", ""},
		{"https://h:8443/x: ask you@example.com", ""},
		{"https://h:8443/t/s//pdf#pkg@1.2.0", ""},
		{"ssh://git@h:2222/t/s//pdf#pkg@1.2.0", ""},
		{"https://h:8443/t/s//pdf#pkg@1.2.0 is someone else's skill", ""},
		{"https://h:443/team/skills@v1", ""},
		// The exception: digits and a slash, and no path after the host. It
		// can't be a repo, and reads as a port and a path.
		{"https://you:123/ret@h", ""},
		{"https://you:123/ret/@h", ""},
		{"https://[::1]:8443/x @base", ""},
		{"can't reach https://h: ask you@example.com", ""},
		{"unable to access 'https://h': ask you@example.com", ""},
		{"file:///tmp/a:b@c", ""},
		{"@hasref: someone/agent-skills/pdf", ""},
		{"", ""},
	} {
		if tt.want == "" {
			tt.want = tt.in
		}
		got := URLs(tt.in)
		if got != tt.want {
			t.Errorf("URLs(%q) = %q, want %q", tt.in, got, tt.want)
		}
		if again := URLs(got); again != got {
			t.Errorf("URLs(%q) = %q, want it unchanged the second time", got, again)
		}
	}
}

// Every short password made of the characters that end or split a URL is hidden
// whole, but for the forms the comment on URLs and passwordEnd name: one that
// starts with a space, and one that reads as a port and a path, then a space.
func TestURLsHidesAnyPassword(t *testing.T) {
	const chars = `a1/#@':?" `
	likePort := regexp.MustCompile(`^(?: |[0-9]*(?:[/?#'":][^@ ]*)?(?:/@[a1]+(?:#[^@ ]*)?)? |[0-9]+/[^ ]*@[^@/ ]+ )`)
	const want = "https://you:xxxxx@git.example.com/you/skills"
	var try func(password string, more int)
	try = func(password string, more int) {
		in := "https://you:" + password + "@git.example.com/you/skills"
		if got := URLs(in); got != want && !likePort.MatchString(password) {
			t.Errorf("URLs(%q) = %q, want %q", in, got, want)
		}
		if more == 0 || t.Failed() {
			return
		}
		for _, c := range chars {
			try(password+string(c), more-1)
		}
	}
	try("", 4)
}
