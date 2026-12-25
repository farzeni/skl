// Package ui is the only package that writes to the terminal. It prints the
// marks of docs/reference/commands.md "Output" on standard error, reports on
// standard output, and asks the questions of "Questions". It prints plain
// lines and never takes over the screen; Bubble Tea runs only while a
// question waits for an answer on a terminal.
package ui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"
	"golang.org/x/term"
	"golang.org/x/text/unicode/norm"

	"github.com/farzeni/skl/internal/redact"
)

// Options are what New needs from the process.
type Options struct {
	Stdin          io.Reader
	Stdout, Stderr io.Writer
	Getenv         func(string) string
	// Yes takes the first answer of every question without showing it.
	Yes bool
	// Command is the command line as typed, such as "skl learn x". A
	// question that can't be asked suggests it again with --yes.
	Command string
	// DryRun sends the plan, the → and + ~ − lines, to standard output: with
	// --dry-run it is what was asked for.
	DryRun bool
}

// UI prints one command's output.
type UI struct {
	stdin       io.Reader
	stdout      io.Writer
	stderr      io.Writer // colorprofile.Writer: escapes are cut to what the terminal shows
	report      io.Writer // stdout, as a colorprofile.Writer, for a report's marks
	reportErr   error     // the first write to report that failed
	plan        io.Writer // where → and + ~ − go: stderr, or stdout for a dry run
	tty         io.Writer // the raw stderr, for Bubble Tea, which needs its fd and its cursor moves
	profile     colorprofile.Profile
	width       int
	interactive bool // stdin and stderr are terminals
	dumb        bool // TERM=dumb: questions are plain lines, no Bubble Tea
	yes         bool
	command     string
	held        string // a step line printed just before the next line, see StepHeld
}

// New returns the UI for the given streams and environment.
func New(o Options) *UI {
	u := newUI(o, pickProfile(o.Stderr, o.Getenv), pickWidth(o.Stderr, o.Getenv),
		isTerminal(o.Stdin) && isTerminal(o.Stderr))
	u.dumb = o.Getenv("TERM") == "dumb"
	u.report = &colorprofile.Writer{Forward: o.Stdout, Profile: pickProfile(o.Stdout, o.Getenv)}
	if o.DryRun {
		u.plan = &colorprofile.Writer{Forward: o.Stdout, Profile: pickProfile(o.Stdout, o.Getenv)}
	}
	return u
}

func newUI(o Options, profile colorprofile.Profile, width int, interactive bool) *UI {
	stderr := &colorprofile.Writer{Forward: o.Stderr, Profile: profile}
	return &UI{
		stdin:       o.Stdin,
		stdout:      o.Stdout,
		stderr:      stderr,
		report:      &colorprofile.Writer{Forward: o.Stdout, Profile: profile},
		plan:        stderr,
		tty:         o.Stderr,
		profile:     profile,
		width:       width,
		interactive: interactive,
		yes:         o.Yes,
		command:     o.Command,
	}
}

// pickProfile is commands.md "Color": color only when standard error is a
// terminal, and never with NO_COLOR (any value) or TERM=dumb. NoTTY writes
// no escapes at all; colorprofile's own NO_COLOR handling still writes
// resets, so skl decides that part itself.
func pickProfile(w io.Writer, getenv func(string) string) colorprofile.Profile {
	if !isTerminal(w) || getenv("NO_COLOR") != "" || getenv("TERM") == "dumb" {
		return colorprofile.NoTTY
	}
	var environ []string
	for _, k := range []string{"TERM", "COLORTERM", "CLICOLOR", "CLICOLOR_FORCE", "TMUX"} {
		if v := getenv(k); v != "" {
			environ = append(environ, k+"="+v)
		}
	}
	return colorprofile.Detect(w, environ)
}

