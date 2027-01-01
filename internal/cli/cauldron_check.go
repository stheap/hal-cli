package cli

import (
	"fmt"
	"strings"

	"hal/internal/core"
	"hal/internal/netx"
	"hal/internal/repo"
)

// cauldronCardType is the card type Cauldron gives the cards it makes.
const cauldronCardType = "experimentalWeb"

// CauldronCheck is `hal cauldron <deck>`: say whether a deck was made with Cauldron.
// The deck can be a deck id, a deck link, a nickname you set, or part of the title of one of your own decks.
func CauldronCheck(ref string) (int, error) {
	ref = strings.TrimSpace(ref)
	id := core.DeckIDFromText(ref)
	if id == "" && strings.Contains(ref, "/") {
		if u, err := netx.ResolveURL(ref); err == nil {
			id = core.DeckIDFromText(u)
		}
		if id == "" {
			core.Fatal("not a deck link: " + ref)
			return 128, nil
		}
	}
	if id == "" {
		if decks, err := fetchDecks(1000000); err == nil {
			if hits := sweepMatch(decks, ref); len(hits) == 1 {
				id = core.Str(hits[0], "deckId")
			} else if len(hits) > 1 {
				d, ok := sweepPick(decks, ref)
				if !ok {
					return 1, nil
				}
				id = core.Str(d, "deckId")
			}
		}
	}
	if id == "" {
		id = repo.ResolveRef("d", ref)
	}
	if id == "" {
		id = ref
	}
	d, err := queryDeck("deckId title cards { cardId type }", id)
	if err != nil {
		core.Error(err.Error())
		return 1, nil
	}
	cards := core.Arr(d["cards"])
	made := 0
	for _, c := range cards {
		if core.Str(core.Obj(c), "type") == cauldronCardType {
			made++
		}
	}
	name := core.DeckName(core.Str(d, "title"), id)
	switch {
	case len(cards) == 0:
		core.Say(name + " (" + id + "): no cards, can't tell")
	case made == 0:
		core.Say(name + " (" + id + "): not a Cauldron deck")
	case made == len(cards):
		core.Say(name + " (" + id + "): Cauldron deck")
	default:
		core.Say(fmt.Sprintf("%s (%s): partly Cauldron (%d of %d cards)", name, id, made, len(cards)))
	}
	return 0, nil
}
