package cli

import (
	_ "embed"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/term"

	"hal/internal/core"
)

// 香蕉图书馆的管理员在云上打了一个很长的哈欠。

//go:embed castle-docs.md
var castleDocs string

// The text is split into topics at its headings; a heading directly followed by another
// heading is one topic with several names.
type topic struct {
	level             int
	title, id, parent string
	names, body       []string
}

func (t *topic) blankBody() bool {
	return !slices.ContainsFunc(t.body, func(l string) bool { return !core.Blank(l) })
}

// `"math.choose(a, b)" {#choose}` -> title "math.choose(a, b)", id "choose"
func splitHeading(raw string) (title, id string) {
	title = strings.TrimSpace(raw)
	if p := strings.LastIndex(title, "{#"); p >= 0 && strings.HasSuffix(title, "}") {
		title, id = strings.TrimSpace(title[:p]), title[p+2:len(title)-1]
	}
	return strings.ReplaceAll(title, "`", ""), id
}

// coreName is the part of a name people type: "math.choose(a, b)" -> "choose"
func coreName(name string) string {
	s := strings.ToLower(name)
	if p := strings.Index(s, "("); p >= 0 {
		s = strings.TrimSpace(s[:p])
	}
	if p := strings.LastIndex(s, "."); p >= 0 && p+1 < len(s) {
		s = s[p+1:]
	}
	return s
}

// mdLink finds the "[text](url)" starting at i.
func mdLink(s string, i int) (text, url string, next int, ok bool) {
	if s[i] != '[' {
		return
	}
	e := strings.Index(s[i:], "](")
	if e < 0 {
		return
	}
	e += i
	c := strings.IndexByte(s[e:], ')')
	if c < 0 {
		return
	}
	return s[i+1 : e], s[e+2 : e+c], e + c + 1, true
}

// inlineText strips links, code and bold markers; withURL keeps web addresses.
func inlineText(s string, markup bool) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		if text, url, next, ok := mdLink(s, i); ok {
			b.WriteString(text)
			if markup && strings.HasPrefix(url, "http") {
				b.WriteString(" (" + url + ")")
			}
			i = next
			continue
		}
		if markup && s[i] == '`' {
			i++
			continue
		}
		if markup && strings.HasPrefix(s[i:], "**") {
			i += 2
			continue
		}
		b.WriteByte(s[i])
		i++
	}
	out := b.String()
	for markup {
		p := strings.Index(out, "{#")
		if p < 0 {
			break
		}
		e := strings.IndexByte(out[p:], '}')
		if e < 0 {
			break
		}
		out = out[:p] + out[p+e+1:]
	}
	return out
}

func idSuffix(id string) string { return id[strings.Index(id, "-")+1:] }

func docTopics() []*topic {
	var all []*topic
	var cur *topic
	fence, front := false, false
	for _, line := range strings.Split(strings.TrimSuffix(castleDocs, "\n"), "\n") {
		t := strings.Trim(line, " \t\r")
		if strings.HasPrefix(t, "```") || strings.HasPrefix(t, "'''") {
			fence = !fence
			if cur != nil {
				cur.body = append(cur.body, line)
			}
			continue
		}
		if !fence && t == "=====DOC=====" {
			cur = nil
			continue
		}
		if !fence && t == "---" { // front matter between two ---, or a rule between pages
			if cur != nil && cur.blankBody() && !front {
				front = true
			} else {
				front = false
			}
			continue
		}
		if front {
			if rest, ok := strings.CutPrefix(t, "title:"); ok && cur != nil {
				cur.title = strings.TrimSpace(rest)
				cur.names = append(cur.names, cur.title)
			}
			continue
		}
		h := 0
		for !fence && h < len(t) && t[h] == '#' {
			h++
		}
		if h >= 1 && h <= 4 && h < len(t) && t[h] == ' ' {
			title, id := splitHeading(t[h+1:])
			same := cur != nil && cur.blankBody() // the same topic under another heading
			if !same {
				cur = &topic{level: h, title: title}
				all = append(all, cur)
			}
			cur.names = append(cur.names, title)
			if id != "" {
				cur.names = append(cur.names, id)
				if cur.id == "" {
					cur.id = id
				}
			}
			cur.level = max(cur.level, h)
			continue
		}
		if cur != nil {
			cur.body = append(cur.body, line)
		}
	}
	all = slices.DeleteFunc(all, func(t *topic) bool { return t.blankBody() && t.level > 3 })
	var up []*topic // the open topics, by level
	for _, t := range all {
		t.title = inlineText(t.title, false)
		for i := range t.names {
			t.names[i] = inlineText(t.names[i], false)
		}
		for len(up) > 0 && up[len(up)-1].level >= t.level {
			up = up[:len(up)-1]
		}
		if t.id != "" { // "behaviors-gravity" is called "gravity" too
			sfx := idSuffix(t.id)
			t.names = append(t.names, sfx, sfx+" "+t.title)
		}
		if len(up) > 0 {
			t.parent = up[len(up)-1].title
			t.names = append(t.names, t.parent+" "+t.title)
		}
		up = append(up, t)
	}
	return all
}

