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

type backupDir struct{ stamp, path string }

// backupsOf lists a deck's finished backups, newest first.
func backupsOf(root, deckID string) (out []backupDir) {
	paths, _ := filepath.Glob(filepath.Join(root, "*", "*"+archiveExt))
	for _, p := range paths {
		folder := filepath.Base(filepath.Dir(p))
		if folder == deckID || strings.HasSuffix(folder, "-"+deckID) {
			out = append(out, backupDir{strings.TrimSuffix(filepath.Base(p), archiveExt), p})
		}
	}
	slices.SortFunc(out, func(a, b backupDir) int { return strings.Compare(b.stamp, a.stamp) })
	return out
}

func copyFile(from, to string) error {
	b, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	return core.WriteFileText(to, string(b))
}

// Restore handles `hal restore <deck> [-y]`. It puts a backup into the local clone only:
// nothing is sent to Castle, so the changes can be reviewed with status/diff and then pushed.
func Restore(args []string) (int, error) {
	yes := false
	var words []string
	for _, a := range args {
		if a == "-y" || a == "--yes" {
			yes = true
		} else {
			words = append(words, a)
		}
	}
	q := strings.TrimSpace(strings.Join(words, " "))
	if q == "" {
		core.Usage("hal restore <deck> [-y]")
		return 129, nil
	}
	if id := core.DeckIDFromText(q); id != "" {
		q = id
	}
	var rows []deckRow
	dirs := map[string]string{}
	for _, p := range repo.AllLocalDecks() {
		d := looseObj(filepath.Join(p, "deck.json"))
		if id := core.Str(d, "deckId"); id != "" && dirs[id] == "" {
			dirs[id] = p
			rows = append(rows, deckRow{id, core.Str(d, "title"), repo.Nick("d", id)})
		}
	}
	hits := matchDecks(rows, q)
	if len(hits) == 0 || dirs[hits[0].id] == "" {
		core.Error("no local copy of '" + q + "'")
		core.Hint("open it once with 'hal cd <deck>', then restore")
		return 1, nil
	}
	k := chooseDeck(hits)
	if k < 0 {
		return 1, nil
	}
	id, dir := hits[k].id, dirs[hits[k].id]
	home, err := os.UserHomeDir()
	if err != nil {
		return 128, err
	}
	list := backupsOf(filepath.Join(home, "hal-backups"), id)
	if len(list) == 0 {
		core.Error("no backups of this deck (make one with 'hal backup')")
		return 1, nil
	}
	n := 0
	if yes { // -y takes the newest real backup, not the copy a restore saved
		n = max(0, slices.IndexFunc(list, func(b backupDir) bool { return !strings.HasSuffix(b.stamp, "-before-restore") }))
	} else if len(list) > 1 {
		for i, b := range list {
			core.Info(fmt.Sprintf("  %d) %s", i+1, b.stamp))
		}
		if n = core.AskNumber("Which backup", len(list)); n < 0 {
			return 1, nil
		}
	}
	from := list[n]
	scratch, err := os.MkdirTemp("", "hal-restore-*")
	if err != nil {
		return 128, err
	}
	defer os.RemoveAll(scratch)
	if err := unpack(from.path, scratch); err != nil {
		return 128, err
	}
	folder := filepath.Dir(from.path)
	from.path = scratch
	old, err := readObj(filepath.Join(from.path, "deck.json"))
	if err != nil {
		return 128, err
	}
	now, err := readObj(filepath.Join(dir, "deck.json"))
	if err != nil {
		return 128, err
	}
	if !yes && !core.Confirm("Replace your local copy with the backup from "+from.stamp+"?") {
		return 1, nil
	}
	// keep what is there now, so a restore can itself be restored
	safety := filepath.Join(folder, stamp()+"-before-restore"+archiveExt)
	if err := packDir(dir, safety); err != nil {
		return 128, fmt.Errorf("could not save the current copy, nothing changed: %w", err)
	}

	// Only cards that still exist are restored: a push cannot bring back a deleted card.
	restored, gone := 0, 0
	have := core.Arr(now["cards"])
	for _, x := range core.Arr(old["cards"]) {
		s, _ := x.(string)
		cid, err := core.SafeSeg(s)
		if err != nil {
			return 128, err
		}
		if !slices.Contains(have, x) {
			gone++
			continue
		}
		for _, f := range []string{"card.json", "scene.json"} {
			src := filepath.Join(from.path, "cards", cid, f)
			if !exists(src) {
				continue
			}
			if err := copyFile(src, filepath.Join(dir, "cards", cid, f)); err != nil {
				return 128, err
			}
		}
		restored++
	}
	// sounds the old scenes point at
	sounds, _ := filepath.Glob(filepath.Join(from.path, "audio", "*"))
	for _, s := range sounds {
		to := filepath.Join(dir, "audio", filepath.Base(s))
		if !exists(to) {
			if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
				return 128, err
			}
			if err := copyFile(s, to); err != nil {
				return 128, err
			}
		}
	}
	// and the registry entries for them
	if err := mergeSounds(from.path, dir); err != nil {
		return 128, err
	}
	// title, caption and variables; visibility and the card list stay as they are now
	for _, key := range []string{"title", "caption", "variables"} {
		if v, ok := old[key]; ok {
			now[key] = v
		}
	}
	if err := core.WriteJSON(filepath.Join(dir, "deck.json"), now, 2); err != nil {
		return 128, err
	}
	core.Say(fmt.Sprintf("Restored %s from %s.", core.Plural(restored, "card"), from.stamp))
	if gone > 0 {
		core.Warning(core.Plural(gone, "card") + " in the backup no longer exist in the deck and were skipped")
	}
	core.Say("Nothing was sent to Castle. Check with 'hal status', then 'hal push'.")
	return 0, nil
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// mergeSounds adds the backup's .hal/audio.json entries that the clone lacks.
func mergeSounds(from, to string) error {
	src, err := readObj(filepath.Join(from, ".hal", "audio.json"))
	if err != nil || src == nil {
		return err
	}
	dstPath := filepath.Join(to, ".hal", "audio.json")
	dst, err := readObj(dstPath)
	if err != nil {
		return err
	}
	if dst == nil {
		dst = map[string]any{}
	}
	files, _ := dst["files"].(map[string]any)
	if files == nil {
		files = map[string]any{}
	}
	for hash, v := range core.Obj(src["files"]) {
		if _, ok := files[hash]; !ok {
			files[hash] = v
		}
	}
	dst["files"] = files
	return core.WriteJSON(dstPath, dst, 2)
}
