package core

// Git-style output. Results go to stdout; progress, errors and hints to stderr.

import (
	"bufio"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"golang.org/x/term"
)

var stdin = bufio.NewReader(os.Stdin)

func isTerm(f *os.File) bool { return term.IsTerminal(int(f.Fd())) }

// Paint wraps s in an ANSI color when f is a terminal and NO_COLOR is unset.
func Paint(code, s string, f *os.File) string {
	if _, off := os.LookupEnv("NO_COLOR"); off || !isTerm(f) {
		return s
	}
	return "\x1b[" + code + "m" + s + "\x1b[m"
}

// Say prints a result line.
func Say(m string) { fmt.Println(m) }

// Info prints a side note on stderr.
func Info(m string) { fmt.Fprintln(os.Stderr, m) }

func tagged(code, tag, m string) { Info(Paint(code, tag, os.Stderr) + " " + m) }

// Error prints "error:".
func Error(m string) { tagged("1;31", "error:", m) }

// Fatal prints "fatal:". It does not exit.
func Fatal(m string) { tagged("1;31", "fatal:", m) }

// Warning prints "warning:".
func Warning(m string) { tagged("1;33", "warning:", m) }

// Hint prints "hint:".
func Hint(m string) { Info(Paint("33", "hint: "+m, os.Stderr)) }

// Usage shows how to call a command.
func Usage(m string) { Info("usage: " + m) }

// OnDeckLine is git's "On branch main".
func OnDeckLine(title, id string) { Say("On deck " + DeckName(title, id)) }

// ReadLine reads one line from stdin; false at end of input.
func ReadLine() (string, bool) {
	s, err := stdin.ReadString('\n')
	if err != nil && s == "" {
		return "", false
	}
	return strings.TrimRight(s, "\r\n"), true
}

// readKey reads one keypress without Enter.
func readKey() (byte, bool) {
	old, err := term.MakeRaw(int(os.Stdin.Fd()))
	if err != nil {
		return 0, false
	}
	defer term.Restore(int(os.Stdin.Fd()), old)
	// Reading a buffer at once drops whatever else was typed with the key.
	var b [64]byte
	n, err := os.Stdin.Read(b[:])
	return b[0], err == nil && n > 0
}

// Confirm asks y/n. Anything but y aborts.
func Confirm(question string) bool {
	fmt.Fprint(os.Stderr, Paint("1;34", question+" [y,n]? ", os.Stderr))
	var y byte
	if isTerm(os.Stdin) {
		y, _ = readKey()
	} else if line, ok := ReadLine(); ok && line != "" {
		y = line[0]
	}
	if y >= 32 && y < 127 {
		fmt.Fprint(os.Stderr, string(rune(y)))
	}
	fmt.Fprintln(os.Stderr)
	if y == 'y' || y == 'Y' {
		return true
	}
	Info("Aborted.")
	return false
}

// Ask reads one trimmed line. It reports false at end of input, or on a blank
// answer when required.
func Ask(prompt string, required bool) (string, bool) {
	sep := ": "
	if strings.HasSuffix(prompt, "?") {
		sep = " "
	}
	fmt.Fprint(os.Stderr, Paint("1;34", prompt+sep, os.Stderr))
	line, ok := ReadLine()
	if !ok {
		fmt.Fprintln(os.Stderr)
	}
	line = strings.TrimSpace(line)
	if !ok || (required && line == "") {
		Info("Aborted.")
		return "", false
	}
	return line, true
}

// AskNumber asks for 1..n and returns the 0-based index, or -1 when aborted.
func AskNumber(prompt string, n int) int {
	for {
		ans, ok := Ask(fmt.Sprintf("%s [1-%d]?", prompt, n), true)
		if !ok {
			return -1
		}
		if k, err := strconv.Atoi(ans); err == nil && k >= 1 && k <= n {
			return k - 1
		}
		Error("enter a number from the list")
	}
}

// Progress draws "label:  50% (1/2)" on a terminal.
type Progress struct {
	label    string
	total, n int
	on, open bool
	mu       sync.Mutex
}

// NewProgress starts a progress line.
func NewProgress(label string, total int) *Progress {
	p := &Progress{label: label, total: total, on: total > 0 && isTerm(os.Stderr)}
	p.draw("\r")
	return p
}

func (p *Progress) draw(end string) {
	if !p.on {
		return
	}
	tail := fmt.Sprintf(": %3d%% (%d/%d)", p.n*100/p.total, p.n, p.total)
	width, _, err := term.GetSize(int(os.Stderr.Fd()))
	if err != nil || width <= 0 {
		width = 80
	}
	used := len(tail) + 3
	if end[0] == ',' {
		used += len(end) - 1
	}
	// A wrapped line can't be redrawn with \r, so shorten the label.
	label := p.label
	if room := max(0, width-used); utf8.RuneCountInString(label) > room {
		label = string([]rune(label)[:room]) + ".."
	}
	fmt.Fprint(os.Stderr, label, tail, "\x1b[K", end)
	p.open = true
}

// Tick advances by one.
func (p *Progress) Tick() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.n++
	p.draw("\r")
}

// Done finishes the line.
func (p *Progress) Done() {
	if p.open {
		p.draw(", done.\n")
		p.open = false
	}
}
