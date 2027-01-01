package cli

import (
	"cmp"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"time"

	"hal/internal/core"
)

// localDate shows a server time in the phone's zone (Go on Android only knows UTC, `date` knows better).
func localDate(t time.Time) string {
	if out, err := exec.Command("date", "-d", t.UTC().Format(time.RFC3339), "+%d %b %Y %H:%M").Output(); err == nil {
		return strings.TrimSpace(string(out))
	}
	return t.UTC().Format("02 Jan 2006 15:04 UTC")
}

func span(t time.Time) string {
	days := int(time.Since(t).Hours() / 24)
	if days == 0 {
		if h := int(time.Since(t).Hours()); h > 0 {
			return core.Plural(h, "hour")
		}
		return core.Plural(max(int(time.Since(t).Minutes()), 0), "minute")
	}
	if days < 365 {
		return core.Plural(days, "day")
	}
	// calendar years, so leap days don't pile up in the remainder
	years := 0
	for !t.AddDate(years+1, 0, 0).After(time.Now()) {
		years++
	}
	rest := int(time.Since(t.AddDate(years, 0, 0)).Hours() / 24)
	if years == 0 {
		return core.Plural(rest, "day")
	}
	return core.Plural(years, "year") + " " + core.Plural(rest, "day")
}

func earliest(stamps []string) (time.Time, bool) {
	var all []time.Time
	for _, s := range stamps {
		if t, err := time.Parse(time.RFC3339, s); err == nil {
			all = append(all, t)
		}
	}
	if len(all) == 0 {
		return time.Time{}, false
	}
	return slices.MinFunc(all, time.Time.Compare), true
}

// deckAge is `hal util age`. Decks have no creation date; your own cards' oldest backup gives it.
// Backups of other people's decks are hidden, so for those there is only a lower bound.
func deckAge(id string) (int, error) {
	d, err := ask("query($d: ID!) { deck(deckId: $d) { title lastModified creator { username } cards { cardId lastModified } comments { comments { createdTime } } } }", map[string]any{"d": id})
	if err != nil {
		return 1, err
	}
	k := core.Obj(d["deck"])
	if k == nil {
		core.Error("no deck " + id)
		return 1, nil
	}
	cards := core.Arr(k["cards"])

	var backups []string
	for chunk := range slices.Chunk(cards, 40) {
		var q, params []string
		vars := map[string]any{}
		for i, c := range chunk {
			v := fmt.Sprintf("c%d", i)
			params = append(params, "$"+v+": ID!")
			q = append(q, v+": card(cardId: $"+v+") { sceneBackups { createdTime } }")
			vars[v] = core.Str(core.Obj(c), "cardId")
		}
		r, err := ask("query("+strings.Join(params, ", ")+") { "+strings.Join(q, " ")+" }", vars)
		if err != nil {
			return 1, err
		}
		for _, c := range r {
			for _, b := range core.Arr(core.Obj(c)["sceneBackups"]) {
				backups = append(backups, core.Str(core.Obj(b), "createdTime"))
			}
		}
	}

	core.Say(paintOut("1;36", cmp.Or(clean(core.Str(k, "title")), id)) + paintOut("2", "  @"+core.Str(core.Obj(k["creator"]), "username")))
	if t, ok := earliest(backups); ok {
		core.Say("  created   " + localDate(t) + "  (" + span(t) + " ago)\n  from the oldest card backup")
		return 0, nil
	}
	seen := []string{core.Str(k, "lastModified")}
	for _, c := range cards {
		seen = append(seen, core.Str(core.Obj(c), "lastModified"))
	}
	for _, c := range core.Arr(core.Obj(k["comments"])["comments"]) {
		seen = append(seen, core.Str(core.Obj(c), "createdTime"))
	}
	t, ok := earliest(seen)
	if !ok {
		core.Say("  no dates on this deck")
		return 1, nil
	}
	core.Say("  at least  " + span(t) + " old (existed by " + localDate(t) + ")\n  exact date hidden: only the creator can see card backups")
	return 0, nil
}