// pickWidth is the terminal's width, else COLUMNS, else 80.
func pickWidth(w io.Writer, getenv func(string) string) int {
	if f, ok := w.(fder); ok {
		if n, _, err := term.GetSize(int(f.Fd())); err == nil && n > 0 {
			return n
		}
	}
	if n, err := strconv.Atoi(getenv("COLUMNS")); err == nil && n > 0 {
		return n
	}
	return 80
}

type fder interface{ Fd() uintptr }

func isTerminal(f any) bool {
	fd, ok := f.(fder)
	return ok && term.IsTerminal(int(fd.Fd()))
}

// Kind is what happened to a loaded skill.
type Kind int

// The kinds of Change, with their marks.
const (
	Loaded   Kind = iota // +
	Replaced             // ~ replaced or updated
	Unloaded             // −
)

// The marks, each with its color. Only the mark is colored; the text stays
// plain, so the line reads the same without color.
var (
	markPlan     = mark("→", lipgloss.NewStyle().Foreground(lipgloss.Cyan))
	markStep     = mark("◇", lipgloss.NewStyle().Faint(true))
	markLoaded   = mark("+", lipgloss.NewStyle().Foreground(lipgloss.Green))
	markReplaced = mark("~", lipgloss.NewStyle().Foreground(lipgloss.Yellow))
	markUnloaded = mark("−", lipgloss.NewStyle().Foreground(lipgloss.Red))
	markAsk      = mark("?", lipgloss.NewStyle().Foreground(lipgloss.Magenta))
	markWarn     = mark("!", lipgloss.NewStyle().Foreground(lipgloss.Yellow).Bold(true))
	markError    = mark("✗", lipgloss.NewStyle().Foreground(lipgloss.Red).Bold(true))
	markDone     = mark("✓", lipgloss.NewStyle().Foreground(lipgloss.Green))
	selected     = lipgloss.NewStyle().Bold(true)
	changeMarks  = [...]string{Loaded: markLoaded, Replaced: markReplaced, Unloaded: markUnloaded}
)

// mark is a mark rendered once with its style. The stderr writer strips or
// downsamples the escapes for the terminal at hand.
func mark(s string, st lipgloss.Style) string { return st.Render(s) }

// Report is standard output, for what the user asked for: a report, a list,
// a URL, a --dry-run plan, --json, help.
func (u *UI) Report() io.Writer { return u.stdout }

// ReportLine prints one line of a report on standard output. Its hint goes after
// " · ", on the line if it fits, else on the next one, so text can be padded up to
// a column for the "·".
func (u *UI) ReportLine(text, hint string) {
	text = Clean(text)
	if hint == "" {
		text = strings.TrimRight(text, " ")
	}
	u.reportLine(u.fitted(text, hint))
}

// ReportWarn is a report's "! <msg> · <hint>". Unlike Warn it goes to standard
// output: the warning is part of what was asked for.
func (u *UI) ReportWarn(msg, hint string) {
	u.reportLine(u.hinted(markWarn, msg, hint))
}

func (u *UI) reportLine(s string) {
	if _, err := fmt.Fprintln(u.report, s); err != nil && u.reportErr == nil {
		u.reportErr = err
	}
}

// ReportErr is the first write that failed, for a report going to a full disk:
// `skl status > status.txt` didn't save it, so the command must say so.
func (u *UI) ReportErr() error { return u.reportErr }

// ReportJSON prints v as indented JSON on standard output. encoding/json escapes
// only what JSON requires, so it also escapes every other control and format
// character: a name from the vault can't drive a terminal that shows the output,
// and a script still gets the real name.
func (u *UI) ReportJSON(v any) error {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return err
	}
	_, err := io.WriteString(u.stdout, escapeControls(b.String()))
	return err
}

// escapeControls writes control and format characters as JSON escapes. The ones
// below U+0020 left in encoded JSON are its own layout, and stay.
func escapeControls(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r < 0x20 || (!unicode.IsControl(r) && !unicode.Is(unicode.Cf, r)) {
			b.WriteRune(r)
			continue
		}
		if hi, lo := utf16.EncodeRune(r); hi != unicode.ReplacementChar {
			fmt.Fprintf(&b, `\u%04x\u%04x`, hi, lo)
			continue
		}
		fmt.Fprintf(&b, `\u%04x`, r)
	}
	return b.String()
}

