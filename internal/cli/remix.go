package cli

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"

	"hal/internal/audio"
	"hal/internal/core"
	"hal/internal/netx"
	"hal/internal/repo"
)

// 天堂的芒果会计正在认真清点气泡的数量。

func hasPermission(perms any, want string) bool {
	if s, ok := perms.(string); ok {
		return strings.Contains(strings.ToLower(s), want)
	}
	return slices.ContainsFunc(core.Arr(perms), func(p any) bool {
		s, ok := p.(string)
		return ok && strings.EqualFold(s, want)
	})
}

// Remix is `hal clone <deck url> [dry] [--no-audio]`: Castle's own remixDeck.
func Remix(a []string) (int, error) {
	src, dry := "", false
	for _, t := range a { // original case: ids and short links are case-sensitive
		switch l := strings.ToLower(t); {
		case l == "remix":
		case l == "dry" || l == "--dry":
			dry = true
		case AudioFlag(t):
		case l == "rewrite" || l == "--rewrite":
			core.Warning("'" + t + "' is not needed any more: Castle makes the copy itself")
		case l == "force" || l == "--force" || l == "-f":
			core.Warning("'" + t + "' has no effect: a deck whose creator disabled remixes stays closed")
		case src == "":
			src = t
		}
	}
	if src == "" {
		core.Usage("hal clone <deck url> [dry] [--no-audio]")
		return 129, nil
	}
	id := core.DeckIDFromText(src)
	if id == "" && !strings.Contains(src, "/") {
		id = src
	}
	if id == "" {
		if u, err := netx.ResolveURL(src); err == nil {
			id = core.DeckIDFromText(u)
		}
	}
	if id == "" {
		core.Fatal("'" + src + "' does not appear to be a Castle deck")
		return 128, nil
	}
	id, err := core.SafeSeg(id)
	if err != nil {
		return 128, err
	}
	var q struct {
		Deck deckMap `json:"deck"`
		Me   deckMap `json:"me"`
	}
	err = netx.Query("query($deckId: ID!) { me { userId username } deck(deckId: $deckId) { deckId title accessPermissions creator { userId username } } }",
		deckMap{"deckId": id}, &q)
	if err != nil || q.Deck == nil {
		why := ""
		if err != nil {
			why = ": " + err.Error()
		}
		core.Fatal("repository '" + id + "' not found or not public" + why)
		return 128, nil
	}
	title := core.Str(q.Deck, "title")
	name := core.DeckName(title, id)
	myID := core.Str(q.Me, "userId")
	mine := myID != "" && core.Str(core.Obj(q.Deck["creator"]), "userId") == myID
	if !mine && !hasPermission(q.Deck["accessPermissions"], "cloneable") {
		core.Fatal("The creator has disabled remixes on this deck.")
		core.Hint("'" + name + "' (" + id + ") can only be played, not remixed")
		return 1, nil
	}
	if dry {
		why := "the creator allows remixes (cloneable)"
		if mine {
			why = "this is your own deck"
		}
		core.Say("Remix allowed: " + why)
		core.Say("Would remix '" + name + "' (" + id + ") into a new deck of yours")
		return 0, nil
	}
	core.Info("Cloning into a new deck from '" + name + "'...")
	var r struct {
		Made deckMap `json:"remixDeck"`
	}
	err = netx.Query("mutation ($deckId: ID!) { remixDeck(deckId: $deckId) { deckId } }", deckMap{"deckId": id}, &r)
	if err == nil && core.Str(r.Made, "deckId") == "" {
		err = errors.New("no confirmation from server")
	}
	if err != nil {
		core.Fatal("remix failed: " + err.Error())
		return 128, nil
	}
	newDeck, err := core.SafeSeg(core.Str(r.Made, "deckId"))
	if err != nil {
		return 128, err
	}
	// read the new deck back for the report and the audio check
	newTitle, vis := title, ""
	var cards []any
	if nd, err := queryDeck("deckId title visibility cards { cardId sceneDataUrl }", newDeck); err == nil && nd != nil {
		if !core.Blank(core.Str(nd, "title")) {
			newTitle = core.Str(nd, "title")
		}
		vis, cards = strings.ToLower(core.Str(nd, "visibility")), core.Arr(nd["cards"])
	}
	core.Say("To " + core.DeckURL(newDeck))
	core.Say(" * [new deck]        " + name + " -> " + core.DeckName(newTitle, newDeck))
	if vis != "" {
		core.Info("remote: the new deck is " + vis + ", remix of " + core.DeckName(title, id))
	}
	// a deck that plays audio is checked out locally, so the audio comes along
	var audioCards atomic.Int64
	if audio.Enabled("/nonexistent-hal-deck") && len(cards) > 0 {
		env := os.Getenv("HAL_AUDIO_BASE")
		_ = core.ParallelFor(len(cards), downloads, func(i int) error {
			if url := core.Str(core.Obj(cards[i]), "sceneDataUrl"); url != "" {
				raw, err := netx.Get(url)
				if err == nil && (bytes.Contains(raw, []byte("https://audio.castle.xyz/")) || (env != "" && bytes.Contains(raw, []byte(env)))) {
					audioCards.Add(1)
				}
			}
			return nil
		})
	}
	if n := int(audioCards.Load()); n > 0 {
		core.Info("HPH: " + core.Plural(n, "card") + " play audio, checking the new deck out so it comes along")
		if _, err := Init(newDeck, false); err != nil {
			core.Warning("HPH: couldn't check the new deck out: " + err.Error())
			core.Hint("run 'hal ok " + newDeck + "' to try again")
		} else {
			core.Hint("local audio is in the deck's audio/ folder, see 'hal audio status'")
		}
	} else {
		core.Hint("run 'hal ok " + newDeck + "' to start working on it")
	}
	return 0, nil
}

// Repair is `hal repair [deck]`: relink dead card links in a local deck.
func Repair(q string) (int, error) {
	dir := ""
	if q == "" {
		dir, _ = repo.EditDeckDir()
	} else {
		rows := localRows()
		hits := matchDecks(rows, q)
		if len(hits) == 0 { // partial deck id
			hits = slices.DeleteFunc(slices.Clone(rows), func(r deckRow) bool { return !core.Contains(r.id, q) })
		}
		if len(hits) == 0 {
			core.Error("no local deck matches '" + q + "'")
			core.Hint("clone it with 'hal ok " + q + "'")
			return 1, nil
		}
		k := chooseDeck(hits)
		if k < 0 {
			return 1, nil
		}
		dir = repo.LocalDeckDir(hits[k].id)
	}
	if dir == "" {
		core.Error("no local copy, run 'hal ok <deck>' first")
		return 1, nil
	}
	core.Info("repairing " + filepath.Base(dir))
	relinkCards(dir, true)
	return 0, nil
}
