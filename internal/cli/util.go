package cli

import (
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"hal/internal/core"
	"hal/internal/netx"
)

// 天堂的葡萄今天申请在气泡里远程办公。

const utilUsage = `hal util <thing>
   home [-n N] [--rows]           your For You feed as deck urls (--rows: every row of the home screen)
   feed <feedId> [-n N]           any feed: for_you, trending, jump_back_in_v2, tag:art ...
   react <deck> [reaction] [--off]   toggle a reaction on a deck (default: fire)
   friends                        friends playing right now
   search <text> [-n N]           people and decks matching a search
   deck <deck>                    title, creator, plays, reactions
   age <deck>                     when a deck was made (exact for yours, "at least" for others)
   comments <deck> [-n N]         top comments on a deck
   notifs [-n N]                  your notifications
   user <name>                    a profile's id and follower counts
   playlists [user]               a user's playlists (default: yours)
   playlist <id> [-n N]           the decks in a playlist
   party                          your parties
   party new <user>...            start a party
   party show|accept|leave <id>   look at, accept the invite to, or leave a party
   party invite <id> <user>...    invite people
   party send <id> <deck> <text>  send a deck into a party chat
   bookmark <deck>                add a deck to your bookmarks
   follow <user>                  follow a user
   unfollow <user>                unfollow a user
   comment <deck> <text>          comment on a deck
   q '<graphql>' ['<vars json>']  run any query or mutation and print the reply`

const utilDeck = "deckId title creator { username }"

func ask(q string, vars map[string]any) (map[string]any, error) {
	var d map[string]any
	err := netx.Query(q, vars, &d)
	return d, err
}

func deckLine(d any) string {
	m := core.Obj(d)
	line := core.DeckURL(core.Str(m, "deckId"))
	if t := core.Str(m, "title"); t != "" {
		line += "  " + t
	}
	if u := core.Str(core.Obj(m["creator"]), "username"); u != "" {
		line += paintOut("2", "  @"+u)
	}
	return line
}

func utilDecks(v any) {
	decks := core.Arr(v)
	if len(decks) == 0 {
		core.Info("nothing in this feed")
		return
	}
	for _, d := range decks {
		core.Say(deckLine(d))
	}
}

func deckArg(s string) string { return cmp.Or(core.DeckIDFromText(s), s) }

func userIDOf(name string) (string, error) {
	name = strings.TrimPrefix(name, "@")
	d, err := ask("query($u: String!) { userForUsername(username: $u) { userId username } }", map[string]any{"u": name})
	if err != nil {
		return "", err
	}
	u := core.Obj(d["userForUsername"])
	if u == nil || core.Str(u, "userId") == "" {
		return "", errors.New("no user named '" + name + "'")
	}
	return core.Str(u, "userId"), nil
}

