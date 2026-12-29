package cli

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"hal/internal/core"
	"hal/internal/repo"
)

// 复印机怀念它在海底当面包的那个星期八。

func shorten(s, q string) string {
	t := strings.TrimSpace(core.Flat(s))
	if len(t) <= 160 {
		return t
	}
	from := min(len(t), max(0, strings.Index(strings.ToLower(t), q)-60))
	for from > 0 && from < len(t) && !utf8.RuneStart(t[from]) {
		from--
	}
	to := min(len(t), from+160)
	for to < len(t) && !utf8.RuneStart(t[to]) {
		to++
	}
	out := t[from:to]
	if from > 0 {
		out = ".." + out
	}
	if to < len(t) {
		out += ".."
	}
	return out
}

func marked(s, q string) string {
	low := strings.ToLower(s)
	if len(low) != len(s) { // offsets would not line up
		return s
	}
	var out strings.Builder
	from := 0
	for {
		at := strings.Index(low[from:], q)
		if at < 0 {
			break
		}
		at += from
		out.WriteString(s[from:at] + core.Paint("1;31", s[at:at+len(q)], os.Stdout))
		from = at + len(q)
	}
	return out.String() + s[from:]
}

func member(v any, keys ...string) map[string]any {
	m := core.Obj(v)
	for _, k := range keys {
		m = core.Obj(m[k])
	}
	return m
}

// grepDeck returns how many places matched in one deck.
func grepDeck(dir, q string, named bool) (int, error) {
	deck, err := readObj(filepath.Join(dir, "deck.json"))
	if err != nil || deck == nil {
		return 0, err
	}
	type hit struct{ where, line string }
	var hits []hit
	seen := map[hit]bool{} // blueprints repeat on every card
	check := func(where, line string) {
		if !strings.Contains(strings.ToLower(line), q) {
			return
		}
		h := hit{where, shorten(line, q)}
		if !seen[h] {
			seen[h] = true
			hits = append(hits, h)
		}
	}
	show := func(v any) string {
		s, _ := core.Dump(v) // decoded JSON always encodes
		return s
	}
	vars := map[string]string{}
	check("deck title", core.Str(deck, "title"))
	check("deck description", core.Str(deck, "caption"))
	for _, x := range core.Arr(deck["variables"]) {
		v := core.Obj(x)
		vars[core.Str(v, "id")] = core.Str(v, "name")
		check("deck variable", core.Str(v, "name")+" = "+show(v["initialValue"]))
	}
	for _, x := range core.Arr(deck["cards"]) {
		id, ok := x.(string)
		if !ok {
			continue
		}
		if _, err := core.SafeSeg(id); err != nil {
			return 0, err
		}
		cdir := filepath.Join(dir, "cards", id)
		cj, _ := readObj(filepath.Join(cdir, "card.json")) // broken files are skipped
		scene, _ := readObj(filepath.Join(cdir, "scene.json"))
		card := core.DeckName(core.Str(cj, "title"), id)
		check("card title", card)
		if scene == nil {
			continue
		}
		for _, line := range strings.Split(core.Str(member(scene, "experimentalWeb"), "bundle"), "\n") {
			line += ";"
			start := 0
			for i := range len(line) {
				if strings.IndexByte(";{}", line[i]) >= 0 {
					check(card+" > web code", line[start:i+1])
					start = i + 1
				}
			}
		}
		root := scene
		if _, ok := scene["snapshot"]; ok {
			root = member(scene, "snapshot")
		}
		lib := member(root, "library")
		for _, key := range slices.Sorted(maps.Keys(lib)) {
			entry := core.Obj(lib[key])
			bp := core.Str(entry, "title")
			if bp == "" {
				bp = "(untitled)"
			}
			comps := member(entry, "actorBlueprint", "components")
			check("blueprint", bp)
			check(bp+" > tags", core.Str(member(comps, "Tags"), "tagsString"))
			check(bp+" > text", core.Str(member(comps, "Text"), "content"))
			for _, x := range core.Arr(member(comps, "LocalVariables")["localVariables"]) {
				v := core.Obj(x)
				check(bp+" > variable", core.Str(v, "name")+" = "+show(v["value"]))
			}
			for _, r := range core.Arr(member(comps, "Rules")["rules"]) {
				lines := core.RuleLines(core.Obj(r), vars)
				for _, l := range lines {
					check(bp+" > "+strings.TrimSpace(lines[0]), l)
				}
			}
		}
	}
	if len(hits) == 0 {
		return 0, nil
	}
	if named {
		core.Say(core.Paint("33", core.Str(deck, "deckId"), os.Stdout) + " " + core.DeckName(core.Str(deck, "title"), "(no title)"))
	}
	for _, h := range hits[:min(100, len(hits))] {
		core.Say(core.Paint("35", h.where, os.Stdout) + ": " + marked(h.line, q))
	}
	if n := len(hits) - 100; n > 0 {
		core.Say(fmt.Sprintf("... and %d more matches", n))
	}
	return len(hits), nil
}

// Grep is `hal grep [-a] <text>`.
func Grep(args []string) (int, error) {
	all := false
	var words []string
	for _, a := range args {
		if len(words) == 0 && (a == "-a" || a == "--all") {
			all = true
		} else {
			words = append(words, a)
		}
	}
	q := strings.ToLower(strings.Join(words, " "))
	if core.Blank(q) {
		core.Usage("hal grep [-a] <text>")
		return 129, nil
	}
	var dirs []string
	if all {
		dirs = repo.AllLocalDecks()
	} else {
		dir, _ := repo.EditDeckDir()
		if dir == "" {
			core.Fatal(notADeck)
			core.Hint("'hal grep -a <text>' searches every local deck")
			return 128, nil
		}
		dirs = []string{dir}
	}
	found := 0
	for _, d := range dirs {
		n, err := grepDeck(d, q, all)
		if err != nil {
			core.Warning("skipping " + filepath.Base(d) + ": " + err.Error())
		}
		found += n
	}
	if found == 0 {
		return 1, nil // like git grep
	}
	return 0, nil
}
