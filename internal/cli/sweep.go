package cli

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"hal/internal/core"
	"hal/internal/netx"
	"hal/internal/repo"
)

// 气泡邮局的香蕉邮差正在给云朵盖章。

const (
	sweepPage     = 50
	sweepMaxPages = 400
	sweepUsage    = "hal sweep comment <keywords>[, <username>] <deck> [-y] [--dry-run]"
)

type comment struct {
	ID      string  `json:"commentId"`
	Deleted bool    `json:"isDeleted"`
	Body    any     `json:"body"`
	From    deckMap `json:"fromUser"`
	Child   *struct {
		Comments []comment `json:"comments"`
	} `json:"childComments"`
	reply bool
}

func (c comment) user() string { return core.Str(c.From, "username") }

// text is the words of the body; mentions and images are left out.
func (c comment) text() string {
	if s, ok := c.Body.(string); ok {
		return s
	}
	t := ""
	for _, p := range core.Arr(core.Obj(c.Body)["message"]) {
		s, _ := core.Obj(p)["text"].(string)
		t += s
	}
	return t
}

type sweepReq struct {
	keywords      []string
	user, deckRef string
	yes, dry      bool
}

// sweepMatch: an id, a nickname or an exact title wins; otherwise part of a title, caption or nickname.
func sweepMatch(decks []deckMap, q string) []deckMap {
	var exact, partial []deckMap
	owner := repo.NickOwner("d", q)
	for _, d := range decks {
		id, title := core.Str(d, "deckId"), core.Str(d, "title")
		nick := repo.Nick("d", id)
		switch {
		case id == q || (owner != "" && id == owner):
			return []deckMap{d}
		case strings.EqualFold(title, q) || (nick != "" && strings.EqualFold(nick, q)):
			exact = append(exact, d)
		case core.Contains(title, q) || core.Contains(core.Str(d, "caption"), q) || (nick != "" && core.Contains(nick, q)):
			partial = append(partial, d)
		}
	}
	if len(exact) > 0 {
		return exact
	}
	return partial
}

func sweepPick(decks []deckMap, q string) (deckMap, bool) {
	hits := sweepMatch(decks, q)
	if len(hits) == 0 {
		core.Error("no deck of yours matches '" + q + "' (id, nickname, or part of a title or description)")
		return nil, false
	}
	if len(hits) == 1 {
		return hits[0], true
	}
	shown := min(len(hits), 30)
	for i, d := range hits[:shown] {
		id := core.Str(d, "deckId")
		nick, vis := repo.Nick("d", id), strings.ToLower(core.Str(d, "visibility"))
		if nick != "" {
			nick = " (" + core.Paint("1;36", nick, os.Stderr) + ")"
		}
		if vis == "" {
			vis = "private"
		}
		core.Info(fmt.Sprintf("  %d) %s%s  %s  [%s]", i+1, core.DeckName(core.Str(d, "title"), "(no title)"), nick, core.Paint("33", id, os.Stderr), vis))
	}
	if len(hits) > shown {
		core.Info(fmt.Sprintf("(%d more: make the search more specific)", len(hits)-shown))
	}
	k := core.AskNumber("Which deck", shown)
	if k < 0 {
		return nil, false
	}
	return hits[k], true
}

// parseSweep: keywords run up to the last argument ending in a comma (else just the first one);
// the rest is "[username] <deck>", tried as a whole deck name first.
func parseSweep(in []string, r *sweepReq, decks []deckMap) bool {
	var a []string
	for _, x := range in {
		switch strings.ToLower(x) {
		case "-y", "--yes":
			r.yes = true
		case "--dry-run", "--dry", "-n":
			r.dry = true
		default:
			a = append(a, x)
		}
	}
	if len(a) == 0 {
		return false
	}
	end := 1
	for i, x := range a {
		if strings.HasSuffix(x, ",") {
			end = i + 1
		}
	}
	for _, x := range a[:end] {
		for _, k := range strings.Split(x, ",") {
			if k = strings.TrimSpace(k); k != "" {
				r.keywords = append(r.keywords, strings.ToLower(k))
			}
		}
	}
	if len(r.keywords) == 0 {
		return false
	}
	rest := strings.TrimSpace(strings.Join(a[end:], " "))
	for strings.HasPrefix(rest, ",") {
		rest = strings.TrimSpace(rest[1:])
	}
	r.deckRef = rest
	if rest == "" || len(sweepMatch(decks, rest)) > 0 {
		return true
	}
	if w := strings.Fields(rest); len(w) >= 2 {
		u := strings.TrimSuffix(strings.TrimPrefix(w[0], "@"), ",")
		r.user, r.deckRef = strings.ToLower(u), core.AfterWords(rest, 1)
	}
	return true
}

