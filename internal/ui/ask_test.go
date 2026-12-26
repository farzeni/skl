package ui

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/charmbracelet/colorprofile"

	"github.com/farzeni/skl/internal/errs"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

var (
	enter    = tea.KeyPressMsg{Code: tea.KeyEnter}
	right    = tea.KeyPressMsg{Code: tea.KeyRight}
	left     = tea.KeyPressMsg{Code: tea.KeyLeft}
	tab      = tea.KeyPressMsg{Code: tea.KeyTab}
	shiftTab = tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}
	ctrlC    = tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}
)

// press sends keys to a question and returns the model and whether the
// last key quit the program.
func press(q question, keys ...tea.Msg) (question, bool) {
	var cmd tea.Cmd
	for _, k := range keys {
		var m tea.Model
		m, cmd = q.Update(k)
		q = m.(question)
	}
	if cmd == nil {
		return q, false
	}
	_, quit := cmd().(tea.QuitMsg)
	return q, quit
}

var landIt = Question{Prompt: "Land it", Answers: []string{"replace", "change it", "save as review/pr-review-sec", "discard"}}

// commands.md "Questions": "A question shows its answers; the first one is
// the default, taken with Enter." ← → and Tab move; Ctrl-C takes the last
// answer.
func TestQuestionKeys(t *testing.T) {
	for _, tt := range []struct {
		name     string
		keys     []tea.Msg
		cur      int
		canceled bool
	}{
		{"enter takes the first", []tea.Msg{enter}, 0, false},
		{"right enter", []tea.Msg{right, enter}, 1, false},
		{"tab tab enter", []tea.Msg{tab, tab, enter}, 2, false},
		{"stops at the last", []tea.Msg{right, right, right, right, right, enter}, 3, false},
		{"left stops at the first", []tea.Msg{left, enter}, 0, false},
		{"right left", []tea.Msg{right, right, left, enter}, 1, false},
		{"shift+tab", []tea.Msg{tab, tab, shiftTab, enter}, 1, false},
		// "Ctrl-C at a question takes its last answer."
		{"ctrl+c takes the last", []tea.Msg{ctrlC}, 3, true},
		{"ctrl+c after moving", []tea.Msg{right, ctrlC}, 3, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m, quit := press(newQuestion(landIt, 80), tt.keys...)
			if !quit || !m.done || m.cur != tt.cur || m.canceled != tt.canceled {
				t.Errorf("quit %v done %v cur %d canceled %v, want quit, done, cur %d canceled %v",
					quit, m.done, m.cur, m.canceled, tt.cur, tt.canceled)
			}
		})
	}
}

func TestQuestionIgnoresOtherKeys(t *testing.T) {
	m, quit := press(newQuestion(addIt, 80), tea.KeyPressMsg{Code: 'x', Text: "x"}, tea.KeyPressMsg{Code: tea.KeyUp})
	if quit || m.done || m.cur != 0 {
		t.Errorf("quit %v done %v cur %d", quit, m.done, m.cur)
	}
}

// The views, before and after an answer, at 80 and 40 columns: "? Add it?
// › yes   no" (commands.md "Output"), the answers on their own line when
// they don't fit, and the line collapsed to the answer.
func TestQuestionView(t *testing.T) {
	var b strings.Builder
	view := func(title string, m question) {
		b.WriteString("== " + title + "\n" + ansi.Strip(m.View().Content) + "\n")
	}
	view("Add it? at 80", newQuestion(addIt, 80))
	m, _ := press(newQuestion(addIt, 80), right)
	view("Add it? after →", m)
	m, _ = press(newQuestion(addIt, 80), right, enter)
	view("Add it? answered no", m)
	view("Land it at 80", newQuestion(landIt, 80))
	view("Land it at 40", newQuestion(landIt, 40))
	m, _ = press(newQuestion(landIt, 80), tea.WindowSizeMsg{Width: 40})
	view("Land it resized to 40", m)
	m, _ = press(newQuestion(landIt, 40), ctrlC)
	view("Land it after Ctrl-C", m)
	golden(t, "question", b.String())
}

// commands.md "Output": "With TERM=dumb, a question is a plain line, `? Add it?
// yes / no:`: type an answer, or press Enter for the first one." Read
// from stdin. "the first one is the default, taken with Enter"; an answer
// that isn't one of them asks again.
func TestAskDumb(t *testing.T) {
	for _, tt := range []struct {
		name, input string
		q           Question
		want        int
		prompts     int
	}{
		{"enter takes the first", "\n", addIt, 0, 1},
		{"an answer", "no\n", addIt, 1, 1},
		{"any case, spaces", "  No \n", addIt, 1, 1},
		{"unknown asks again", "maybe\nyes\n", addIt, 0, 2},
		{"a long answer", "maybe\nx\nsave as review/pr-review-sec\n", landIt, 2, 3},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var stderr strings.Builder
			u := newUI(Options{Stdin: strings.NewReader(tt.input), Stdout: io.Discard, Stderr: &stderr},
				colorprofile.NoTTY, 80, true)
			u.dumb = true
			i, err := u.Ask(context.Background(), tt.q)
			if err != nil || i != tt.want {
				t.Errorf("Ask = %d, %v; want %d", i, err, tt.want)
			}
			if n := strings.Count(stderr.String(), "? "+tt.q.Prompt); n != tt.prompts {
				t.Errorf("asked %d times, want %d: %q", n, tt.prompts, stderr.String())
			}
		})
	}
}

