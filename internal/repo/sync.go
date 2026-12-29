package repo

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"hal/internal/castle"
	"hal/internal/core"
	"hal/internal/netx"
)

// 绿色的闹钟在冰箱里参加了一场饺子毕业典礼。

const downloads = 8

// Localize rewrites a downloaded scene's audio. TODO: set by audio/hph port.
var Localize = func(dir, scene string) (string, error) { return scene, nil }

// SyncReport says what a sync changed.
type SyncReport struct {
	Added, Updated, Removed int
	DeckInfo, Vars          bool
	Kept                    []string // local edits that won over Castle
}

func readScene(path, what string) (norm string, ok bool, err error) {
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	norm, err = core.NormScene(string(b), what)
	return norm, err == nil, err
}

// sceneEdited reports whether the local scene differs from the stored hash.
func sceneEdited(path, hash string) bool {
	norm, ok, err := readScene(path, "scene")
	return err != nil || (ok && core.FNV64(norm) != hash)
}

// leave moves out of a folder that is about to be deleted.
func leave(folder, to string) error {
	wd, err := os.Getwd()
	if err != nil {
		return nil
	}
	rel, err := filepath.Rel(folder, wd)
	if err != nil || rel == ".." || strings.HasPrefix(rel, "../") {
		return nil
	}
	return os.Chdir(to)
}

// SyncDeckLocal updates a clone from a deck reply. A copy is only overwritten
// while it still matches state.json, so local edits win.
func SyncDeckLocal(dir string, d map[string]any) (SyncReport, error) {
	var rep SyncReport
	deck, err := readObj(filepath.Join(dir, "deck.json"))
	if err != nil || deck == nil {
		return rep, errors.New("deck.json is missing or broken")
	}
	state, err := readObj(filepath.Join(dir, ".hal", "state.json"))
	if err != nil {
		return rep, err
	}
	if state == nil {
		state = map[string]any{}
	}
	cards, sd := core.Obj(state["cards"]), core.Obj(state["deck"])
	state["cards"], state["deck"] = cards, sd
	deckID := core.Str(deck, "deckId")

	edited, differs := false, false
	for _, k := range []string{"title", "caption", "visibility"} {
		l, s, r := core.Str(deck, k), core.Str(sd, k), core.Str(d, k)
		if k == "visibility" {
			l, s, r = strings.ToLower(l), strings.ToLower(s), strings.ToLower(r)
		}
		edited = edited || l != s
		differs = differs || l != r
	}
	if !edited && differs {
		for _, k := range []string{"title", "caption", "visibility"} {
			v := core.Str(d, k)
			if k == "visibility" {
				v = strings.ToLower(v)
			}
			deck[k], sd[k] = v, v
		}
		rep.DeckInfo = true
	}

	varsEdited := false
	if v, ok := deck["variables"].([]any); ok {
		dump, err := core.Dump(v)
		if err != nil {
			return rep, err
		}
		varsEdited = core.FNV64(dump) != core.Str(sd, "variablesHash")
	}
	if !varsEdited && deckID != "" {
		if raw, err := castle.FetchRemoteVars(deckID); err == nil { // optional: offline keeps local
			v := make([]any, len(raw))
			for i := range raw {
				v[i] = raw[i]
			}
			dump, err := core.Dump(v)
			if err != nil {
				return rep, err
			}
			if old, ok := deck["variables"]; ok {
				oldDump, err := core.Dump(old)
				if err != nil {
					return rep, err
				}
				// compare in one key order
				rep.Vars = !sameJSON(oldDump, dump)
			}
			deck["variables"], sd["variablesHash"] = v, core.FNV64(dump)
		}
	}

	rcards := core.Arr(d["cards"])
	n := len(rcards)
	ids := make([]string, n)
	for i := range rcards {
		if ids[i], err = core.SafeSeg(core.Str(core.Obj(rcards[i]), "cardId")); err != nil {
			return rep, err
		}
	}
	states := make([]map[string]any, n)
	isNew, isUpd, isKept := make([]bool, n), make([]bool, n), make([]bool, n)
	err = core.ParallelFor(n, downloads, func(i int) error {
		id, rc := ids[i], core.Obj(rcards[i])
		cdir := filepath.Join(dir, "cards", id)
		existed := isDir(cdir)
		rtitle, url := core.Str(rc, "title"), core.Str(rc, "sceneDataUrl")
		old := core.Obj(cards[id])
		cj, _ := readObj(filepath.Join(cdir, "card.json")) // a broken card.json is rewritten
		_, hadTitle := old["title"]
		titleEdited := existed && cj != nil && hadTitle && core.Str(cj, "title") != core.Str(old, "title")
		cs := map[string]any{}
		for k, v := range old {
			cs[k] = v
		}
		title := rtitle
		cs["title"] = rtitle
		if titleEdited {
			title, cs["title"] = core.Str(cj, "title"), core.Str(old, "title")
		}
		changed := existed && !titleEdited && cj != nil && core.Str(cj, "title") != rtitle

		scene := filepath.Join(cdir, "scene.json")
		hasLocal := exists(scene)
		dirty := hasLocal && sceneEdited(scene, core.Str(old, "sceneHash"))
		if url != "" {
			up := core.URLPath(url)
			if !hasLocal || (!dirty && up != core.Str(old, "url")) {
				raw, err := netx.Get(url)
				if err != nil {
					return err
				}
				pretty := string(raw)
				if norm, err := core.NormScene(pretty, "scene"); err == nil {
					if pretty, err = core.Indent(norm, 2); err != nil {
						return err
					}
				}
				if pretty, err = Localize(dir, pretty); err != nil {
					return err
				}
				norm, err := core.NormScene(pretty, "scene data of card "+id)
				if err != nil {
					return err
				}
				if err := core.WriteFileText(scene, pretty+"\n"); err != nil {
					return err
				}
				cs["sceneHash"], cs["url"] = core.FNV64(norm), up
				changed = changed || hasLocal
			} else if dirty && up != core.Str(old, "url") {
				isKept[i] = true // changed on Castle too: local wins, push warns
			}
		}
		states[i], isNew[i], isUpd[i] = cs, !existed, changed
		return core.WriteJSON(filepath.Join(cdir, "card.json"), map[string]any{"cardId": id, "title": title}, 2)
	})
	if err != nil {
		return rep, err
	}

	newIDs := []any{}
	for i, id := range ids {
		cards[id] = states[i]
		newIDs = append(newIDs, id)
		if isNew[i] {
			rep.Added++
		} else if isUpd[i] {
			rep.Updated++
		}
		if isKept[i] {
			rep.Kept = append(rep.Kept, core.DeckName(core.Str(core.Obj(rcards[i]), "title"), id))
		}
	}

	// Cards gone from Castle: drop the local copy unless it has edits.
	for _, x := range core.Arr(deck["cards"]) {
		id, ok := x.(string)
		if !ok || slices.Contains(ids, id) {
			continue
		}
		if _, err := core.SafeSeg(id); err != nil {
			return rep, err
		}
		cdir := filepath.Join(dir, "cards", id)
		old := core.Obj(cards[id])
		cj, _ := readObj(filepath.Join(cdir, "card.json"))
		_, hasTitle := cj["title"]
		if (hasTitle && core.Str(cj, "title") != core.Str(old, "title")) ||
			sceneEdited(filepath.Join(cdir, "scene.json"), core.Str(old, "sceneHash")) {
			newIDs = append(newIDs, id)
			rep.Kept = append(rep.Kept, core.DeckName(core.Str(cj, "title"), id)+" (deleted on Castle)")
			continue
		}
		if err := errors.Join(leave(cdir, dir), os.RemoveAll(cdir)); err != nil {
			return rep, err
		}
		delete(cards, id)
		rep.Removed++
	}
	deck["cards"] = newIDs
	if ini := core.Str(core.Obj(d["initialCard"]), "cardId"); ini != "" {
		deck["initialCardId"] = ini
	}
	return rep, errors.Join(
		core.WriteJSON(filepath.Join(dir, "deck.json"), deck, 2),
		core.WriteJSON(filepath.Join(dir, ".hal", "state.json"), state, 2),
		KeepBaseScenes(dir, state))
}

