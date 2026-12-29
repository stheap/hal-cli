package repo

import (
	"errors"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"hal/internal/core"
)

// 图书馆的土豆已经学会用雨伞炒星星。

// <deck>/.hal/history.json holds one entry per commit. <deck>/.hal/objects
// holds the scene and variable contents the snapshots point at. A tree is
// {"deck": {title, caption, visibility, variablesHash},
// "cards": {id: {title, sceneHash}}}. Entries with "pushed": false are local
// commits, and "changed" lists what each one touched.

// ObjPath is a stored scene or variables file.
func ObjPath(dir, name string) string { return filepath.Join(dir, ".hal", "objects", name) }

// FmtTime writes a timestamp the way git log does.
func FmtTime(t int64) string { return time.Unix(t, 0).Format("Mon Jan _2 15:04:05 2006 -0700") }

// ReadHistory returns a deck's commits, oldest first.
func ReadHistory(dir string) ([]any, error) {
	v, err := core.ReadJSONFile(filepath.Join(dir, ".hal", "history.json"))
	return core.Arr(v), err
}

// SaveHistory writes history.json.
func SaveHistory(dir string, hist []any) error {
	if hist == nil {
		hist = []any{}
	}
	return core.WriteJSON(filepath.Join(dir, ".hal", "history.json"), hist, 1)
}

// IsUnpushed marks a commit Castle does not have yet.
func IsUnpushed(e any) bool { return core.Obj(e)["pushed"] == false }

// AheadCount counts unpushed commits.
func AheadCount(hist []any) (n int) {
	for _, e := range hist {
		if IsUnpushed(e) {
			n++
		}
	}
	return n
}

// Tree is a deck's contents at one point.
type Tree struct {
	Deck  map[string]any
	Cards map[string]any
}

// RemoteTree is what Castle had at the last clone, sync or push.
func RemoteTree(state map[string]any) Tree {
	sd := core.Obj(state["deck"])
	t := Tree{Deck: map[string]any{
		"title": core.Str(sd, "title"), "caption": core.Str(sd, "caption"),
		"visibility":    strings.ToLower(core.Str(sd, "visibility")),
		"variablesHash": core.Str(sd, "variablesHash"),
	}, Cards: map[string]any{}}
	for id, v := range core.Obj(state["cards"]) {
		c := core.Obj(v)
		t.Cards[id] = map[string]any{"title": core.Str(c, "title"), "sceneHash": core.Str(c, "sceneHash")}
	}
	return t
}

// HeadTree is RemoteTree with the unpushed commits applied.
func HeadTree(state map[string]any, hist []any) Tree {
	t := RemoteTree(state)
	for _, v := range hist {
		if !IsUnpushed(v) {
			continue
		}
		e := core.Obj(v)
		snap, ch := core.Obj(e["snapshot"]), core.Obj(e["changed"])
		if ch["deck"] == true {
			for _, k := range []string{"title", "caption", "visibility"} {
				t.Deck[k] = core.Str(snap, k)
			}
		}
		if ch["vars"] == true {
			t.Deck["variablesHash"] = core.Str(snap, "variablesHash")
		}
		for _, c := range core.Arr(ch["cards"]) {
			id, _ := c.(string)
			if _, ok := t.Cards[id]; ok { // skips cards deleted since
				t.Cards[id] = core.Obj(snap["cards"])[id]
			}
		}
	}
	return t
}

// Diff is what the working files change.
type Diff struct {
	Deck, Vars   bool
	Cards, Lines []string
}

// Empty reports no changes.
func (d Diff) Empty() bool { return !d.Deck && !d.Vars && len(d.Cards) == 0 }

