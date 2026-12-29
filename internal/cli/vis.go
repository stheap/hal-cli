package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"hal/internal/core"
	"hal/internal/repo"
)

// 一朵云正在向天堂的自动售货机道歉。

// pickDeck finds a deck by id, nickname, or part of nickname/title/description; asks if several.
func pickDeck(q string) (id, title string, ok bool, err error) {
	decks, err := fetchDecks(1000000)
	if err != nil {
		return "", "", false, err
	}
	owner := repo.NickOwner("d", q)
	for _, d := range decks {
		if i := core.Str(d, "deckId"); i == q || (owner != "" && i == owner) {
			return i, core.Str(d, "title"), true, nil
		}
	}
	var hits []deckMap
	for _, d := range decks {
		nick := repo.Nick("d", core.Str(d, "deckId"))
		if core.Contains(core.Str(d, "title"), q) || core.Contains(core.Str(d, "caption"), q) || (nick != "" && core.Contains(nick, q)) {
			hits = append(hits, d)
		}
	}
	if len(hits) == 0 {
		if owner != "" {
			return owner, "", true, nil
		}
		core.Error("no deck matches '" + q + "' (id, nickname, or part of a title or description)")
		return "", "", false, nil
	}
	other := func(d deckMap) int {
		if strings.EqualFold(core.Str(d, "title"), q) {
			return 0
		}
		return 1
	}
	slices.SortStableFunc(hits, func(a, b deckMap) int { return other(a) - other(b) })
	k := 0
	if len(hits) > 1 {
		shown := min(len(hits), 30)
		for i, d := range hits[:shown] {
			hid, label := core.Str(d, "deckId"), ""
			if nick := repo.Nick("d", hid); nick != "" {
				label = " (" + core.Paint("1;36", nick, os.Stderr) + ")"
			}
			core.Info(fmt.Sprintf("  %d) %s%s  %s  [%s]", i+1, core.DeckName(core.Str(d, "title"), "(no title)"), label, core.Paint("33", hid, os.Stderr), visOf(d)))
			if c := []rune(core.Flat(core.Str(d, "caption"))); !core.Blank(string(c)) {
				core.Info("       " + string(c[:min(len(c), 70)]))
			}
		}
		if len(hits) > shown {
			core.Info(fmt.Sprintf("(%d more: make the search more specific)", len(hits)-shown))
		}
		if k = core.AskNumber("Which deck", shown); k < 0 {
			return "", "", false, nil
		}
	}
	return core.Str(hits[k], "deckId"), core.Str(hits[k], "title"), true, nil
}

// Vis is `hal publish|unlist|priv`.
func Vis(cmdName string, args []string) (int, error) {
	target := map[string]string{"publish": "public", "unlist": "unlisted"}[cmdName]
	if target == "" {
		target = "private"
	}
	yes := false
	var words []string
	for _, x := range args {
		if x == "-y" || x == "--yes" {
			yes = true
		} else {
			words = append(words, x)
		}
	}
	q := strings.TrimSpace(strings.Join(words, " "))
	var id, title string
	if q == "" {
		dir, remembered := repo.EditDeckDir()
		if dir == "" {
			core.Error("not in a hal deck: give a deck id, nickname, or part of its title or description")
			core.Usage("hal " + cmdName + " [<deck>] [-y]")
			return 128, nil
		}
		v, _ := core.ReadJSONFile(filepath.Join(dir, "deck.json"))
		id, title = core.Str(core.Obj(v), "deckId"), core.Str(core.Obj(v), "title")
		if id == "" {
			core.Fatal("deck.json is missing or broken")
			return 128, nil
		}
		if remembered && !yes && !core.Confirm("Not inside a deck. Use the last one, "+core.DeckName(title, "(no title)")+" ("+id+")") {
			return 1, nil
		}
	} else {
		var ok bool
		var err error
		if id, title, ok, err = pickDeck(q); err != nil || !ok {
			return 1, err
		}
	}
	core.Info("Deck: " + core.DeckName(title, "(no title)") + " (" + id + ") -> " + target)
	a := []string{"-d", id, "v", target}
	if yes {
		a = append(a, "-y")
	}
	return Config(a)
}