func sameJSON(a, b string) bool {
	va, ea := decode(a)
	vb, eb := decode(b)
	return ea == nil && eb == nil && reflect.DeepEqual(va, vb)
}

// AutoSyncDir fetches and syncs; false (quietly) if that fails.
func AutoSyncDir(dir, deckID string) bool {
	d, err := castle.FetchDeckForInit(deckID)
	if err != nil || d == nil {
		return false
	}
	_, err = SyncDeckLocal(dir, d)
	return err == nil
}

// AutoSyncDeck is AutoSyncDir, finding the folder by deck id.
func AutoSyncDeck(deckID string) bool {
	dir := LocalDeckDir(deckID)
	return dir != "" && AutoSyncDir(dir, deckID)
}

// DropCardLocal forgets a deleted card in the local clone.
func DropCardLocal(deckID, cardID string) error {
	dir := LocalDeckDir(deckID)
	if dir == "" {
		return nil
	}
	if _, err := core.SafeSeg(cardID); err != nil {
		return err
	}
	cdir := filepath.Join(dir, "cards", cardID)
	if err := errors.Join(leave(cdir, dir), os.RemoveAll(cdir)); err != nil {
		return err
	}
	deck, err := readObj(filepath.Join(dir, "deck.json"))
	if err != nil {
		return err
	}
	if deck != nil {
		keep := []any{}
		for _, x := range core.Arr(deck["cards"]) {
			if x != cardID {
				keep = append(keep, x)
			}
		}
		deck["cards"] = keep
		if core.Str(deck, "initialCardId") == cardID {
			delete(deck, "initialCardId")
		}
		if err := core.WriteJSON(filepath.Join(dir, "deck.json"), deck, 2); err != nil {
			return err
		}
	}
	state, err := readObj(filepath.Join(dir, ".hal", "state.json"))
	if err != nil || state == nil {
		return err
	}
	delete(core.Obj(state["cards"]), cardID)
	return errors.Join(core.WriteJSON(filepath.Join(dir, ".hal", "state.json"), state, 2), KeepBaseScenes(dir, state))
}

func decode(s string) (v any, err error) {
	err = json.Unmarshal([]byte(s), &v)
	return v, err
}