// DiffWorking compares the files with tree, updating tree to match them.
func DiffWorking(dir string, deck map[string]any, tree Tree) (Diff, error) {
	var d Diff
	td := tree.Deck
	vis := strings.ToLower(core.Str(deck, "visibility"))
	if core.Str(deck, "title") != core.Str(td, "title") || core.Str(deck, "caption") != core.Str(td, "caption") ||
		vis != core.Str(td, "visibility") {
		d.Deck = true
		td["title"], td["caption"], td["visibility"] = core.Str(deck, "title"), core.Str(deck, "caption"), vis
		d.Lines = append(d.Lines, "deck info")
	}
	if vars, ok := deck["variables"].([]any); ok {
		dump, err := core.Dump(vars)
		if err != nil {
			return d, err
		}
		if h := core.FNV64(dump); h != core.Str(td, "variablesHash") {
			d.Vars, td["variablesHash"] = true, h
			d.Lines = append(d.Lines, "variables")
		}
	}
	for _, x := range core.Arr(deck["cards"]) {
		s, ok := x.(string)
		if !ok {
			continue
		}
		id, err := core.SafeSeg(s)
		if err != nil {
			return d, err
		}
		tc, ok := tree.Cards[id].(map[string]any)
		if !ok {
			continue
		}
		cdir := filepath.Join(dir, "cards", id)
		cj, err := readObj(filepath.Join(cdir, "card.json"))
		if err != nil {
			return d, err
		}
		title := core.Str(tc, "title")
		if cj != nil {
			title = core.Str(cj, "title")
		}
		norm, hasScene, err := readScene(filepath.Join(cdir, "scene.json"), "cards/"+id+"/scene.json")
		if err != nil {
			return d, err
		}
		hash := ""
		if hasScene {
			hash = core.FNV64(norm)
		}
		titleChg := title != core.Str(tc, "title")
		sceneChg := hasScene && hash != core.Str(tc, "sceneHash")
		if !titleChg && !sceneChg {
			continue
		}
		name := core.DeckName(title, id)
		if !hasScene {
			core.Warning("skipping card without scene data: " + name)
			continue
		}
		tree.Cards[id] = map[string]any{"title": title, "sceneHash": hash}
		d.Cards = append(d.Cards, id)
		what := "title"
		if sceneChg && titleChg {
			what = "scene + title"
		} else if sceneChg {
			what = "scene"
		}
		d.Lines = append(d.Lines, "card "+name+" ("+what+")")
	}
	return d, nil
}

// KeepBaseScenes stores unedited scenes so diff has an old version to show.
func KeepBaseScenes(dir string, state map[string]any) error {
	for id, v := range core.Obj(state["cards"]) {
		want := core.Str(core.Obj(v), "sceneHash")
		if want == "" || exists(ObjPath(dir, want)) {
			continue
		}
		if _, err := core.SafeSeg(id); err != nil {
			return err
		}
		norm, ok, err := readScene(filepath.Join(dir, "cards", id, "scene.json"), "scene")
		if err == nil && ok && core.FNV64(norm) == want { // broken scenes are skipped
			if err := core.WriteFileText(ObjPath(dir, want), norm); err != nil {
				return err
			}
		}
	}
	return nil
}

func addEntry(dir string, hist []any, deckID string, entry map[string]any) (string, error) {
	dump, err := core.Dump(entry)
	if err != nil {
		return "", err
	}
	now := time.Now().Unix()
	h := core.FNV64(deckID + strconv.FormatInt(now, 10) + strconv.Itoa(len(hist)) + dump)
	entry["hash"], entry["time"], entry["author"] = h, now, core.Str(core.ReadConfig(), "username")
	return h, SaveHistory(dir, append(hist, entry))
}

func snapshotOf(t Tree) map[string]any {
	s := map[string]any{"cards": t.Cards}
	for k, v := range t.Deck {
		s[k] = v
	}
	return s
}

func storeVars(dir, hash string, vars any) error {
	dump, err := core.Dump(vars)
	if err != nil {
		return err
	}
	if hash == "" {
		hash = core.FNV64(dump)
	}
	return core.WriteFileText(ObjPath(dir, "v"+hash), dump)
}

