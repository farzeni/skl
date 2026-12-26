package ui

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/farzeni/skl/internal/errs"
)

// ErrNeedsAnswer is a question asked without a terminal and without --yes.
var ErrNeedsAnswer = errors.New("needs an answer")

// ErrNoTerminal is a question only a terminal answers, asked without one.
var ErrNoTerminal = errors.New("needs a terminal")

// ErrNotByYes is a question only a terminal answers, asked on one but with --yes.
var ErrNotByYes = errors.New("isn't answered by --yes")

// Question is one question and its answers. The first answer is the
// default: the one --yes and Enter take.
type Question struct {
	Prompt  string // "Add it?"
	Answers []string
	// Terminal is a question only a terminal answers, such as how to resolve
	// a sync conflict. Ask doesn't ask it without a terminal (ErrNoTerminal) or
	// with --yes (ErrNotByYes), for the caller to stop as it must.
	Terminal bool
	// Cancel is the answer Ctrl-C takes: the one that changes nothing. Empty,
	// it's the last answer.
	Cancel string
}

// cancel is the index of the answer Ctrl-C takes, or -1 if q.Cancel names none.
func (q Question) cancel() int {
	if q.Cancel == "" {
		return len(q.Answers) - 1
	}
	return slices.Index(q.Answers, q.Cancel)
}

// Ask returns the index of the answer picked (commands.md "Questions").
//   - With --yes, it returns 0 and prints nothing, unless q.Terminal.
//   - A q.Terminal question without a terminal returns ErrNoTerminal, --yes or
//     not, and with --yes on a terminal ErrNotByYes.
//   - Without a terminal on stdin and stderr, it returns
//     "✗ <prompt> needs an answer · <command> --yes", before anything changes.
//   - On a terminal, ← → or Tab move and Enter picks; the line then collapses
//     to "? <prompt>   › <answer>". Ctrl-C, or a cancelled ctx, picks the
//     cancel answer (q.Cancel, else the last) and returns context.Canceled
//     with it.
//   - With TERM=dumb, which can't redraw a line, it asks on a plain line
//     instead: see askLine.
func (u *UI) Ask(ctx context.Context, q Question) (int, error) {
	if len(q.Answers) == 0 {
		return 0, fmt.Errorf("question %q has no answers", q.Prompt)
	}
	if q.cancel() < 0 {
		return 0, fmt.Errorf("question %q has no answer %q to cancel with", q.Prompt, q.Cancel)
	}
	q.Prompt = Clean(q.Prompt)
	switch {
	case q.Terminal && !u.interactive:
		return 0, ErrNoTerminal
	case q.Terminal && u.yes:
		return 0, ErrNotByYes
	case u.yes:
		return 0, nil
	case !u.interactive:
		return 0, u.needsAnswer(q)
	}
	u.flush()
	if u.dumb {
		return u.askLine(ctx, q)
	}
	m := newQuestion(q, u.width)
	p := tea.NewProgram(m,
		tea.WithContext(ctx),
		tea.WithInput(u.stdin),
		// The raw stderr: the profile writer would strip the cursor moves
		// under NO_COLOR, and hide the fd Bubble Tea reads the size from.
		// Bubble Tea applies the profile to the view's colors itself.
		tea.WithOutput(u.tty),
		tea.WithColorProfile(u.profile),
		tea.WithoutSignalHandler(), // cli owns signals; in raw mode Ctrl-C is a key
	)
	final, err := p.Run()
	cancel := q.cancel()
	switch {
	case errors.Is(err, tea.ErrProgramKilled) || ctx.Err() != nil:
		// The program stopped before its final view: print the collapsed line.
		m.cur, m.done = cancel, true
		fmt.Fprint(u.stderr, m.View().Content)
		return cancel, context.Canceled
	case err != nil:
		return 0, errs.Hint(fmt.Errorf("ask %q: %w", q.Prompt, err), u.command+" --yes")
	}
	m = final.(question)
	if m.canceled {
		return cancel, context.Canceled
	}
	return m.cur, nil
}

// question is the Bubble Tea model of one inline question.
type question struct {
	Question
	width    int
	cur      int
	done     bool
	canceled bool
}

func newQuestion(q Question, width int) question {
	return question{Question: q, width: width}
}

func (m question) Init() tea.Cmd { return nil }

func (m question) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
	case tea.KeyPressMsg:
		switch msg.String() {
		case "left", "shift+tab":
			m.cur = max(m.cur-1, 0)
		case "right", "tab":
			m.cur = min(m.cur+1, len(m.Answers)-1)
		case "enter":
			m.done = true
			return m, tea.Quit
		case "ctrl+c":
			m.cur, m.done, m.canceled = m.cancel(), true, true
			return m, tea.Quit
		}
	}
	return m, nil
}

// View is "? <prompt>   › yes   no", the answers on the next line when they
// don't fit; once answered, "? <prompt>   › <answer>".
func (m question) View() tea.View {
	head := markAsk + " " + m.Prompt
	if m.done {
		return tea.NewView(head + "   › " + m.Answers[m.cur] + "\n")
	}
	answers := make([]string, len(m.Answers))
	for i, a := range m.Answers {
		if i == m.cur {
			a = "› " + selected.Render(a)
		}
		answers[i] = a
	}
	if one := head + "   " + strings.Join(answers, "   "); lipgloss.Width(one) <= m.width {
		return tea.NewView(one)
	}
	// Answers that don't fit after the prompt go below it, indented, as
	// many on a line as fit.
	var b strings.Builder
	b.WriteString(head)
	line := ""
	for _, a := range answers {
		if line != "" && lipgloss.Width(line+"   "+a) > m.width {
			b.WriteString("\n" + line)
			line = ""
		}
		if line == "" {
			line = "  " + a
		} else {
			line += "   " + a
		}
	}
	b.WriteString("\n" + line)
	return tea.NewView(b.String())
}

// askLine asks on one plain line, "? Add it?  yes / no: ", and reads the
// answer from stdin: an empty line takes the first answer, and an answer
// that isn't one of them asks again. Ctrl-C (SIGINT in cooked mode cancels
// ctx) takes the cancel answer and returns context.Canceled.
func (u *UI) askLine(ctx context.Context, q Question) (int, error) {
	type read struct {
		line string
		err  error
	}
	lines := make(chan read, 1) // a read still pending after Ctrl-C never blocks
	r := bufio.NewReader(u.stdin)
	next := func() {
		go func() {
			s, err := r.ReadString('\n')
			lines <- read{s, err}
		}()
	}
	cancel := q.cancel()
	for {
		fmt.Fprintf(u.stderr, "%s %s  %s: ", markAsk, q.Prompt, strings.Join(q.Answers, " / "))
		next()
		var got read
		select {
		case <-ctx.Done():
			fmt.Fprintln(u.stderr, q.Answers[cancel])
			return cancel, context.Canceled
		case got = <-lines:
		}
		answer := strings.TrimSpace(got.line)
		if got.err != nil && answer == "" {
			// Ctrl-D or a closed stdin: no answer is coming.
			fmt.Fprintln(u.stderr)
			if q.Terminal {
				return 0, ErrNoTerminal
			}
			return 0, u.needsAnswer(q)
		}
		if answer == "" {
			return 0, nil
		}
		for i, a := range q.Answers {
			if strings.EqualFold(answer, a) {
				return i, nil
			}
		}
	}
}

// needsAnswer is "✗ <prompt> needs an answer · <command> --yes".
func (u *UI) needsAnswer(q Question) error {
	return errs.Hint(fmt.Errorf("%s %w", q.Prompt, ErrNeedsAnswer), u.command+" --yes")
}