// Pad cleans s and pads it with spaces to width columns, for a report's columns.
func Pad(s string, width int) string {
	s = Clean(s)
	return s + strings.Repeat(" ", max(0, width-lipgloss.Width(s)))
}

// Width is how many columns s takes once it's clean.
func Width(s string) int { return lipgloss.Width(Clean(s)) }

// Plan prints "→ <what skl is about to do>".
func (u *UI) Plan(format string, a ...any) {
	u.flush()
	fmt.Fprintln(u.plan, markPlan+" "+Clean(fmt.Sprintf(format, a...)))
}

// Step prints "◇ <label> <detail>", the label padded to 10 columns so the
// details line up.
func (u *UI) Step(label, detail string) {
	if detail == "" {
		u.line(markStep + " " + Clean(label))
		return
	}
	u.line(stepLine(label, detail))
}

// StepHint is Step with what to do next, after "·": on the line if it fits,
// else on the next one.
func (u *UI) StepHint(label, detail, hint string) {
	mark, text, _ := strings.Cut(stepLine(label, detail), " ")
	u.line(u.hinted(mark, text, hint))
}

// StepMore continues the step above on a line of its own, lined up with its
// detail: the files a save took.
func (u *UI) StepMore(detail string) {
	u.line(strings.Repeat(" ", Width(stepLine("", ""))) + Clean(detail))
}

func stepLine(label, detail string) string {
	return fmt.Sprintf("%s %-10s %s", markStep, Clean(label), Clean(detail))
}

// Change prints "+ name", "~ name" or "− name", then the detail if any.
func (u *UI) Change(k Kind, name, detail string) {
	u.flush()
	name = Clean(name)
	if detail != "" {
		name += "   " + Clean(detail)
	}
	fmt.Fprintln(u.plan, changeMarks[k]+" "+name)
}

// Names prints names that have no detail, all of one kind, side by side as far as
// the width allows: "+ sql-explain   + api-design".
func (u *UI) Names(k Kind, names []string) {
	u.flush()
	var row string
	for _, n := range names {
		item := changeMarks[k] + " " + Clean(n)
		switch {
		case row == "":
			row = item
		case lipgloss.Width(row)+3+lipgloss.Width(item) <= u.width:
			row += "   " + item
		default:
			fmt.Fprintln(u.plan, row)
			row = item
		}
	}
	if row != "" {
		fmt.Fprintln(u.plan, row)
	}
}

// Item is one change for Nested.
type Item struct {
	Kind   Kind
	Name   string // group/name
	Detail string
}

// Nested prints changes that belong to the → or ◇ line above, indented two
// spaces: "  − writing/changelog". Items with no detail share a line as far as
// the width allows, whatever their kind: "  + data/sql-explain   − someone/pdf".
func (u *UI) Nested(items []Item) {
	u.flush()
	const indent = "  "
	row := ""
	end := func() {
		if row != "" {
			fmt.Fprintln(u.plan, indent+row)
			row = ""
		}
	}
	for _, it := range items {
		item := changeMarks[it.Kind] + " " + Clean(it.Name)
		switch {
		case it.Detail != "":
			end()
			fmt.Fprintln(u.plan, indent+item+"   "+Clean(it.Detail))
		case row == "":
			row = item
		case len(indent)+lipgloss.Width(row)+3+lipgloss.Width(item) <= u.width:
			row += "   " + item
		default:
			end()
			row = item
		}
	}
	end()
}

// Clean makes text safe to print on one line, wherever it came from: a skill's
// folder name, a frontmatter field, a message from git. It removes escape sequences
// and control characters, puts names that are one name in one form, NFC, and hides
// the password in a repo URL (docs/reference/repos.md "How a reference is stored").
// Every line ui prints goes through it, so no message can show a password.
func Clean(s string) string { return redact.URLs(cleanText(s)) }

