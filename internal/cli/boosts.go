package cli

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"hal/internal/core"
	"hal/internal/netx"
)

// BoostFlag reports whether s asks `hal ls` for boosts.
func BoostFlag(s string) bool { return s == "-b" || s == "--boosts" }

// BoostList handles `hal ls -b [<deck>]`: who boosted a deck, or which of your decks have boosts.
func BoostList(args []string) (int, error) {
	ref := strings.TrimSpace(strings.Join(slices.DeleteFunc(slices.Clone(args), BoostFlag), " "))
	if ref == "" {
		return boostedDecks()
	}
	id := core.DeckIDFromText(ref)
	if id == "" { // part of the title of one of your decks
		decks, err := fetchDecks(1000000)
		if err != nil {
			return 1, err
		}
		switch hits := sweepMatch(decks, ref); {
		case len(hits) == 1:
			id = core.Str(hits[0], "deckId")
		case len(hits) > 1:
			d, ok := sweepPick(decks, ref)
			if !ok {
				return 1, nil
			}
			id = core.Str(d, "deckId")
		default:
			id = ref
		}
	}
	d, err := ask("query($d: ID!) { deck(deckId: $d) { title boostsCount } boostsForDeck(deckId: $d) { deckBoosts { boostsCount activeBoostsCount user { username } } } }", map[string]any{"d": id})
	if err != nil {
		return 1, err
	}
	k := core.Obj(d["deck"])
	if k == nil {
		core.Error("no deck " + id)
		return 1, nil
	}
	core.Say(paintOut("1;36", cmp.Or(clean(core.Str(k, "title")), id)) + "  " + num(k["boostsCount"]) + " boosts")
	for _, b := range core.Arr(core.Obj(d["boostsForDeck"])["deckBoosts"]) {
		m := core.Obj(b)
		core.Say(fmt.Sprintf("  %-28s %s (%s active)", "@"+clean(core.Str(core.Obj(m["user"]), "username")), num(m["boostsCount"]), num(m["activeBoostsCount"])))
	}
	return 0, nil
}

func boostedDecks() (int, error) {
	uid, err := myUserID()
	if err != nil {
		return 1, err
	}
	seen := map[string]bool{}
	var hits []deckMap
	before := ""
	for {
		arg := ""
		if before != "" {
			q, _ := json.Marshal(before)
			arg = ", lastModifiedBefore: " + string(q)
		}
		var r struct {
			Batch []deckMap `json:"decksForUser"`
		}
		err := netx.Query("query($u: ID!) { decksForUser(userId: $u, limit: 100, filter: recent_edited"+arg+") { deckId title lastModified boostsCount } }", map[string]any{"u": uid}, &r)
		if err != nil {
			return 1, err
		}
		fresh := 0
		for _, d := range r.Batch {
			if id := core.Str(d, "deckId"); !seen[id] {
				seen[id] = true
				fresh++
				if n, _ := d["boostsCount"].(json.Number); n != "" && n != "0" {
					hits = append(hits, d)
				} else if f, _ := d["boostsCount"].(float64); f > 0 {
					hits = append(hits, d)
				}
			}
		}
		if fresh == 0 || len(r.Batch) < 100 {
			break
		}
		before = core.Str(r.Batch[len(r.Batch)-1], "lastModified")
	}
	if len(hits) == 0 {
		core.Say("none of your decks have boosts")
		return 0, nil
	}
	for _, d := range hits {
		core.Say(fmt.Sprintf("%s  %4s  %s", core.Str(d, "deckId"), num(d["boostsCount"]), cmp.Or(clean(core.Str(d, "title")), "(no title)")))
	}
	return 0, nil
}