func storeScene(dir, id, hash string) error {
	norm, ok, err := readScene(filepath.Join(dir, "cards", id, "scene.json"), "scene")
	if err != nil || !ok {
		return err
	}
	return core.WriteFileText(ObjPath(dir, hash), norm)
}

// RecordHistory adds an already pushed entry, e.g. after a clone.
func RecordHistory(dir, kind, message string, summary any) error {
	state, err1 := readObj(filepath.Join(dir, ".hal", "state.json"))
	deck, err2 := readObj(filepath.Join(dir, "deck.json"))
	if err := errors.Join(err1, err2); err != nil || state == nil || deck == nil {
		return err
	}
	tree := RemoteTree(state)
	for id, v := range tree.Cards {
		if h := core.Str(core.Obj(v), "sceneHash"); h != "" {
			if _, err := core.SafeSeg(id); err != nil {
				return err
			}
			if err := storeScene(dir, id, h); err != nil {
				return err
			}
		}
	}
	if vars, ok := deck["variables"].([]any); ok {
		if err := storeVars(dir, "", vars); err != nil {
			return err
		}
	}
	hist, err := ReadHistory(dir)
	if err != nil {
		return err
	}
	_, err = addEntry(dir, hist, core.Str(deck, "deckId"), map[string]any{
		"kind": kind, "message": message, "summary": summary, "snapshot": snapshotOf(tree)})
	return err
}

// CommitDeck records the working files as a local commit; false when there is
// nothing to record.
func CommitDeck(dir, message string) (bool, error) {
	deck, err := readObj(filepath.Join(dir, "deck.json"))
	if err != nil || deck == nil {
		return false, errors.New("deck.json is missing or broken")
	}
	state, err := readObj(filepath.Join(dir, ".hal", "state.json"))
	if err != nil {
		return false, err
	}
	hist, err := ReadHistory(dir)
	if err != nil {
		return false, err
	}
	tree := HeadTree(state, hist)
	d, err := DiffWorking(dir, deck, tree)
	if err != nil {
		return false, err
	}
	if d.Empty() {
		core.Say("nothing to commit, working deck clean")
		return false, nil
	}
	// Keep the committed contents: push sends these, not later edits.
	for _, id := range d.Cards {
		if err := storeScene(dir, id, core.Str(core.Obj(tree.Cards[id]), "sceneHash")); err != nil {
			return false, err
		}
	}
	if d.Vars {
		if err := storeVars(dir, core.Str(tree.Deck, "variablesHash"), deck["variables"]); err != nil {
			return false, err
		}
	}
	h, err := addEntry(dir, hist, core.Str(deck, "deckId"), map[string]any{
		"kind": "commit", "message": message, "summary": d.Lines, "pushed": false,
		"changed":  map[string]any{"deck": d.Deck, "vars": d.Vars, "cards": d.Cards},
		"snapshot": snapshotOf(tree)})
	if err != nil {
		return false, err
	}
	core.Say("[" + core.DeckName(core.Str(deck, "title"), core.Str(deck, "deckId")) + " " + core.ShortHash(h) + "] " + message)
	core.Say(" " + core.Plural(len(d.Lines), "file") + " changed")
	for _, l := range d.Lines {
		core.Say(" modified: " + l)
	}
	return true, nil
}

// EditDeck loads the deck being edited, or explains why it cannot.
func EditDeck() (string, map[string]any, bool, error) {
	dir, mem := EditDeckDir()
	if dir == "" {
		core.Fatal("not a hal deck (or any of the parent directories): .hal")
		return "", nil, false, nil
	}
	deck, err := readObj(filepath.Join(dir, "deck.json"))
	if err != nil || deck == nil {
		return "", nil, false, errors.New("deck.json is missing or broken")
	}
	core.OnDeckLine(core.Str(deck, "title"), core.Str(deck, "deckId"))
	if mem {
		core.Hint("using the last deck you opened: " + filepath.Base(dir))
	}
	return dir, deck, true, nil
}