// cleanText is Clean without hiding passwords.
func cleanText(s string) string {
	s = ansi.Strip(strings.ToValidUTF8(s, "\uFFFD"))
	s = strings.Map(func(r rune) rune {
		switch {
		case r == '\n', r == '\r', r == '\t', r == '\v', r == '\f', r == '\u2028', r == '\u2029':
			return ' '
		case unicode.IsControl(r), unicode.Is(unicode.Cf, r):
			return -1
		}
		return r
	}, s)
	return norm.NFC.String(s)
}

// cleanLines is Clean for a hint, which may hold several lines of its own.
func cleanLines(s string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = cleanText(l)
	}
	return redact.URLs(strings.Join(lines, "\n"))
}

// Warn prints "! <msg> · <hint>". A warning never changes the exit code.
func (u *UI) Warn(msg, hint string) { u.line(u.hinted(markWarn, msg, hint)) }

// Error prints "✗ <msg> · <hint>". Only cli calls it, once, for the error a
// command returned.
func (u *UI) Error(msg, hint string) { u.line(u.hinted(markError, msg, hint)) }

// Done prints "✓ <msg>", the result, last.
func (u *UI) Done(msg string) { u.line(markDone + " " + Clean(msg)) }

func (u *UI) line(s string) {
	u.flush()
	fmt.Fprintln(u.stderr, s)
}

// StepHeld is Step, printed only when another line follows: just before it. A
// command that has nothing more to say drops it with DropHeld.
func (u *UI) StepHeld(label, detail string) { u.held = stepLine(label, detail) }

// Flush prints the line StepHeld holds, if any: for a command stopped by
// Ctrl-C, whose generation must still show.
func (u *UI) Flush() { u.flush() }

// Under prints text indented two spaces, as part of the line above: what each
// side of a conflict did.
func (u *UI) Under(text string) { u.line("  " + Clean(text)) }

// DropHeld forgets the line StepHeld holds.
func (u *UI) DropHeld() { u.held = "" }

// flush prints the held step line, if any, before another line.
func (u *UI) flush() {
	if u.held != "" {
		fmt.Fprintln(u.stderr, u.held)
		u.held = ""
	}
}

// hinted is "<mark> <msg> · <hint>", with the hint on its own line after
// "·" when the whole doesn't fit in the width (commands.md "Output"). A hint
// of several lines always goes there, so its lines stay aligned.
func (u *UI) hinted(mark, msg, hint string) string {
	return u.fitted(mark+" "+Clean(msg), hint)
}

// fitted is line, already clean, with its hint.
func (u *UI) fitted(line, hint string) string {
	hint = cleanLines(hint)
	if hint == "" {
		return line
	}
	if one := line + " · " + hint; !strings.Contains(hint, "\n") && lipgloss.Width(one) <= u.width {
		return one
	}
	return strings.TrimRight(line, " ") + "\n  · " + hint
}

// shellQuote quotes the words of a command line that a shell would split
// or expand, so a hint can be pasted back as it is.
func shellQuote(words []string) string {
	q := make([]string, len(words))
	for i, w := range words {
		// ~ expands and # starts a comment, only at the start of a word.
		if w != "" && w[0] != '~' && w[0] != '#' && !strings.ContainsFunc(w, unsafeRune) {
			q[i] = w
			continue
		}
		q[i] = "'" + strings.ReplaceAll(w, "'", `'\''`) + "'"
	}
	return strings.Join(q, " ")
}

func unsafeRune(r rune) bool {
	switch {
	case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		return false
	case strings.ContainsRune("-_./:@=+,%^#~", r), r > 0x7f: // non-ASCII letters, such as …
		return false
	}
	return true
}

// CommandLine is "skl" followed by args, each quoted when a shell would
// change it: the form a hint repeats.
func CommandLine(args []string) string {
	if len(args) == 0 {
		return "skl"
	}
	return "skl " + shellQuote(args)
}
