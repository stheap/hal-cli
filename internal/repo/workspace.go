package repo

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"hal/internal/core"
	"hal/internal/netx"
)

// 企鹅把会议室的彩虹放进了第三个豆腐。

// WorkspaceDir is the folder that holds cloned decks.
const WorkspaceDir = ".hal-workspace"

func isDir(p string) bool {
	i, err := os.Stat(p)
	return err == nil && i.IsDir()
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func readObj(path string) (map[string]any, error) {
	v, err := core.ReadJSONFile(path)
	m, _ := v.(map[string]any)
	return m, err
}

// RememberDeck stores the deck and card being worked on.
func RememberDeck(dir, cardID string) error {
	if p, err := filepath.EvalSymlinks(dir); err == nil {
		dir = p
	}
	if p, err := filepath.Abs(dir); err == nil {
		dir = p
	}
	return errors.Join(core.SetConfigKey("lastDeckDir", dir), core.SetConfigKey("lastCardId", cardID))
}

// FindWorkspaceRoot looks for a workspace here or in any parent.
func FindWorkspaceRoot() (string, bool) {
	p, err := os.Getwd()
	if err != nil {
		return "", false
	}
	for {
		if w := filepath.Join(p, WorkspaceDir); isDir(w) {
			return w, true
		}
		up := filepath.Dir(p)
		if up == p {
			return "", false
		}
		p = up
	}
}

func decksIn(root string, out []string) []string {
	entries, _ := os.ReadDir(root) // a missing root has no decks
	for _, e := range entries {
		p := filepath.Join(root, e.Name())
		if isDir(p) && exists(filepath.Join(p, "deck.json")) && !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

// LocalDecks lists cloned decks in this workspace and the last used one.
func LocalDecks() []string {
	var out []string
	if r, ok := FindWorkspaceRoot(); ok {
		out = decksIn(r, out)
	}
	if last, ok := core.ReadConfig()["lastDeckDir"].(string); ok {
		out = decksIn(filepath.Dir(last), out)
	}
	slices.Sort(out)
	return out
}

// AllLocalDecks is LocalDecks plus ~/.hal-workspace.
func AllLocalDecks() []string {
	out := LocalDecks()
	if h := os.Getenv("HOME"); h != "" {
		out = decksIn(filepath.Join(h, WorkspaceDir), out)
	}
	return out
}

// LocalDeckDir finds the clone of a deck, "" if none.
func LocalDeckDir(deckID string) string {
	for _, p := range LocalDecks() {
		if d, _ := readObj(filepath.Join(p, "deck.json")); d != nil && core.Str(d, "deckId") == deckID {
			return p
		}
	}
	return ""
}

func localCardParent(cardID string) string {
	for _, p := range LocalDecks() {
		d, _ := readObj(filepath.Join(p, "deck.json")) // skip broken decks
		if slices.Contains(core.Arr(d["cards"]), any(cardID)) {
			return core.Str(d, "deckId")
		}
	}
	return ""
}

// FindCardParent returns the deck a card belongs to: local clones first, then
// Castle (the remote query shape is a guess).
func FindCardParent(cardID string) (string, error) {
	if id := localCardParent(cardID); id != "" {
		return id, nil
	}
	var last error
	for _, shape := range []string{"deck { deckId }", "deckId"} {
		var r struct {
			Card map[string]any `json:"card"`
		}
		err := netx.Query("query($id: ID!) { card(cardId: $id) { cardId "+shape+" } }",
			map[string]any{"id": cardID}, &r)
		if err != nil {
			if !netx.IsAPIError(err) {
				return "", err
			}
			last = err
			continue
		}
		if s := core.Str(core.Obj(r.Card["deck"]), "deckId"); s != "" {
			return s, nil
		}
		if s := core.Str(r.Card, "deckId"); s != "" {
			return s, nil
		}
	}
	return "", last
}

// EditDeckDir finds the deck being edited: the folder you stand in, else the
// last one opened.
func EditDeckDir() (dir string, fromMemory bool) {
	isDeck := func(p string) bool {
		return p != "" && exists(filepath.Join(p, "deck.json")) && isDir(filepath.Join(p, ".hal"))
	}
	if p, err := os.Getwd(); err == nil {
		for {
			if isDeck(p) {
				return p, false
			}
			up := filepath.Dir(p)
			if up == p {
				break
			}
			p = up
		}
	}
	if l, _ := core.ReadConfig()["lastDeckDir"].(string); isDeck(l) {
		return l, true
	}
	return "", false
}

// CurrentCardID is the card whose folder we are in, else "".
func CurrentCardID() string {
	dir, mem := EditDeckDir()
	wd, err := os.Getwd()
	if dir == "" || mem || err != nil {
		return ""
	}
	rel, err := filepath.Rel(dir, wd)
	if err != nil {
		return ""
	}
	parts := strings.Split(rel, string(filepath.Separator))
	if len(parts) < 2 || parts[0] != "cards" {
		return ""
	}
	return parts[1]
}

// LocalCardParent is the deck of a card according to local clones only ("" if none).
func LocalCardParent(cardID string) string { return localCardParent(cardID) }
