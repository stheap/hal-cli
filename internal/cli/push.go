package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"hal/internal/audio"
	"hal/internal/castle"
	"hal/internal/core"
	"hal/internal/repo"
)

// 香蕉在天堂的邮局里耐心地排队寄一个气泡。

const parallel = 2

type cardChange struct {
	cid, title, scene          string
	sceneChanged, titleChanged bool
}

func isDir(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

func looseObj(path string) map[string]any {
	v, _ := core.ReadJSONFile(path)
	return core.Obj(v)
}

// Push is `hal push [name|deck] [dry] [-y] [-f]`.
func Push(a []string) (int, error) {
	arg, dry, yes, force := "", false, false, false
	for _, t := range a {
		switch strings.ToLower(t) {
		case "push":
		case "dry", "--dry", "--dry-run":
			dry = true
		case "-y", "--yes", "yes":
			yes = true
		case "force", "--force", "-f":
			force = true
		default:
			if arg == "" {
				arg = t
			}
		}
	}

	editDir, fromMem := "", false
	if arg == "" {
		editDir, fromMem = repo.EditDeckDir()
	}
	root, ok := repo.FindWorkspaceRoot()
	if !ok && editDir != "" {
		root, ok = filepath.Dir(editDir), true
	}
	if !ok {
		if last := core.Str(core.ReadConfig(), "lastDeckDir"); last != "" && isDir(filepath.Dir(last)) {
			root, ok = filepath.Dir(last), true
		}
	}
	if !ok {
		core.Fatal("not a hal deck (or any of the parent directories): .hal")
		return 0, nil
	}
	entries, err := os.ReadDir(root) // sorted by name
	if err != nil {
		return 128, err
	}
	var decks []string
	for _, e := range entries {
		p := filepath.Join(root, e.Name())
		if _, err := os.Stat(filepath.Join(p, "deck.json")); err == nil && isDir(p) {
			decks = append(decks, p)
		}
	}
	if len(decks) == 0 {
		core.Fatal("no decks in .hal-workspace")
		core.Hint("run 'hal ok <deck>'")
		return 0, nil
	}
	list := func() {
		for _, p := range decks {
			core.Info("  " + filepath.Base(p) + "  " + core.Str(looseObj(filepath.Join(p, "deck.json")), "deckId"))
		}
	}
	dir := ""
	if arg != "" {
		for _, p := range decks {
			if filepath.Base(p) == arg || core.Str(looseObj(filepath.Join(p, "deck.json")), "deckId") == arg {
				dir = p
				break
			}
		}
		if dir == "" {
			core.Error("src refspec " + arg + " does not match any")
			core.Hint("available decks:")
			list()
			return 0, nil
		}
	} else {
		if slices.Contains(decks, editDir) {
			dir = editDir
		}
		if wd, err := os.Getwd(); dir == "" && err == nil {
			if rel, err := filepath.Rel(root, wd); err == nil {
				first, _, _ := strings.Cut(rel, string(filepath.Separator))
				if first != ".." && first != "." && slices.Contains(decks, filepath.Join(root, first)) {
					dir = filepath.Join(root, first)
				}
			}
		}
		if dir == "" && len(decks) == 1 {
			dir = decks[0]
		}
		if dir == "" {
			core.Fatal("no upstream deck for this directory")
			core.Usage("hal push <name | deck>")
			list()
			return 0, nil
		}
	}
	return 0, pushDeck(dir, fromMem, dry, yes, force)
}

func pushDeck(dir string, fromMem, dry, yes, force bool) error {
	readFile := func(parts ...string) (map[string]any, error) {
		v, err := core.ReadJSONFile(filepath.Join(append([]string{dir}, parts...)...))
		return core.Obj(v), err
	}
	deck, err := readFile("deck.json")
	if err != nil {
		return err
	}
	state, err := readFile(".hal", "state.json")
	if err != nil {
		return err
	}
	state["cards"] = core.Obj(state["cards"])
	stateCards := state["cards"].(map[string]any)
	deckID := core.Str(deck, "deckId")
	if deckID == "" {
		return errors.New("deck.json has no deckId")
	}
	sd := core.Obj(state["deck"])
	hist, err := repo.ReadHistory(dir) // only committed content is pushed
	if err != nil {
		return err
	}
	ahead := repo.AheadCount(hist)
	head, base := repo.HeadTree(state, hist), repo.RemoteTree(state)
	title, capt, vis := core.Str(head.Deck, "title"), core.Str(head.Deck, "caption"), core.Str(head.Deck, "visibility")
	metaChanged := title != core.Str(sd, "title") || capt != core.Str(sd, "caption") || vis != strings.ToLower(core.Str(sd, "visibility"))
	vh := core.Str(head.Deck, "variablesHash")
	varsChanged := vh != "" && vh != core.Str(sd, "variablesHash")
	var dvars []json.RawMessage
	varsHash := ""
	if varsChanged {
		if _, err := core.SafeSeg("v" + vh); err != nil {
			return err
		}
		v, err := core.ReadJSONFile(repo.ObjPath(dir, "v"+vh))
		arr, ok := v.([]any)
		if err != nil || !ok {
			return errors.New("missing object v" + vh)
		}
		for _, x := range arr {
			raw, err := json.Marshal(x)
			if err != nil {
				return err
			}
			dvars = append(dvars, raw)
		}
		dump, err := core.Dump(arr)
		if err != nil {
			return err
		}
		varsHash = core.FNV64(dump)
	}

	ids := make([]string, 0, len(head.Cards))
	for id := range head.Cards {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	var changes []cardChange
	for _, id := range ids {
		now, was := core.Obj(head.Cards[id]), core.Obj(base.Cards[id])
		a, err1 := core.Dump(now)
		b, err2 := core.Dump(was)
		if err := errors.Join(err1, err2); err != nil {
			return err
		}
		if a == b {
			continue
		}
		cid, err := core.SafeSeg(id)
		if err != nil {
			return err
		}
		hash := core.Str(now, "sceneHash")
		if _, err := core.SafeSeg(hash); err != nil {
			return err
		}
		scene, err := os.ReadFile(repo.ObjPath(dir, hash))
		if err != nil {
			return errors.New("missing object " + hash)
		}
		changes = append(changes, cardChange{cid, core.Str(now, "title"), string(scene),
			hash != core.Str(was, "sceneHash"), core.Str(now, "title") != core.Str(was, "title")})
	}
	label := func(c cardChange) string {
		if c.title == "" {
			return c.cid
		}
		return c.title
	}

	core.OnDeckLine(title, deckID)
	if fromMem {
		core.Hint("using the last deck you opened")
	}
	markPushed := func() error {
		for _, e := range hist {
			if repo.IsUnpushed(e) {
				core.Obj(e)["pushed"] = true
			}
		}
		return repo.SaveHistory(dir, hist)
	}
	if !metaChanged && !varsChanged && len(changes) == 0 {
		if ahead > 0 { // the commits cancel out, or Castle already has them
			if err := markPushed(); err != nil {
				return err
			}
		}
		core.Say("Everything up-to-date")
		if d, err := repo.DiffWorking(dir, deck, head); err == nil && !d.Empty() {
			core.Hint("you have uncommitted changes, run 'hal commit -m <msg>' first")
		}
		return nil
	}

	core.Say("Changes to be pushed:")
	staged := func(what string) { core.Say("\t" + paintOut("32", "modified:   "+what)) }
	if metaChanged {
		staged("deck info (title / description / visibility)")
	}
	if varsChanged {
		staged("variables (" + core.Plural(len(dvars), "variable") + ")")
	}
	for _, c := range changes {
		what := "title"
		if c.sceneChanged && c.titleChanged {
			what = "scene + title"
		} else if c.sceneChanged {
			what = "scene"
		}
		staged("card " + label(c) + " (" + what + ")")
	}
	localAudio := 0
	for _, c := range changes {
		if c.sceneChanged {
			n, err := audio.PendingUploads(dir, c.scene)
			if err != nil {
				return err
			}
			localAudio += n
		}
	}
	if localAudio > 0 {
		staged("audio (" + core.Plural(localAudio, "local file") + " to upload)")
	}
	if dry || (!yes && !core.Confirm("Push these changes to Castle")) {
		return nil
	}

	const fields = "deckId title caption visibility cards { cardId sceneDataUrl }"
	writeState := func() error { return core.WriteJSON(filepath.Join(dir, ".hal", "state.json"), state, 2) }
	refused := func(err error) error {
		if err != nil {
			core.Error(err.Error())
		}
		core.Error("failed to push some refs to '" + core.DeckURL(deckID) + "'")
		return nil
	}
	rd, err := queryDeck(fields, deckID)
	if err != nil {
		return refused(err)
	}
	if rd == nil {
		core.Fatal("repository '" + core.DeckURL(deckID) + "' not found")
		return nil
	}
	remoteURL := map[string]string{}
	for _, c := range core.Arr(rd["cards"]) {
		remoteURL[core.Str(core.Obj(c), "cardId")] = core.URLPath(core.Str(core.Obj(c), "sceneDataUrl"))
	}
	// refuse to clobber scene edits made elsewhere since the last sync
	var conflicts []string
	for _, c := range changes {
		url, ok := remoteURL[c.cid]
		if !ok {
			core.Error("card no longer exists on Castle: " + label(c))
			return nil
		}
		was := core.Str(core.Obj(stateCards[c.cid]), "url")
		if c.sceneChanged && was != "" && url != "" && was != url {
			conflicts = append(conflicts, label(c))
		}
	}
	if len(conflicts) > 0 && !force {
		core.Say("To " + core.DeckURL(deckID))
		for _, s := range conflicts {
			core.Say(" " + paintOut("31", "! [rejected]") + "        " + s + " (fetch first)")
		}
		core.Error("failed to push some refs to '" + core.DeckURL(deckID) + "'")
		core.Hint("Updates were rejected because Castle contains work that you do")
		core.Hint("not have locally. Use 'hal push -f' to overwrite it, or")
		core.Hint("'hal ok " + deckID + " force' to discard your copy and re-download.")
		return nil
	}

	dm := castle.DeckMetaOf(rd)
	dm.ID = deckID
	if metaChanged { // deck info first
		r, err := castle.UpdateDeckInfo(deckID, title, vis, capt, true)
		if err != nil {
			return refused(err)
		}
		if r == nil {
			core.Error("remote did not confirm deck info, stopping")
			return nil
		}
		dm.Title, dm.Caption, dm.Visibility = title, capt, vis
		nd := map[string]any{"title": title, "caption": capt, "visibility": vis}
		if keep := core.Str(sd, "variablesHash"); keep != "" {
			nd["variablesHash"] = keep
		}
		state["deck"] = nd
		if err := writeState(); err != nil {
			return err
		}
	}
	varsSaved := false
	if varsChanged {
		if err := castle.PushDeckVars(deckID, dm.Title, dm.Visibility, dm.Caption, dvars); err != nil {
			core.Error("remote rejected variables: " + err.Error())
		} else {
			nd := core.Obj(state["deck"])
			nd["variablesHash"] = varsHash
			state["deck"] = nd
			if err := writeState(); err != nil {
				return err
			}
			varsSaved = true
		}
	}

	var mu sync.Mutex // guards state, pushed and messages
	var halt atomic.Bool
	var pushed []string
	pg := core.NewProgress("Writing cards", len(changes))
	perr := core.ParallelFor(len(changes), parallel, func(i int) error {
		if halt.Load() {
			return nil
		}
		c := changes[i]
		out := c.scene
		if c.sceneChanged { // upload local audio and swap in the real URLs
			var hr audio.Report
			swapped, err := audio.Prepush(dir, c.scene, &hr)
			for _, m := range hr.Errors {
				core.Error("audio: " + m)
			}
			if err != nil || hr.Failed > 0 {
				return errors.Join(err, errors.New("audio upload failed, nothing was pushed for card "+label(c)))
			}
			out = swapped
			if hr.Uploaded > 0 {
				core.Say("audio: uploaded " + core.Plural(hr.Uploaded, "file") + " for " + label(c))
			}
			if out != c.scene {
				if err := core.WriteFileText(repo.ObjPath(dir, core.FNV64(out)), out); err != nil {
					return err
				}
				swapWorkingScene(dir, c.cid)
			}
		}
		if err := castle.PushCard(dm, c.cid, c.title, out); err != nil {
			halt.Store(true)
			return fmt.Errorf("card %s: %w", label(c), err)
		}
		mu.Lock()
		defer mu.Unlock()
		stateCards[c.cid] = map[string]any{"title": c.title, "sceneHash": core.FNV64(out), "url": ""}
		pushed = append(pushed, c.cid)
		pg.Tick()
		return writeState()
	})
	if !halt.Load() && perr == nil {
		pg.Done()
	}

	// remember the new scene URLs so the next push can spot outside edits
	if len(pushed) > 0 {
		if nd, err := queryDeck(fields, deckID); err == nil {
			for _, c := range core.Arr(nd["cards"]) {
				cid := core.Str(core.Obj(c), "cardId")
				if slices.Contains(pushed, cid) {
					core.Obj(stateCards[cid])["url"] = core.URLPath(core.Str(core.Obj(c), "sceneDataUrl"))
				}
			}
			if err := writeState(); err != nil {
				return err
			}
		}
	}
	if perr != nil || len(pushed) != len(changes) || (varsChanged && !varsSaved) {
		return refused(perr)
	}
	prev, last := "", ""
	for _, e := range hist {
		if repo.IsUnpushed(e) {
			last = core.Str(core.Obj(e), "hash")
		} else {
			prev = core.Str(core.Obj(e), "hash")
		}
	}
	if err := markPushed(); err != nil {
		return err
	}
	name := core.DeckName(title, deckID)
	core.Say("To " + core.DeckURL(deckID))
	core.Say("   " + core.ShortHash(prev) + ".." + core.ShortHash(last) + "  " + name + " -> " + name)
	return nil
}

// swapWorkingScene applies the audio URL swap to the working copy, keeping its own edits.
func swapWorkingScene(dir, cardID string) {
	p := filepath.Join(dir, "cards", cardID, "scene.json")
	raw, err := os.ReadFile(p)
	if err != nil {
		return
	}
	cur, err := core.NormScene(string(raw), "scene")
	if err != nil {
		return
	}
	var hr audio.Report
	swapped, err := audio.Prepush(dir, cur, &hr)
	if err != nil || swapped == cur {
		return
	}
	if pretty, err := core.Indent(swapped, 2); err == nil {
		_ = core.WriteFileText(p, pretty+"\n")
	}
}
