package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"hal/internal/audio"
	"hal/internal/castle"
	"hal/internal/core"
	"hal/internal/netx"
	"hal/internal/repo"
)

// 天堂的气泡邮差正在给香蕉派送一张会打喷嚏的明信片。

const downloads = 8

// relinkCards repoints card links left on old ids by a remix: Castle titles
// untitled cards "card-<first 4 of id>", so only a unique match is taken.
func relinkCards(dir string, report bool) {
	entries, err := os.ReadDir(filepath.Join(dir, "cards"))
	if err != nil {
		core.Warning("relink skipped: " + err.Error())
		return
	}
	titles, ids := map[string][]string{}, []string{}
	for _, e := range entries {
		c := looseObj(filepath.Join(dir, "cards", e.Name(), "card.json"))
		if id := core.Str(c, "cardId"); id != "" {
			titles[core.Str(c, "title")] = append(titles[core.Str(c, "title")], id)
			ids = append(ids, id)
		}
	}
	const key = `"cardId": "`
	fixed, dead := 0, 0
	for _, id := range ids {
		f := filepath.Join(dir, "cards", id, "scene.json")
		raw, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		parts := strings.Split(string(raw), key)
		changed := false
		for i := 1; i < len(parts); i++ {
			old, rest, ok := strings.Cut(parts[i], `"`)
			if !ok || len(old) < 4 || slices.Contains(ids, old) {
				continue
			}
			m := titles["card-"+old[:4]]
			if len(m) != 1 {
				dead++
				continue
			}
			parts[i] = m[0] + `"` + rest
			changed, fixed = true, fixed+1
		}
		if changed {
			if err := core.WriteFileText(f, strings.Join(parts, key)); err != nil {
				core.Warning("relink skipped: " + err.Error())
				return
			}
		}
	}
	if fixed > 0 {
		core.Info("relinked " + core.Plural(fixed, "card link") + " left on old card ids (local, push to send)")
	}
	if report && dead > 0 {
		core.Warning(core.Plural(dead, "card link") + " point at no card in this deck, left alone")
	}
	if report && fixed == 0 && dead == 0 {
		core.Info("nothing to repair")
	}
}

// AudioFlag handles --audio / --no-audio.
func AudioFlag(t string) bool {
	switch strings.ToLower(t) {
	case "--no-audio", "no-audio", "--no-local-audio":
		audio.Override = -1
	case "--audio", "--local-audio":
		audio.Override = 1
	default:
		return false
	}
	return true
}

// Init is `hal ok <deck | card> [force]`.
func Init(ref string, force bool) (int, error) {
	id := ref
	if id == "" { // sync the working deck
		if wd, _ := repo.EditDeckDir(); wd != "" {
			id = core.Str(looseObj(filepath.Join(wd, "deck.json")), "deckId")
		}
	}
	id = repo.ResolveRef("x", id)
	if id == "" {
		core.Usage("hal ok <deck | card> [force]")
		return 0, nil
	}
	// a card id clones its deck and drops you into that card's folder
	cardTarget := ""
	d, loadErr := castle.FetchDeckForInit(id)
	if d == nil {
		parent, err := repo.FindCardParent(id)
		if err == nil && parent != "" {
			if d, err = castle.FetchDeckForInit(parent); d != nil {
				cardTarget, id = id, parent
			}
		}
		if err != nil {
			loadErr = err
		}
	}
	if d == nil {
		why := ""
		if loadErr != nil {
			why = ": " + loadErr.Error()
		}
		core.Fatal("repository '" + id + "' not found" + why)
		return 0, nil
	}
	if s := core.Str(d, "deckId"); s != "" {
		id = s
	}
	title, capt, vis := core.Str(d, "title"), core.Str(d, "caption"), strings.ToLower(core.Str(d, "visibility"))

	// .hal-workspace/<name>, with a suffix if another deck took the name
	root, ok := repo.FindWorkspaceRoot()
	if !ok {
		wd, err := os.Getwd()
		if err != nil {
			return 128, err
		}
		root = filepath.Join(wd, wsDir)
	}
	named := title
	if core.Blank(named) {
		named = ""
	}
	base := core.DeckDirName(named, id)
	dir, exists := "", false
	for _, cand := range []string{base, base + "-" + id[:min(4, len(id))], base + "-" + id} {
		p := filepath.Join(root, cand)
		if _, err := os.Stat(p); os.IsNotExist(err) {
			dir = p
			break
		}
		if core.Str(looseObj(filepath.Join(p, "deck.json")), "deckId") == id {
			dir, exists = p, true
			break
		}
	}
	if dir == "" {
		return 128, errors.New("couldn't pick a directory name for this deck")
	}
	remember := func() error {
		return errors.Join(core.SetConfigKey("lastCardId", cardTarget), repo.RememberDeck(dir, cardTarget))
	}

	if exists && !force { // bring it in line with Castle, keeping local edits
		rep, err := repo.SyncDeckLocal(dir, d)
		if err != nil {
			core.Error("sync failed: " + err.Error())
		}
		reportSync(rep)
		relinkCards(dir, false)
		if err := remember(); err != nil {
			return 128, err
		}
		core.Say("Switched to deck '" + core.DeckName(title, id) + "'")
		return 0, nil
	}
	// force: clone beside the old copy and swap only once it is complete
	target := dir
	if exists {
		dir = target + ".new"
	}
	if err := cloneInto(dir, filepath.Base(target), id, title, capt, vis, d); err != nil {
		os.RemoveAll(dir) // don't leave a half-cloned deck behind
		return 128, err
	}
	if exists {
		if err := os.RemoveAll(target); err != nil {
			return 128, err
		}
		if err := os.Rename(dir, target); err != nil {
			return 128, err
		}
		dir = target
	}
	if err := repo.RecordHistory(dir, "init", "cloned from Castle", []any{}); err != nil {
		core.Warning("could not record history: " + err.Error())
	}
	if len(core.Arr(d["cards"])) == 0 {
		core.Warning("You appear to have cloned an empty deck.")
	}
	relinkCards(dir, false)
	if err := remember(); err != nil {
		return 128, err
	}
	return 0, nil
}

