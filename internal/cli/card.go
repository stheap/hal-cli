package cli

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"hal/internal/castle"
	"hal/internal/core"
	"hal/internal/netx"
	"hal/internal/repo"
)

// 天堂里的椰果委员会刚刚批准了会飞的吸管。

const wsDir = ".hal-workspace"

// lookupCard finds a card's deck on Castle. It reports its own errors.
func lookupCard(cardID string) (deckID string, d deckMap) {
	deckID, err := repo.FindCardParent(cardID)
	if err == nil && deckID != "" {
		d, err = castle.FetchDeckForInit(deckID)
	}
	if d == nil {
		why := ""
		if err != nil {
			why = " (" + err.Error() + ")"
		}
		core.Error("pathspec '" + cardID + "' did not match any card" + why)
	}
	return deckID, d
}

func cardIn(d deckMap, cardID string) map[string]any {
	for _, c := range core.Arr(d["cards"]) {
		if m := core.Obj(c); core.Str(m, "cardId") == cardID {
			return m
		}
	}
	return nil
}

// CardRename is `hal card -r`; line is "rename card [card] <title...>".
func CardRename(line string) (int, error) {
	words := strings.Fields(line)
	skip := 0
	for ; skip < len(words) && skip < 2; skip++ {
		l := strings.ToLower(words[skip])
		if !core.IsRenameWord(l) && !core.IsCardWord(l) {
			break
		}
	}
	rest := words[skip:]
	here := repo.CurrentCardID()
	var cardID, title, known string
	if len(rest) > 0 {
		known = repo.LocalCardParent(rest[0])
	}
	switch {
	case known != "":
		cardID, title = rest[0], core.AfterWords(line, skip+1)
	case here != "" && !(len(rest) >= 2 && len(rest[0]) == len(here)):
		cardID, title = here, core.AfterWords(line, skip)
	case len(rest) > 0:
		cardID, title = rest[0], core.AfterWords(line, skip+1)
	default:
		core.Usage("hal card -r [<card>] <new title>")
		return 0, nil
	}
	title = strings.TrimSpace(title)
	deckID, d := lookupCard(cardID)
	if d == nil {
		return 0, nil
	}
	card := cardIn(d, cardID)
	if card == nil {
		core.Error("card " + cardID + " is no longer in that deck")
		return 0, nil
	}
	old := core.Str(card, "title")
	if title == "" {
		t, ok := core.Ask("New title for '"+old+"'", true)
		if !ok {
			return 0, nil
		}
		title = t
	}
	if title == old {
		core.Say("nothing to commit, title unchanged")
		return 0, nil
	}
	// Castle saves a card together with its scene, so re-send the current one
	scene := ""
	if url := core.Str(card, "sceneDataUrl"); url != "" {
		raw, err := netx.Get(url)
		if err == nil {
			scene, err = core.NormScene(string(raw), "scene data of card "+cardID)
		}
		if err != nil {
			return 128, err
		}
	}
	if err := castle.PushCard(castle.DeckMetaOf(d), cardID, title, scene); err != nil {
		return 128, err
	}
	repo.AutoSyncDeck(deckID)
	core.Say(" rename " + core.DeckName(old, cardID) + " => " + title)
	return 0, nil
}

// CardDelete is `hal rm -c [card] [-y] [-f]`.
func CardDelete(ref string, yes, force bool) (int, error) {
	cardID := repo.CurrentCardID()
	if ref != "" {
		cardID = repo.ResolveRef("c", ref)
	}
	if cardID == "" {
		core.Usage("hal rm -c [<card>] [-y] [-f]")
		return 0, nil
	}
	deckID, d := lookupCard(cardID)
	if d == nil {
		return 0, nil
	}
	card := cardIn(d, cardID)
	if card == nil {
		core.Error("card " + cardID + " is not in that deck (already deleted?)")
		return 0, nil
	}
	name := core.DeckName(core.Str(card, "title"), cardID)
	if len(core.Arr(d["cards"])) <= 1 && !force {
		core.Error("cannot delete the only card of deck '" + core.DeckName(core.Str(d, "title"), deckID) + "'")
		core.Hint("delete the deck instead, or use 'hal rm -c -f'")
		return 0, nil
	}
	if !yes && !core.Confirm("Delete card '"+name+"'. This cannot be undone") {
		return 0, nil
	}
	if err := castle.DeleteCard(cardID); err != nil {
		return 128, err
	}
	_ = repo.DropCardLocal(deckID, cardID) // the sync below repairs a failure
	repo.AutoSyncDeck(deckID)
	if err := repo.SetNick("c", cardID, ""); err != nil {
		return 128, err
	}
	core.Say("Deleted card " + name + " (was " + cardID + ").")
	return 0, nil
}