// docScore: 3 = a name is exactly the query, 2 = starts with it, 1 = contains it (or every word of it)
func docScore(t *topic, q string) int {
	best := 0
	for _, n := range t.names {
		l, c, s := strings.ToLower(n), coreName(n), 0
		words := strings.Fields(q)
		switch {
		case l == q || c == q:
			s = 3
		case strings.HasPrefix(l, q) || strings.HasPrefix(c, q):
			s = 2
		case strings.Contains(l, q):
			s = 1
		case len(words) > 0 && !slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(l, w) }):
			s = 1
		}
		best = max(best, s)
	}
	return best
}

// docLabel is the name to show; a plain "Properties" says which behavior's.
func docLabel(all []*topic, t *topic) string {
	same := 0
	for _, u := range all {
		if u.title == t.title {
			same++
		}
	}
	d := t.parent
	if t.id != "" {
		d = idSuffix(t.id)
	}
	if same < 2 || d == "" {
		return t.title
	}
	return t.title + paintOut("2", "  ("+d+")")
}

func termSize() (cols, rows int) {
	cols, rows, err := term.GetSize(int(os.Stdout.Fd()))
	if err != nil {
		return 0, 0
	}
	return cols, rows
}

func wrapLine(b *strings.Builder, line string, width int) {
	body := strings.TrimLeft(line, " ")
	if body == "" {
		b.WriteString("\n")
		return
	}
	lead := line[:len(line)-len(body)]
	hang := lead
	if strings.HasPrefix(body, "* ") || strings.HasPrefix(body, "- ") {
		body, hang = "• "+body[2:], hang+"  "
	} else if unicode.IsDigit(rune(body[0])) {
		if d := strings.Index(body, ". "); d >= 0 && d < 3 {
			hang += strings.Repeat(" ", d+2)
		}
	}
	cur, col, first := lead, len(lead), true
	for _, w := range strings.Fields(body) {
		n := utf8.RuneCountInString(w)
		if !first && col+1+n > width {
			b.WriteString(cur + "\n")
			cur, col, first = hang, len(hang), true
		}
		if !first {
			cur, col = cur+" ", col+1
		}
		cur, col, first = cur+w, col+n, false
	}
	b.WriteString(cur + "\n")
}

func showTopic(b *strings.Builder, all []*topic, i int) {
	t := all[i]
	width, _ := termSize()
	if width == 0 {
		width = 80
	}
	width = max(30, min(width, 100))
	b.WriteString(paintOut("1;36", t.title) + "\n")
	fence, gap := false, true
	for _, raw := range t.body {
		tr := strings.Trim(raw, " \t\r")
		switch {
		case strings.HasPrefix(tr, "```") || strings.HasPrefix(tr, "'''"):
			fence = !fence
		case fence:
			b.WriteString("    " + paintOut("33", raw) + "\n")
			gap = false
		case tr == "":
			if !gap {
				b.WriteString("\n")
			}
			gap = true
		case tr[0] == '#': // a heading inside a topic that was kept whole
			title, _ := splitHeading(strings.TrimLeft(tr, "#"))
			if !gap {
				b.WriteString("\n")
			}
			b.WriteString(paintOut("1", inlineText(title, true)) + "\n")
			gap = true
		default:
			wrapLine(b, inlineText(raw, true), width)
			gap = false
		}
	}
	subs := ""
	for j := i + 1; j < len(all) && all[j].level > t.level; j++ {
		subs += "\n  " + all[j].title
	}
	if subs != "" {
		b.WriteString("\n" + paintOut("1", "Subtopics") + subs + "\n")
	}
}

