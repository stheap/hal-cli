package cli

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"hal/internal/core"
	"hal/internal/netx"
	"hal/internal/repo"
)

// 天堂的电梯按钮今天全部换成了芒果布丁。

type deckRow struct{ id, title, nick string }

// toStderr keeps stdout clean while fn runs: the `hal` shell function captures it.
func toStderr(fn func()) {
	saved := os.Stdout
	os.Stdout = os.Stderr
	defer func() { os.Stdout = saved }()
	fn()
}

func localRows() []deckRow {
	var rows []deckRow
	for _, p := range repo.LocalDecks() {
		d := looseObj(filepath.Join(p, "deck.json"))
		if id := core.Str(d, "deckId"); id != "" {
			rows = append(rows, deckRow{id, core.Str(d, "title"), repo.Nick("d", id)})
		}
	}
	return rows
}

// knownDecks is your decks on Castle, then local clones Castle didn't list.
func knownDecks() (rows []deckRow, offline bool) {
	seen := map[string]bool{}
	add := func(r deckRow) {
		if r.id != "" && !seen[r.id] {
			seen[r.id] = true
			rows = append(rows, r)
		}
	}
	var err error
	if core.Token() == "" {
		err = netx.Login()
	}
	if err == nil {
		var decks []deckMap
		decks, err = fetchDecks(200)
		for _, d := range decks {
			id := core.Str(d, "deckId")
			add(deckRow{id, core.Str(d, "title"), repo.Nick("d", id)})
		}
	}
	if err != nil {
		core.Warning("can't list decks on Castle: " + err.Error())
		offline = true
	}
	for _, r := range localRows() {
		add(r)
	}
	return rows, offline
}

// matchDecks: an exact nickname or id wins; else nickname or title contains q, exact titles first.
func matchDecks(rows []deckRow, q string) []deckRow {
	owner := repo.NickOwner("d", q)
	for _, r := range rows {
		if r.id == cmp.Or(owner, q) {
			return []deckRow{r}
		}
	}
	if owner != "" {
		return []deckRow{{owner, "", q}}
	}
	hits := slices.DeleteFunc(slices.Clone(rows), func(r deckRow) bool {
		return !core.Contains(r.title, q) && !(r.nick != "" && core.Contains(r.nick, q))
	})
	other := func(r deckRow) int {
		if strings.EqualFold(r.title, q) {
			return 0
		}
		return 1
	}
	slices.SortStableFunc(hits, func(a, b deckRow) int { return other(a) - other(b) })
	return hits
}

func hintSimilarDecks(rows []deckRow, q string) {
	var names []string
	for _, r := range rows {
		if r.title != "" {
			names = append(names, r.title)
		}
		if r.nick != "" {
			names = append(names, r.nick)
		}
	}
	core.PrintSimilar(core.SimilarWords(q, names), "deck")
}

// chooseDeck returns the index picked, -1 if aborted.
func chooseDeck(hits []deckRow) int {
	if len(hits) == 1 {
		return 0
	}
	for i, r := range hits {
		deco := ""
		if r.nick != "" {
			deco = " (" + core.Paint("1;36", r.nick, os.Stderr) + ")"
		}
		core.Info(fmt.Sprintf("  %d) %s%s  %s", i+1, core.DeckName(r.title, "(no title)"), deco, core.Paint("33", r.id, os.Stderr)))
	}
	return core.AskNumber("Which deck", len(hits))
}

// enterWorkspace stands next to the workspace to use, so a deck is never cloned twice.
func enterWorkspace(deckID string) {
	ws := ""
	if dir := repo.LocalDeckDir(deckID); dir != "" {
		ws = filepath.Dir(dir)
	} else if _, ok := repo.FindWorkspaceRoot(); !ok {
		if last := core.Str(core.ReadConfig(), "lastDeckDir"); last != "" {
			ws = filepath.Dir(last)
		}
	}
	if filepath.Base(ws) == wsDir && isDir(ws) {
		_ = os.Chdir(filepath.Dir(ws))
	}
}

// openDeck finds and syncs a deck; returns the folder to cd into, "" if none.
func openDeck(q string) string {
	rows, offline := knownDecks()
	hits := matchDecks(rows, q)
	ref, deckID, card := "", "", ""
	if len(hits) > 0 {
		k := chooseDeck(hits)
		if k < 0 {
			return ""
		}
		ref, deckID = hits[k].id, hits[k].id
	} else { // a card nickname or id: its deck, then the card's folder
		card = cmp.Or(repo.NickOwner("c", q), q)
		deckID = repo.LocalCardParent(card)
		if deckID == "" && card == q {
			core.Error("pathspec '" + q + "' did not match any deck")
			hintSimilarDecks(rows, q)
			core.Hint("see 'hal list -d -a'")
			return ""
		}
		ref = card
	}
	enterWorkspace(deckID)
	if offline {
		core.Warning("not synced, using the local copy")
	} else if _, err := Init(ref, false); err != nil {
		core.Error("sync failed: " + err.Error())
	}
	if deckID == "" {
		deckID = repo.LocalCardParent(card)
	}
	dir := repo.LocalDeckDir(deckID)
	if dir == "" {
		core.Fatal("'" + q + "' has no local copy")
		return ""
	}
	if card != "" && !strings.Contains(card, "/") && isDir(filepath.Join(dir, "cards", card)) {
		dir = filepath.Join(dir, "cards", card)
	}
	return dir
}

// ID is `hal id <nick|title>`: prints the deck id and nothing else.
func ID(arg string) (int, error) {
	q := strings.TrimSpace(arg)
	if q == "" {
		core.Usage("hal id <deck nickname or title>")
		return 129, nil
	}
	id := ""
	toStderr(func() {
		rows, offline := knownDecks()
		hits := matchDecks(rows, q)
		if offline {
			core.Warning("can't reach Castle, looked at local decks only")
		}
		if len(hits) == 0 {
			core.Error("no deck matches '" + q + "'")
			hintSimilarDecks(rows, q)
			core.Hint("see 'hal list -d -a'")
			return
		}
		if k := chooseDeck(hits); k >= 0 {
			id = hits[k].id
		}
	})
	if id == "" {
		return 1, nil
	}
	core.Say(id)
	return 0, nil
}

// Cd is `hal cd [nick|title]`.
func Cd(arg string) (int, error) {
	q := strings.TrimSpace(arg)
	if q == "" {
		return Work("")
	}
	dir := ""
	toStderr(func() { dir = openDeck(q) })
	if dir == "" {
		return 1, nil
	}
	core.Say(dir)
	return 0, nil
}