// fetchComments reads top-level comments and the reply previews under them.
func fetchComments(deckID string) ([]comment, error) {
	const q = "query($d: ID!, $n: Int, $c: ID) { commentsV2(deckId: $d, rankingType: hot, lastCommentId: $c, limit: $n) {" +
		" comments { commentId body isDeleted fromUser { username }" +
		" childComments { count comments { commentId body isDeleted fromUser { username } } } } } }"
	var all []comment
	seen := map[string]bool{}
	add := func(c comment, reply bool) {
		if c.ID != "" && !c.Deleted && !seen[c.ID] {
			seen[c.ID], c.reply = true, reply
			all = append(all, c)
		}
	}
	cursor := ""
	for range sweepMaxPages {
		vars := map[string]any{"d": deckID, "n": sweepPage}
		if cursor != "" {
			vars["c"] = cursor
		}
		var out struct {
			V struct {
				Comments []comment `json:"comments"`
			} `json:"commentsV2"`
		}
		if err := netx.Query(q, vars, &out); err != nil {
			return nil, err
		}
		list := out.V.Comments
		for _, c := range list {
			add(c, false)
			if c.Child != nil {
				for _, r := range c.Child.Comments {
					add(r, true)
				}
			}
		}
		if len(list) < sweepPage {
			break
		}
		next := list[len(list)-1].ID
		if next == "" || next == cursor {
			break
		}
		cursor = next
	}
	return all, nil
}

// cutText cuts at limit bytes without splitting a UTF-8 character.
func cutText(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	cut := limit - 3
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "..."
}

// SweepComment is `hal sweep comment`: delete matching comments on one of your decks.
func SweepComment(args []string) (int, error) {
	decks, err := fetchDecks(1000000)
	if err != nil {
		return 128, err
	}
	var r sweepReq
	if !parseSweep(args, &r, decks) {
		core.Usage(sweepUsage)
		return 129, nil
	}
	var deck deckMap
	if r.deckRef == "" {
		dir, remembered := repo.EditDeckDir()
		if dir == "" {
			core.Error("not in a hal deck: give a deck id, nickname, or part of its title or description")
			core.Usage(sweepUsage)
			return 128, nil
		}
		id := core.Str(looseObj(dir+"/deck.json"), "deckId")
		if id == "" {
			return 128, errors.New("deck.json is missing or broken")
		}
		i := slices.IndexFunc(decks, func(d deckMap) bool { return core.Str(d, "deckId") == id })
		if i < 0 {
			core.Error("deck " + id + " is not one of your decks")
			return 1, nil
		}
		deck = decks[i]
		if remembered && !r.yes && !core.Confirm("Not inside a deck. Use the last one, "+id) {
			return 1, nil
		}
	} else {
		var ok bool
		if deck, ok = sweepPick(decks, r.deckRef); !ok {
			return 1, nil
		}
	}

	id := core.Str(deck, "deckId")
	name := core.DeckName(core.Str(deck, "title"), id)
	core.Info("Deck: " + name + " (" + id + ")")
	all, err := fetchComments(id)
	if err != nil {
		core.Error(err.Error())
		return 1, nil
	}
	var hits []comment
	for _, c := range all {
		if r.user != "" && strings.ToLower(c.user()) != r.user {
			continue
		}
		t := strings.ToLower(c.text())
		if slices.ContainsFunc(r.keywords, func(k string) bool { return strings.Contains(t, k) }) {
			hits = append(hits, c)
		}
	}
	what := "\"" + strings.Join(r.keywords, ", ") + "\""
	if r.user != "" {
		what += " by @" + r.user
	}
	if len(hits) == 0 {
		core.Say(fmt.Sprintf("No comments match %s on %s (%d checked).", what, name, len(all)))
		return 0, nil
	}
	core.Say(core.Plural(len(hits), "comment") + " match " + what + " on " + name + ":")
	for _, c := range hits {
		u, mark := c.user(), ""
		if u == "" {
			u = "?"
		}
		if c.reply {
			mark = paintOut("2", " (reply)")
		}
		core.Say("  " + paintOut("33", "@"+u) + mark + "  " + cutText(core.Flat(c.text()), 70))
	}
	if r.dry {
		core.Info("(dry run: nothing deleted)")
		return 0, nil
	}
	if !r.yes && !core.Confirm("Delete "+core.Plural(len(hits), "comment")+" on "+name) {
		return 1, nil
	}
	done, failed := 0, 0
	for _, c := range hits {
		err := netx.Query("mutation($c: ID!, $t: Boolean) { deleteComment(commentId: $c, deleteThread: $t) { totalBricksEarnedCents numOwned } }",
			map[string]any{"c": c.ID, "t": false}, nil)
		if err != nil {
			failed++
			core.Error(c.ID + ": " + err.Error())
		} else {
			done++
		}
		time.Sleep(150 * time.Millisecond) // be gentle with Castle
	}
	core.Say(fmt.Sprintf("Deleted %d of %d comments.", done, len(hits)))
	if failed > 0 {
		core.Warning(fmt.Sprintf("%d failed", failed))
		return 1, nil
	}
	return 0, nil
}