type cardRow struct {
	id, title, nick string
	edited, start   bool
}

type workingCards struct {
	rows               []cardRow
	title, deckID, dir string
	fromMemory         bool
}

// loadWorkingCards syncs the working deck and lists its cards.
func loadWorkingCards() (*workingCards, error) {
	dir, mem := repo.EditDeckDir()
	if dir == "" {
		return nil, errors.New("not a hal deck (or any of the parent directories): .hal")
	}
	read := func(parts ...string) (map[string]any, error) {
		v, err := core.ReadJSONFile(filepath.Join(append([]string{dir}, parts...)...))
		return core.Obj(v), err
	}
	deck, err := read("deck.json")
	if err == nil && core.Str(deck, "deckId") != "" {
		repo.AutoSyncDir(dir, core.Str(deck, "deckId"))
		deck, err = read("deck.json")
	}
	if err != nil {
		return nil, err
	}
	state, err := read(".hal", "state.json")
	if err != nil {
		return nil, err
	}
	hist, err := repo.ReadHistory(dir)
	if err != nil {
		return nil, err
	}
	sc := repo.HeadTree(state, hist).Cards
	w := &workingCards{title: core.Str(deck, "title"), deckID: core.Str(deck, "deckId"), dir: dir, fromMemory: mem}
	for _, x := range core.Arr(deck["cards"]) {
		id, ok := x.(string)
		if !ok {
			continue
		}
		cj, cerr := read("cards", id, "card.json")
		old := core.Obj(sc[id])
		row := cardRow{id: id, title: core.Str(cj, "title"), nick: repo.Nick("c", id), start: id == core.Str(deck, "initialCardId")}
		row.edited = cerr == nil && cj["title"] != nil && core.Str(cj, "title") != core.Str(old, "title")
		if !row.edited {
			if raw, err := os.ReadFile(filepath.Join(dir, "cards", id, "scene.json")); err == nil {
				n, err := core.NormScene(string(raw), "scene")
				row.edited = err != nil || core.FNV64(n) != core.Str(old, "sceneHash")
			}
		}
		w.rows = append(w.rows, row)
	}
	return w, nil
}

func (w *workingCards) header() {
	core.OnDeckLine(w.title, w.deckID)
	if w.fromMemory {
		core.Hint("using the last deck you opened")
	}
}

func printCardRow(c cardRow) {
	mark := "  "
	if c.edited {
		mark = paintOut("31", " M")
	}
	line := mark + " " + paintOut("33", c.id) + "  " + cmp.Or(strings.TrimSpace(c.title), "(no title)")
	var deco []string
	if c.start {
		deco = append(deco, paintOut("1;36", "start"))
	}
	if c.nick != "" {
		deco = append(deco, paintOut("1;32", c.nick))
	}
	if len(deco) > 0 {
		line += paintOut("33", " (") + strings.Join(deco, paintOut("33", ", ")) + paintOut("33", ")")
	}
	core.Say(line)
}

// newest and oldest go by when Castle last saw the card change
func sortCards(rows []cardRow, how, deckID string) {
	if how == "az" {
		slices.SortStableFunc(rows, func(a, b cardRow) int { return nameBefore(a.title, b.title) })
		return
	}
	d, err := queryDeck("cards { cardId lastModified }", deckID)
	if err != nil {
		core.Warning("could not get card dates, showing deck order")
		return
	}
	when := map[string]string{}
	for _, c := range core.Arr(d["cards"]) {
		when[core.Str(core.Obj(c), "cardId")] = core.Str(core.Obj(c), "lastModified")
	}
	slices.SortStableFunc(rows, func(a, b cardRow) int { return strings.Compare(when[b.id], when[a.id]) })
	if how == "old" {
		slices.Reverse(rows)
	}
}

func listCards(o listOpts) (int, error) {
	w, err := loadWorkingCards()
	if err != nil {
		core.Fatal(err.Error())
		return 1, nil
	}
	w.header()
	if len(w.rows) == 0 {
		core.Say("No cards yet")
		return 0, nil
	}
	edited := slices.ContainsFunc(w.rows, func(c cardRow) bool { return c.edited })
	sortCards(w.rows, o.sort, w.deckID)
	for _, c := range pageOf(w.rows, o, o.size(100)) {
		printCardRow(c)
	}
	pageFooter(len(w.rows), o, o.size(100))
	hist, err := repo.ReadHistory(w.dir)
	if err != nil {
		return 128, err
	}
	if ahead := repo.AheadCount(hist); ahead > 0 {
		core.Say("\nYour deck is ahead of Castle by " + core.Plural(ahead, "commit") + ".\n  (use \"hal push\" to publish your local commits)")
	}
	if edited {
		core.Say("\nChanges not committed:\n  (use \"hal commit -m <msg>\" to record them)")
	} else {
		core.Say("\nnothing to commit, working deck clean")
	}
	return 0, nil
}

