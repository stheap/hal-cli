package cli

import (
	"cmp"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"hal/internal/core"
)

const backupUsage = "hal backup <deck id|title|part of a title>   (alias: archive)"

// Backup handles `hal backup <deck>`: a fresh dated copy of one deck in ~/hal-backups.
// There is deliberately no way to back up every deck at once: that would flood Castle with requests.
func Backup(args []string) (int, error) {
	q := strings.TrimSpace(strings.Join(args, " "))
	if q == "" || strings.HasPrefix(q, "-") || strings.EqualFold(q, "all") || q == "*" {
		core.Usage(backupUsage)
		if q != "" {
			core.Hint("backup takes one deck at a time, to go easy on Castle's servers")
		}
		return 129, nil
	}
	q = cmp.Or(core.DeckIDFromText(q), q)
	rows, _ := knownDecks()
	hits := matchDecks(rows, q)
	if len(hits) == 0 {
		core.Error("pathspec '" + q + "' did not match any deck")
		hintSimilarDecks(rows, q)
		return 1, nil
	}
	k := chooseDeck(hits)
	if k < 0 {
		core.Info("Pick one deck: use its id or more of the title.")
		return 1, nil
	}
	id, err := core.SafeSeg(hits[k].id)
	if err != nil {
		return 128, err
	}
	d, err := queryDeck("deckId title caption visibility initialCard { cardId } cards { cardId title sceneDataUrl }", id)
	if err != nil {
		return 1, err
	}
	if d == nil {
		core.Error("Castle has no deck " + id)
		return 1, nil
	}
	title := core.Str(d, "title")
	named := title
	if core.Blank(named) {
		named = ""
	}
	name := core.DeckDirName(named, id)
	if !strings.Contains(name, id) {
		name += "-" + id
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return 128, err
	}
	dir := filepath.Join(home, "hal-backups", name, stamp())
	if _, err := os.Stat(dir + archiveExt); err == nil {
		core.Error("a backup from this second already exists: " + dir)
		return 1, nil
	}
	tmp := dir + ".part" // renamed only once complete, so there is never a half backup
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		return 128, err
	}
	defer os.RemoveAll(tmp)
	err = cloneInto(tmp, "Backing up '"+core.DeckName(title, id)+"'...", id, title,
		core.Str(d, "caption"), strings.ToLower(core.Str(d, "visibility")), d)
	if err == nil {
		err = packDir(tmp, dir+archiveExt)
	}
	if err != nil {
		return 1, err
	}
	if st, err := os.Stat(dir + archiveExt); err == nil {
		core.Say(fmt.Sprintf("Saved %s (%.1f MB)", dir+archiveExt, float64(st.Size())/1e6))
	}
	return 0, nil
}

// stamp is the local date and time. Go on Android only knows UTC, so ask the system first.
func stamp() string {
	if out, err := exec.Command("date", "+%Y-%m-%d_%H%M%S").Output(); err == nil {
		if s := strings.TrimSpace(string(out)); s != "" {
			return s
		}
	}
	return time.Now().Format("2006-01-02_150405")
}