// Ctrl-D, or a stdin that ends, is no answer: "✗ <question> needs an
// answer · <command> --yes", as without a terminal.
func TestAskDumbEOF(t *testing.T) {
	var stderr strings.Builder
	u := newUI(Options{Stdin: strings.NewReader("maybe\n"), Stdout: io.Discard, Stderr: &stderr, Command: "skl learn x"},
		colorprofile.NoTTY, 80, true)
	u.dumb = true
	_, err := u.Ask(context.Background(), addIt)
	var h *errs.Hinted
	if !errors.Is(err, ErrNeedsAnswer) || !errors.As(err, &h) || h.Hint != "skl learn x --yes" {
		t.Fatalf("EOF: err %v, want ErrNeedsAnswer · skl learn x --yes", err)
	}
	u.Error(err.Error(), h.Hint)
	golden(t, "question-dumb", stderr.String())
}

// A question only a terminal answers (commands.md "Questions": "--yes doesn't
// answer them"): without a terminal it's ErrNoTerminal, --yes or not, and
// nothing is printed.
func TestAskTerminalOnly(t *testing.T) {
	resolve := Question{Prompt: "Resolve", Answers: []string{"by hand", "abort"}, Terminal: true}
	for _, yes := range []bool{false, true} {
		var stderr strings.Builder
		u := newUI(Options{Stdin: strings.NewReader(""), Stdout: io.Discard, Stderr: &stderr, Yes: yes},
			colorprofile.NoTTY, 80, false)
		if _, err := u.Ask(context.Background(), resolve); !errors.Is(err, ErrNoTerminal) {
			t.Errorf("yes=%v: err %v, want ErrNoTerminal", yes, err)
		}
		if stderr.Len() != 0 {
			t.Errorf("yes=%v: printed %q", yes, stderr.String())
		}
	}
	// On a terminal, --yes stops it too, and without --yes the typed answer counts.
	var stderr strings.Builder
	u := newUI(Options{Stdin: strings.NewReader("abort\n"), Stdout: io.Discard, Stderr: &stderr, Yes: true},
		colorprofile.NoTTY, 80, true)
	u.dumb = true
	if _, err := u.Ask(context.Background(), resolve); !errors.Is(err, ErrNotByYes) || stderr.Len() != 0 {
		t.Errorf("Ask with --yes = %v, printed %q; want ErrNotByYes and nothing", err, stderr.String())
	}
	u.yes = false
	if i, err := u.Ask(context.Background(), resolve); i != 1 || err != nil {
		t.Errorf("Ask = %d, %v; want 1 (abort)", i, err)
	}
}

// "Ctrl-C at a question takes its last answer": in cooked mode Ctrl-C is
// SIGINT, which cancels ctx.
func TestAskDumbCanceled(t *testing.T) {
	var stderr strings.Builder
	pr, pw := io.Pipe()
	defer func() { _ = pw.Close() }()
	u := newUI(Options{Stdin: pr, Stdout: io.Discard, Stderr: &stderr}, colorprofile.NoTTY, 80, true)
	u.dumb = true
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	i, err := u.Ask(ctx, landIt)
	if i != 3 || !errors.Is(err, context.Canceled) {
		t.Errorf("Ask = %d, %v; want 3, context.Canceled", i, err)
	}
}

// commands.md "Exit codes": "Ctrl-C at a question takes the answer that changes
// nothing". A question can name it; skl save's empty overwrite names no, its
// first answer.
var emptyOverwrite = Question{Prompt: "Overwrite @backend?", Answers: []string{"no", "yes"}, Cancel: "no"}

func TestQuestionCancelAnswer(t *testing.T) {
	for _, keys := range [][]tea.Msg{{ctrlC}, {right, ctrlC}} {
		m, quit := press(newQuestion(emptyOverwrite, 80), keys...)
		if !quit || !m.done || !m.canceled || m.cur != 0 {
			t.Errorf("%d keys: quit %v done %v canceled %v cur %d, want quit, done, canceled, cur 0",
				len(keys), quit, m.done, m.canceled, m.cur)
		}
		if got := m.View().Content; !strings.Contains(got, "› no") || strings.Contains(got, "yes") {
			t.Errorf("view after Ctrl-C = %q, want the line collapsed to › no", got)
		}
	}
}

func TestAskDumbCanceledCancelAnswer(t *testing.T) {
	var stderr strings.Builder
	pr, pw := io.Pipe()
	defer func() { _ = pw.Close() }()
	u := newUI(Options{Stdin: pr, Stdout: io.Discard, Stderr: &stderr}, colorprofile.NoTTY, 80, true)
	u.dumb = true
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	i, err := u.Ask(ctx, emptyOverwrite)
	if i != 0 || !errors.Is(err, context.Canceled) {
		t.Errorf("Ask = %d, %v; want 0, context.Canceled", i, err)
	}
	if !strings.HasSuffix(stderr.String(), "no / yes: no\n") {
		t.Errorf("stderr = %q, want the line to end with the cancel answer", stderr.String())
	}
}

func TestAskUnknownCancelAnswer(t *testing.T) {
	u := newUI(Options{Stdin: strings.NewReader(""), Stdout: io.Discard, Stderr: io.Discard}, colorprofile.NoTTY, 80, true)
	q := Question{Prompt: "Overwrite @backend?", Answers: []string{"no", "yes"}, Cancel: "maybe"}
	if _, err := u.Ask(context.Background(), q); err == nil {
		t.Error("Ask with a cancel answer it doesn't have = nil error, want one")
	}
}