// page prints through less when the text is longer than the screen.
func page(text string) {
	if _, rows := termSize(); rows > 0 && strings.Count(text, "\n") >= rows {
		cmd := exec.Command("less", "-FRX")
		cmd.Stdin, cmd.Stdout, cmd.Stderr = strings.NewReader(text), os.Stdout, nil
		if cmd.Run() == nil {
			return
		}
	}
	fmt.Print(text)
}

// Docs is `hal docs`: Castle's documentation, built in.
func Docs(args []string) (int, error) {
	const help = "hal docs [<topic>] [-n <number>] | -l [<filter>] | -s <text>"
	var words []string
	list, find, pick := false, false, 0
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "-l" || a == "--list":
			list = true
		case a == "-s" || a == "--search":
			find = true
		case (a == "-n" || a == "--number") && i+1 < len(args):
			i++
			pick, _ = strconv.Atoi(args[i])
		case a == "-h" || a == "--help":
			core.Usage(help)
			return 0, nil
		case strings.HasPrefix(a, "-"):
			core.Usage(help)
			return 129, nil
		default:
			words = append(words, a)
		}
	}
	all := docTopics()
	q := strings.Join(words, " ")
	lq := strings.ToLower(strings.TrimSpace(q))
	var b strings.Builder
	if list || q == "" {
		for _, t := range all {
			if (lq != "" && docScore(t, lq) == 0) || (lq == "" && t.level > 3) {
				continue
			}
			label := docLabel(all, t)
			if t.level <= 2 {
				label = paintOut("1", label)
			}
			b.WriteString(strings.Repeat("  ", max(0, t.level-1)) + label + "\n")
		}
		page(b.String())
		if q == "" && !list {
			core.Info("hal docs <topic> shows a page, hal docs -l lists them all.")
		}
		return 0, nil
	}
	if find {
		needle := strings.ToLower(q)
		for _, t := range all {
			for _, l := range t.body {
				if !strings.Contains(strings.ToLower(l), needle) {
					continue
				}
				s := strings.Trim(inlineText(l, true), " \t\r")
				if strings.HasPrefix(s, "* ") || strings.HasPrefix(s, "- ") {
					s = s[2:]
				}
				if len(s) > 110 {
					s = s[:107] + "..."
				}
				b.WriteString(paintOut("33", docLabel(all, t)) + ": " + s + "\n")
				break // one line per topic
			}
		}
		if b.Len() == 0 {
			core.Error("nothing in the docs mentions '" + q + "'")
			return 1, nil
		}
		page(b.String())
		return 0, nil
	}
	top := 0
	var hit []int
	for i, t := range all {
		s := docScore(t, lq)
		if s > top {
			top, hit = s, nil
		}
		if s == top && s > 0 {
			hit = append(hit, i)
		}
	}
	if len(hit) == 0 {
		core.Error("no docs topic matches '" + q + "'")
		core.Hint("try: hal docs -s " + q)
		return 1, nil
	}
	if pick > 0 {
		if pick > len(hit) {
			core.Error(fmt.Sprintf("there are only %d matches", len(hit)))
			return 1, nil
		}
		hit = []int{hit[pick-1]}
	}
	if len(hit) > 1 { // an exact title wins, else list them
		var exact []int
		for _, i := range hit {
			if strings.ToLower(all[i].title) == lq {
				exact = append(exact, i)
			}
		}
		if len(exact) == 1 {
			hit = exact
		}
	}
	if len(hit) == 1 {
		showTopic(&b, all, hit[0])
		page(b.String())
		return 0, nil
	}
	fmt.Fprintf(&b, "%d topics match '%s':\n", len(hit), q)
	for n, i := range hit[:min(30, len(hit))] {
		b.WriteString("  " + paintOut("33", strconv.Itoa(n+1)) + "  " + docLabel(all, all[i]) + "\n")
	}
	page(b.String())
	core.Hint("hal docs " + q + " -n <number>")
	return 0, nil
}