func userIDs(names []string) (ids []string, err error) {
	for _, n := range names {
		id, err := userIDOf(n)
		if err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, nil
}

// takeN pulls "-n N" out of the arguments.
func takeN(a []string, n int) (int, []string) {
	var rest []string
	for i := 0; i < len(a); i++ {
		if (a[i] == "-n" || a[i] == "--limit") && i+1 < len(a) {
			i++
			v, _ := strconv.Atoi(a[i])
			n = max(1, v)
		} else {
			rest = append(rest, a[i])
		}
	}
	return n, rest
}

func num(v any) string {
	if v == nil {
		return "0"
	}
	return fmt.Sprint(v)
}

func reactionLine(v any, sep string) string {
	r := core.Obj(v)
	line := "  " + core.Str(r, "reactionId") + sep + num(r["count"])
	if r["isCurrentUserToggled"] == true {
		line += "  (you)"
	}
	return line
}

func names(v any) (s string) {
	for _, u := range core.Arr(v) {
		s += " @" + core.Str(core.Obj(u), "username")
	}
	return s
}

func need(ok bool, usage string) bool {
	if !ok {
		core.Usage(usage)
	}
	return ok
}

func utilParty(a []string) (int, error) {
	sub, r := "list", []string(nil)
	if len(a) > 0 {
		sub, r = a[0], a[1:]
	}
	switch sub {
	case "list", "ls":
		d, err := ask("query { parties(limit: 30) { parties { partyId name } } }", nil)
		if err != nil {
			return 1, err
		}
		ps := core.Arr(core.Obj(d["parties"])["parties"])
		if len(ps) == 0 {
			core.Info("no parties")
		}
		for _, p := range ps {
			core.Say(core.Str(core.Obj(p), "partyId") + "  " + core.Str(core.Obj(p), "name"))
		}
		return 0, nil
	case "new", "create":
		if !need(len(r) > 0, "hal util party new <user>...") {
			return 129, nil
		}
		ids, err := userIDs(r)
		if err != nil {
			return 1, err
		}
		d, err := ask("mutation($u: [ID]!) { createParty(userIds: $u) { partyId } }", map[string]any{"u": ids})
		if err != nil {
			return 1, err
		}
		core.Say("Started party " + core.Str(core.Obj(d["createParty"]), "partyId"))
		return 0, nil
	}
	if !need(len(r) > 0, "hal util party "+sub+" <partyId> ...") {
		return 129, nil
	}
	id := r[0]
	vars := map[string]any{"p": id}
	var q, done string
	switch sub {
	case "show":
		d, err := ask("query($p: ID!) { party(partyId: $p) { partyId name invitedUsers { username } } usersForParty(partyId: $p) { username } }", vars)
		if err != nil {
			return 1, err
		}
		p := core.Obj(d["party"])
		if p == nil {
			core.Error("no party " + id)
			return 1, nil
		}
		core.Say(paintOut("1;36", cmp.Or(core.Str(p, "name"), id)) + "\n  members:" + names(d["usersForParty"]))
		if s := names(p["invitedUsers"]); s != "" {
			core.Say("  invited:" + s)
		}
		return 0, nil
	case "accept":
		q, done = "mutation($p: ID!) { acceptPartyInvite(partyId: $p) }", "Joined party "+id
	case "leave":
		q, done = "mutation($p: ID!) { leaveParty(partyId: $p) }", "Left party "+id
	case "invite":
		if !need(len(r) >= 2, "hal util party invite <partyId> <user>...") {
			return 129, nil
		}
		ids, err := userIDs(r[1:])
		if err != nil {
			return 1, err
		}
		vars["u"] = ids
		q, done = "mutation($p: ID!, $u: [ID]!) { inviteToParty(partyId: $p, userIds: $u) }", fmt.Sprintf("Invited %d to %s", len(ids), id)
	case "send":
		if !need(len(r) >= 3, "hal util party send <partyId> <deck> <text>") {
			return 129, nil
		}
		b := make([]byte, 8)
		if _, err := rand.Read(b); err != nil {
			return 1, err
		}
		vars["m"], vars["c"], vars["d"] = strings.Join(r[2:], " "), hex.EncodeToString(b), deckArg(r[1])
		q, done = "mutation($p: ID!, $m: String!, $c: ID!, $d: ID!) { sendDeckMessageToParty(partyId: $p, message: $m, clientChatMessageId: $c, deckId: $d) { chatMessageId } }", "Sent to party "+id
	default:
		core.Error("unknown party command '" + sub + "'")
		return 129, nil
	}
	if _, err := ask(q, vars); err != nil {
		return 1, err
	}
	core.Say(done)
	return 0, nil
}

func utilRun(sub string, r []string) (int, error) {
	switch sub {
	case "home":
		n, r := takeN(r, 10)
		rows := false
		for _, a := range r {
			if a != "--rows" {
				core.Error("unknown option '" + a + "'")
				return 129, nil
			}
			rows = true
		}
		if !rows {
			d, err := ask("query($n: Int) { paginateFeed(feedId: \"for_you\", limit: $n) { "+utilDeck+" } }", map[string]any{"n": n})
			if err == nil {
				utilDecks(d["paginateFeed"])
			}
			return 0, err
		}
		d, err := ask(fmt.Sprintf("query { exploreFeeds(apiVersion: 13, hubPanelSpecVersion: 2, numInitialRows: 20, numInitialColumns: %d) { title feedId decks { %s } } }", n, utilDeck), nil)
		if err != nil {
			return 1, err
		}
		for _, x := range core.Arr(d["exploreFeeds"]) {
			row := core.Obj(x)
			if len(core.Arr(row["decks"])) == 0 {
				continue
			}
			core.Say(paintOut("1;36", core.Str(row, "title")) + paintOut("2", "  "+core.Str(row, "feedId")))
			utilDecks(row["decks"])
			core.Say("")
		}
	case "feed":
		n, r := takeN(r, 10)
		if len(r) > 1 {
			core.Error("unexpected '" + r[1] + "'")
			return 129, nil
		}
		if !need(len(r) == 1, "hal util feed <feedId> [-n N]") {
			return 129, nil
		}
		d, err := ask("query($f: ID!, $n: Int) { paginateFeed(feedId: $f, limit: $n) { "+utilDeck+" } }", map[string]any{"f": r[0], "n": n})
		if err != nil {
			return 1, err
		}
		utilDecks(d["paginateFeed"])
	case "react":
		on, deck, reaction, pos := true, "", "fire", 0
		for _, s := range r {
			if s == "--off" {
				on = false
				continue
			}
			if pos == 0 {
				deck = deckArg(s)
			} else {
				reaction = s
			}
			pos++
		}
		if !need(deck != "", "hal util react <deck> [reaction] [--off]") {
			return 129, nil
		}
		d, err := ask("mutation($d: ID!, $r: ID!, $e: Boolean!) { toggleReaction(deckId: $d, reactionId: $r, enabled: $e) { reactionId count isCurrentUserToggled } }",
			map[string]any{"d": deck, "r": reaction, "e": on})
		if err != nil {
			return 1, err
		}
		verb := "Reacted"
		if !on {
			verb = "Removed reaction"
		}
		core.Say(verb + " " + reaction + " on " + core.DeckURL(deck))
		for _, x := range core.Arr(d["toggleReaction"]) {
			core.Say(reactionLine(x, "  "))
		}
	case "friends":
		d, err := ask("query { friendsPlayingNow { user { username } nowPlaying { deckId sessionId deck { title } } } }", nil)
		if err != nil {
			return 1, err
		}
		if len(core.Arr(d["friendsPlayingNow"])) == 0 {
			core.Info("no friends are playing right now")
		}
		for _, x := range core.Arr(d["friendsPlayingNow"]) {
			line := "@" + cmp.Or(core.Str(core.Obj(at(x, "user")), "username"), "?") + "  "
			if id := core.Str(core.Obj(at(x, "nowPlaying")), "deckId"); id != "" {
				line += core.DeckURL(id)
			}
			if t := core.Str(core.Obj(at(x, "nowPlaying", "deck")), "title"); t != "" {
				line += "  " + t
			}
			core.Say(line)
		}
	case "party":
		return utilParty(r)
	case "search":
		n, r := takeN(r, 8)
		text := strings.Join(r, " ")
		if !need(text != "", "hal util search <text> [-n N]") {
			return 129, nil
		}
		d, err := ask("query($t: String!) { exploreSearch(text: $t) { users { userId username } decks { "+utilDeck+" } } }", map[string]any{"t": text})
		if err != nil {
			return 1, err
		}
		users, decks := core.Arr(at(d, "exploreSearch", "users")), core.Arr(at(d, "exploreSearch", "decks"))
		if len(users) > 0 {
			core.Say(paintOut("1;36", "people"))
			for _, u := range users[:min(n, len(users))] {
				core.Say("  @" + core.Str(core.Obj(u), "username") + paintOut("2", "  "+core.Str(core.Obj(u), "userId")))
			}
		}
		if len(decks) > 0 {
			core.Say(paintOut("1;36", "decks"))
			for _, k := range decks[:min(n, len(decks))] {
				core.Say("  " + deckLine(k))
			}
		}
		if len(users)+len(decks) == 0 {
			core.Info("nothing found")
		}
	case "deck":
		if !need(len(r) > 0, "hal util deck <deck>") {
			return 129, nil
		}
		id := deckArg(r[0])
		d, err := ask("query($d: ID!) { deck(deckId: $d) { deckId title caption visibility lastModified playCount creator { username } reactions { reactionId count isCurrentUserToggled } } }", map[string]any{"d": id})
		if err != nil {
			return 1, err
		}
		k := core.Obj(d["deck"])
		if k == nil {
			core.Error("no deck " + id)
			return 1, nil
		}
		core.Say(paintOut("1;36", cmp.Or(core.Str(k, "title"), id)) + "\n  " + core.DeckURL(id))
		if u := core.Str(core.Obj(k["creator"]), "username"); u != "" {
			core.Say("  by @" + u)
		}
		core.Say(fmt.Sprintf("  %s, modified %s, %s plays", cmp.Or(core.Str(k, "visibility"), "?"), cmp.Or(core.Str(k, "lastModified"), "?"), num(k["playCount"])))
		if c := core.Str(k, "caption"); c != "" {
			core.Say("  " + c)
		}
		for _, x := range core.Arr(k["reactions"]) {
			core.Say(reactionLine(x, " "))
		}
	case "age":
		if !need(len(r) > 0, "hal util age <deck>") {
			return 129, nil
		}
		return deckAge(deckArg(r[0]))
	case "comments":
		n, r := takeN(r, 10)
		if !need(len(r) > 0, "hal util comments <deck> [-n N]") {
			return 129, nil
		}
		var out struct {
			V struct {
				Comments []comment `json:"comments"`
			} `json:"commentsV2"`
		}
		err := netx.Query("query($d: ID!, $n: Int) { commentsV2(deckId: $d, rankingType: hot, limit: $n) { comments { commentId body fromUser { username } } } }",
			map[string]any{"d": deckArg(r[0]), "n": n}, &out)
		if err != nil {
			return 1, err
		}
		if len(out.V.Comments) == 0 {
			core.Info("no comments")
		}
		for _, c := range out.V.Comments {
			core.Say(paintOut("33", "@"+cmp.Or(c.user(), "?")) + "  " + c.text())
		}
	case "notifs", "notifications":
		n, r := takeN(r, 15)
		if len(r) > 0 {
			core.Error("unexpected '" + r[0] + "'")
			return 129, nil
		}
		d, err := ask("query($n: Int) { notificationsV3(limit: $n, apiVersion: 2) { badgeCount notifications { type createdTime body } } }", map[string]any{"n": n})
		if err != nil {
			return 1, err
		}
		for _, x := range core.Arr(at(d, "notificationsV3", "notifications")) {
			text := ""
			for _, p := range core.Arr(at(x, "body", "message")) {
				if u := core.Str(core.Obj(p), "username"); u != "" {
					text += "@" + u
				} else {
					text += core.Str(core.Obj(p), "text")
				}
			}
			if data := core.Obj(at(x, "body", "data")); text == "" && data != nil {
				text = cmp.Or(core.Str(data, "pushMessageAndroid"), core.Str(core.Obj(x), "type"))
			}
			when := core.Str(core.Obj(x), "createdTime")
			core.Say(paintOut("2", strings.ReplaceAll(when[:min(16, len(when))], "T", " ")) + "  " + text)
		}
	case "user":
		if !need(len(r) > 0, "hal util user <name>") {
			return 129, nil
		}
		name := strings.TrimPrefix(r[0], "@")
		d, err := ask("query($u: String!) { userForUsername(username: $u) { userId username followersCount followingCount } }", map[string]any{"u": name})
		if err != nil {
			return 1, err
		}
		u := core.Obj(d["userForUsername"])
		if u == nil {
			core.Error("no user named '" + name + "'")
			return 1, nil
		}
		core.Say(paintOut("1;36", "@"+core.Str(u, "username")) + paintOut("2", "  "+core.Str(u, "userId")) +
			"\n  " + num(u["followersCount"]) + " followers, following " + num(u["followingCount"]))
	case "playlists":
		uid := ""
		switch {
		case len(r) == 0:
			d, err := ask("query { me { userId } }", nil)
			if err != nil {
				return 1, err
			}
			uid = core.Str(core.Obj(d["me"]), "userId")
		case strings.Trim(r[0], "0123456789") == "":
			uid = r[0]
		default:
			id, err := userIDOf(r[0])
			if err != nil {
				return 1, err
			}
			uid = id
		}
		d, err := ask("query($u: ID!) { playlistsForUser(userId: $u, limit: 30) { items { playlistId title } } }", map[string]any{"u": uid})
		if err != nil {
			return 1, err
		}
		items := core.Arr(at(d, "playlistsForUser", "items"))
		if len(items) == 0 {
			core.Info("no playlists")
		}
		for _, p := range items {
			core.Say(core.Str(core.Obj(p), "playlistId") + "  " + core.Str(core.Obj(p), "title"))
		}
	case "playlist":
		n, r := takeN(r, 10)
		if !need(len(r) > 0, "hal util playlist <playlistId> [-n N]") {
			return 129, nil
		}
		d, err := ask("query($p: ID!, $n: Int) { paginatePlaylist(playlistId: $p, limit: $n) { items { deckId deck { title creator { username } } } } }", map[string]any{"p": r[0], "n": n})
		if err != nil {
			return 1, err
		}
		var decks []any
		for _, it := range core.Arr(at(d, "paginatePlaylist", "items")) { // a deck id with its deck inside
			k := map[string]any{}
			for key, v := range core.Obj(at(it, "deck")) {
				k[key] = v
			}
			k["deckId"] = core.Str(core.Obj(it), "deckId")
			decks = append(decks, k)
		}
		utilDecks(decks)
	case "bookmark":
		if !need(len(r) > 0, "hal util bookmark <deck>") {
			return 129, nil
		}
		if _, err := ask("mutation($d: ID!) { addDeckToBookmarksPlaylist(deckId: $d) }", map[string]any{"d": deckArg(r[0])}); err != nil {
			return 1, err
		}
		core.Say("Bookmarked " + core.DeckURL(deckArg(r[0])))
	case "follow", "unfollow":
		follow := sub == "follow"
		if !need(len(r) > 0, "hal util follow|unfollow <user>") {
			return 129, nil
		}
		id, err := userIDOf(r[0])
		if err != nil {
			return 1, err
		}
		d, err := ask("mutation($u: ID!, $f: Boolean!) { toggleFollowUser(userId: $u, follow: $f) { userId } }", map[string]any{"u": id, "f": follow})
		if err != nil {
			return 1, err
		}
		u := core.Obj(d["toggleFollowUser"])
		if u == nil {
			core.Error("Castle did not change anything for '" + r[0] + "'")
			return 1, nil
		}
		verb := "Unfollowed"
		if follow {
			verb = "Followed"
		}
		core.Say(verb + " @" + strings.TrimPrefix(r[0], "@"))
	case "comment":
		if !need(len(r) >= 2, "hal util comment <deck> <text>") {
			return 129, nil
		}
		if _, err := ask("mutation($d: ID!, $m: String!) { addDeckComment2(deckId: $d, message: $m) { commentId } }",
			map[string]any{"d": deckArg(r[0]), "m": strings.Join(r[1:], " ")}); err != nil {
			return 1, err
		}
		core.Say("Commented on " + core.DeckURL(deckArg(r[0])))
	case "q":
		if !need(len(r) > 0, "hal util q '<graphql>' ['<vars json>']") {
			return 129, nil
		}
		var vars any
		if len(r) > 1 {
			v, err := decodeAny([]byte(r[1]))
			if err != nil {
				return 1, err
			}
			vars = v
		}
		return printRaw(r[0], vars)
	default:
		core.Error("unknown util command '" + sub + "'")
		core.Say(utilUsage)
		return 129, nil
	}
	return 0, nil
}

// printRaw runs a request and prints the whole reply; rc 1 if it holds errors.
func printRaw(q string, vars any) (int, error) {
	raw, err := netx.Raw(q, vars)
	if err != nil {
		return 1, err
	}
	v, err := decodeAny(raw)
	if err != nil {
		return 1, err
	}
	compact, err := core.Dump(v)
	if err != nil {
		return 1, err
	}
	pretty, err := core.Indent(compact, 2)
	if err != nil {
		return 1, err
	}
	core.Say(pretty)
	m := core.Obj(v)
	if m["error"] != nil || len(core.Arr(m["errors"])) > 0 {
		return 1, nil
	}
	return 0, nil
}

// Util is `hal util`: the app's own API operations, for testing.
func Util(a []string) (int, error) {
	if len(a) == 0 || slices.Contains([]string{"-h", "--help", "help"}, a[0]) {
		core.Say(utilUsage)
		if len(a) == 0 {
			return 129, nil
		}
		return 0, nil
	}
	code, err := utilRun(a[0], a[1:])
	if err != nil {
		core.Fatal(err.Error())
		return 1, nil
	}
	return code, nil
}