func findCards(query string, o listOpts) (int, error) {
	q := strings.TrimSpace(query)
	if q == "" {
		core.Usage("hal find -c <pattern>")
		return 129, nil
	}
	w, err := loadWorkingCards()
	if err != nil {
		core.Fatal(err.Error())
		return 1, nil
	}
	rank := func(c cardRow) int {
		switch {
		case c.id == q || (c.nick != "" && strings.EqualFold(c.nick, q)):
			return 0
		case c.nick != "" && core.Contains(c.nick, q):
			return 1
		case strings.EqualFold(c.title, q):
			return 2
		case core.Contains(c.title, q):
			return 3
		}
		return 9
	}
	found := slices.DeleteFunc(slices.Clone(w.rows), func(c cardRow) bool { return rank(c) == 9 })
	if len(found) == 0 {
		return 1, nil
	}
	w.header()
	if o.sorted {
		sortCards(found, o.sort, w.deckID)
	} else {
		slices.SortStableFunc(found, func(a, b cardRow) int { return rank(a) - rank(b) })
	}
	for _, c := range pageOf(found, o, o.size(100)) {
		printCardRow(c)
	}
	pageFooter(len(found), o, o.size(100))
	return 0, nil
}

// CardNew is `hal card -n [nick] [-t title]`.
func CardNew(nick, title string) (int, error) {
	dir, _ := repo.EditDeckDir()
	if dir == "" {
		core.Fatal("not a hal deck (or any of the parent directories): .hal")
		return 128, nil
	}
	v, _ := core.ReadJSONFile(filepath.Join(dir, "deck.json"))
	deckID := core.Str(core.Obj(v), "deckId")
	if deckID == "" {
		core.Fatal("deck.json is missing or broken in " + dir)
		return 128, nil
	}
	nick, title = strings.TrimSpace(nick), strings.TrimSpace(title)
	if nick != "" && repo.NickOwner("c", nick) != "" {
		core.Error("nickname '" + nick + "' already exists")
		return 1, nil
	}
	d, err := castle.FetchDeckForInit(deckID)
	if err != nil {
		return 128, err
	}
	if d == nil {
		core.Fatal("repository '" + deckID + "' not found")
		return 128, nil
	}
	cards := core.Arr(d["cards"])
	if title == "" && nick == "" {
		t, ok := core.Ask("Title (optional)", false)
		if !ok {
			return 1, nil
		}
		title = t
	}
	if title == "" {
		title = fmt.Sprintf("Card %d", len(cards)+1)
	}
	sample := deckID
	if len(cards) > 0 {
		sample = core.Str(core.Obj(cards[0]), "cardId")
	}
	cid := ""
	for range 20 {
		if cid, err = core.NewDeckID(len(sample), sample); err != nil {
			return 128, err
		}
		if cardIn(d, cid) == nil {
			break
		}
	}
	dm := castle.DeckMetaOf(d)
	dm.ID = cmp.Or(dm.ID, deckID)
	if err := castle.PushCard(dm, cid, title, ""); err != nil {
		return 128, err
	}
	label := ""
	if nick != "" {
		if err := repo.SetNick("c", cid, nick); err != nil {
			return 128, err
		}
		label = " (" + nick + ")"
	}
	local := repo.AutoSyncDeck(dm.ID)
	core.Say("[" + core.DeckName(dm.Title, dm.ID) + "] " + title)
	core.Say(" create card " + cid + label)
	if local {
		core.Say(" create mode 100644 " + filepath.Join(wsDir, filepath.Base(dir), "cards", cid, "card.json"))
	}
	return 0, nil
}

// Work is `hal work [deck|card|nick]`: prints a local copy's folder for the shell function.
func Work(ref string) (int, error) {
	r, dir := strings.TrimSpace(ref), ""
	if r == "" {
		if dir, _ = repo.EditDeckDir(); dir == "" {
			core.Fatal("not a hal deck (or any of the parent directories): .hal")
			return 128, nil
		}
	} else {
		id := repo.ResolveRef("x", r)
		if dir = repo.LocalDeckDir(id); dir == "" {
			if parent := repo.LocalCardParent(id); parent != "" {
				dir = repo.LocalDeckDir(parent)
			}
		}
		if dir == "" {
			core.Fatal("'" + r + "' does not have a local copy")
			core.Hint("run 'hal ok " + r + "'")
			return 128, nil
		}
	}
	core.Say(dir)
	return 0, nil
}