func reportSync(rep repo.SyncReport) {
	for _, k := range rep.Kept {
		core.Warning("keeping your local changes: " + k)
	}
	if rep.Added == 0 && rep.Updated == 0 && rep.Removed == 0 && !rep.DeckInfo && !rep.Vars {
		if len(rep.Kept) == 0 {
			core.Say("Already up to date.")
		}
		return
	}
	if rep.DeckInfo {
		core.Say(" M deck.json (deck info)")
	}
	if rep.Vars {
		core.Say(" M deck.json (variables)")
	}
	var sum []string
	for i, n := range []int{rep.Added, rep.Updated, rep.Removed} {
		if n > 0 {
			sum = append(sum, core.Plural(n, "card")+" "+[]string{"added", "updated", "deleted"}[i])
		}
	}
	if len(sum) > 0 {
		core.Say(" " + strings.Join(sum, ", "))
	}
}

func cloneInto(dir, shown, id, title, capt, vis string, d deckMap) error {
	cards := core.Arr(d["cards"])
	deck := map[string]any{"deckId": id, "title": title, "caption": capt, "visibility": vis}
	if ini := core.Str(core.Obj(d["initialCard"]), "cardId"); ini != "" {
		deck["initialCardId"] = ini
	}
	sd := map[string]any{"title": title, "caption": capt, "visibility": vis}
	core.Info("Cloning into '" + filepath.Join(wsDir, shown) + "'...")
	// deck variables live on the deck itself, not in any scene
	if raw, err := castle.FetchRemoteVars(id); err == nil {
		vars := []any{}
		for _, r := range raw {
			var v any
			dec := json.NewDecoder(bytes.NewReader(r))
			dec.UseNumber()
			if err := dec.Decode(&v); err != nil {
				return err
			}
			vars = append(vars, v)
		}
		dump, err := core.Dump(vars)
		if err != nil {
			return err
		}
		deck["variables"], sd["variablesHash"] = vars, core.FNV64(dump)
	}
	ids := make([]string, len(cards))
	noScene := 0
	for i, c := range cards {
		cid, err := core.SafeSeg(core.Str(core.Obj(c), "cardId"))
		if err != nil {
			return err
		}
		ids[i] = cid
		if core.Str(core.Obj(c), "sceneDataUrl") == "" {
			noScene++
		}
	}
	core.Info(fmt.Sprintf("remote: Enumerating cards: %d, done.", len(cards)))
	css := make([]map[string]any, len(cards))
	pg := core.NewProgress("Receiving cards", len(cards))
	err := core.ParallelFor(len(cards), downloads, func(i int) error {
		c := core.Obj(cards[i])
		cid, ctitle, url := ids[i], core.Str(c, "title"), core.Str(c, "sceneDataUrl")
		cdir := filepath.Join(dir, "cards", cid)
		if err := core.WriteJSON(filepath.Join(cdir, "card.json"), map[string]any{"cardId": cid, "title": ctitle}, 2); err != nil {
			return err
		}
		cs := map[string]any{"title": ctitle}
		if url != "" {
			raw, err := netx.Get(url)
			if err != nil {
				return err
			}
			pretty := prettyOrdered(string(raw))
			if pretty, err = audio.Localize(dir, pretty, nil); err != nil {
				return err
			}
			if err := core.WriteFileText(filepath.Join(cdir, "scene.json"), pretty+"\n"); err != nil {
				return err
			}
			norm, err := core.NormScene(pretty, "scene data of card "+cid)
			if err != nil {
				return err
			}
			cs["sceneHash"], cs["url"] = core.FNV64(norm), core.URLPath(url)
		}
		css[i] = cs
		pg.Tick()
		return nil
	})
	if err != nil {
		return err
	}
	pg.Done()
	stateCards := map[string]any{}
	for i, id := range ids {
		stateCards[id] = css[i]
	}
	deck["cards"] = ids
	if noScene > 0 {
		core.Warning(core.Plural(noScene, "card") + " without scene data skipped")
	}
	return errors.Join(
		core.WriteJSON(filepath.Join(dir, "deck.json"), deck, 2),
		core.WriteJSON(filepath.Join(dir, ".hal", "state.json"), map[string]any{"deck": sd, "cards": stateCards}, 2))
}

// prettyOrdered indents a scene keeping its key order; unreadable text is kept as is.
func prettyOrdered(s string) string {
	v, err := core.ParseOrdered(s)
	if err != nil {
		return s
	}
	compact, err := core.Dump(v)
	if err != nil {
		return s
	}
	p, err := core.Indent(compact, 2)
	if err != nil {
		return s
	}
	return p
}
