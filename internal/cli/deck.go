package cli

import (
	"cmp"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"hal/internal/castle"
	"hal/internal/core"
	"hal/internal/netx"
	"hal/internal/repo"
)

// 天堂快递员把一杯害羞的豆浆送给了正在开会的菠萝。

type deckMap = map[string]any

const deckCacheTrust = 3600

func deckCachePath() string { return filepath.Join(core.ConfigDir(), "decks-cache.json") }

func paintOut(code, s string) string { return core.Paint(code, s, os.Stdout) }

func queryDeck(fields, id string) (deckMap, error) {
	var r struct {
		Deck deckMap `json:"deck"`
	}
	err := netx.Query("query($deckId: ID!) { deck(deckId: $deckId) { "+fields+" } }", deckMap{"deckId": id}, &r)
	return r.Deck, err
}

func myUserID() (string, error) {
	tag := core.FNV64(core.Token())
	c := core.ReadConfig()
	if id := core.Str(c, "meId"); id != "" && core.Str(c, "meTag") == tag {
		return id, nil
	}
	var r struct {
		Me deckMap `json:"me"`
	}
	if err := netx.Query("query { me { userId username } }", nil, &r); err != nil {
		return "", err
	}
	id := core.Str(r.Me, "userId")
	if id != "" {
		if err := errors.Join(core.SetConfigKey("meId", id), core.SetConfigKey("meTag", tag)); err != nil {
			return "", err
		}
	}
	return id, nil
}

// fetchDecks returns up to limit decks, newest first, reusing ~/.hal/decks-cache.json for older pages.
func fetchDecks(limit int) ([]deckMap, error) {
	uid, err := myUserID()
	if err != nil {
		return nil, err
	}
	return fetchDecksOf(uid, true, limit)
}

// fetchDecksOf lists a user's decks; only your own list is cached. Castle shows others' public decks only.
func fetchDecksOf(uid string, mine bool, limit int) ([]deckMap, error) {
	useCache := mine && limit > 100 && os.Getenv("HAL_NO_DECK_CACHE") == ""
	var cached struct {
		User  string    `json:"user"`
		Full  int64     `json:"full"`
		Decks []deckMap `json:"decks"`
	}
	known := map[string]string{}
	now := time.Now().Unix()
	if useCache {
		raw, err := os.ReadFile(deckCachePath())
		if err == nil && json.Unmarshal(raw, &cached) == nil && cached.User == uid {
			for _, d := range cached.Decks {
				known[core.Str(d, "deckId")] = core.Str(d, "lastModified")
			}
		} else {
			cached.Decks, cached.Full = nil, 0
		}
	}
	trust := len(cached.Decks) > 0 && now-cached.Full < deckCacheTrust

	out := []deckMap{}
	seen := map[string]bool{}
	add := func(d deckMap) bool {
		id := core.Str(d, "deckId")
		if seen[id] {
			return false
		}
		seen[id] = true
		out = append(out, d)
		return true
	}
	before, reachedEnd, fromCache := "", false, false
	for len(out) < limit {
		n := min(100, limit-len(out))
		vars := deckMap{"userId": uid, "limit": n}
		head, arg := "query($userId: ID!, $limit: Int", ""
		if before != "" {
			q, _ := json.Marshal(before)
			arg = ", lastModifiedBefore: " + string(q)
		}
		var r struct {
			Batch []deckMap `json:"decksForUser"`
		}
		err := netx.Query(head+") { decksForUser(userId: $userId, limit: $limit, filter: recent_edited"+arg+
			") { deckId title caption visibility lastModified cards { cardId } } }", vars, &r)
		if err != nil {
			return nil, err
		}
		if len(r.Batch) == 0 {
			reachedEnd = true
			break
		}
		fresh, same := 0, trust && len(r.Batch) == n
		for _, d := range r.Batch {
			id := core.Str(d, "deckId")
			if add(d) {
				fresh++
			}
			if m, ok := known[id]; !ok || m != core.Str(d, "lastModified") {
				same = false
			}
		}
		if same && fresh > 0 { // this page matches the cache: the older decks are cached too
			for _, d := range cached.Decks {
				add(d)
			}
			reachedEnd, fromCache = true, true
			break
		}
		before = core.Str(r.Batch[len(r.Batch)-1], "lastModified")
		if fresh == 0 || len(r.Batch) < n || before == "" {
			reachedEnd = true
			break
		}
	}
	if useCache && reachedEnd {
		full := now
		if fromCache {
			full = cached.Full
		}
		if raw, err := json.Marshal(deckMap{"user": uid, "full": full, "decks": out}); err == nil {
			_ = core.WriteFileText(deckCachePath(), string(raw)+"\n") // only a cache
		}
	}
	return out, nil
}

func visOf(d deckMap) string {
	return cmp.Or(strings.ToLower(core.Str(d, "visibility")), "private")
}

func printDecks(decks []deckMap) {
	for _, d := range decks {
		id, capt := core.Str(d, "deckId"), core.Flat(core.Str(d, "caption"))
		deco := paintOut("1;32", visOf(d))
		if nick := repo.Nick("d", id); nick != "" {
			deco += paintOut("33", ", ") + paintOut("1;36", nick)
		}
		core.Say(paintOut("33", id) + paintOut("33", " (") + deco + paintOut("33", ") ") +
			core.DeckName(core.Str(d, "title"), "(no title)") + "  [" + core.Plural(len(core.Arr(d["cards"])), "card") + "]")
		if !core.Blank(capt) {
			core.Say("    " + capt)
		}
	}
}

func applyVis(v []deckMap, o listOpts) []deckMap {
	if len(o.visFilter) > 0 {
		v = slices.DeleteFunc(v, func(d deckMap) bool { return !slices.Contains(o.visFilter, visOf(d)) })
	}
	if o.visSort {
		rank := map[string]int{"public": 0, "unlisted": 1, "private": 2}
		slices.SortStableFunc(v, func(a, b deckMap) int { return cmp.Compare(rank[visOf(a)], rank[visOf(b)]) })
	}
	return v
}

func sortDecks(v []deckMap, how string) {
	switch how {
	case "old":
		slices.Reverse(v)
	case "az":
		slices.SortStableFunc(v, func(a, b deckMap) int { return nameBefore(core.Str(a, "title"), core.Str(b, "title")) })
	}
}

func listDecks(o listOpts) (int, error) {
	size := o.size(5)
	limit := 1000000
	if o.sort == "new" && !o.all && !o.paged && len(o.visFilter) == 0 && !o.visSort {
		limit = size
	}
	var v []deckMap
	var err error
	if o.user == "" {
		v, err = fetchDecks(limit)
	} else {
		var u *profileUser
		if u, err = lookupUser(o.user); err == nil {
			if u == nil || u.UserID == "" {
				core.Error("no user '" + o.user + "'")
				return 1, nil
			}
			var me string
			if me, err = myUserID(); err == nil {
				v, err = fetchDecksOf(u.UserID, u.UserID == me, limit)
			}
			if err == nil && len(v) == 0 {
				core.Say("@" + clean(u.Username) + " has no decks you can see")
			}
		}
	}
	if err != nil {
		return 1, err
	}
	if len(v) == 0 {
		return 0, nil
	}
	sortDecks(v, o.sort)
	v = applyVis(v, o)
	printDecks(pageOf(v, o, size))
	pageFooter(len(v), o, size)
	return 0, nil
}

func hashtagsOf(s string) []string {
	var out []string
	word := func(c byte) bool {
		return c == '_' || c >= 0x80 || (c >= '0' && c <= '9') || (c|32 >= 'a' && c|32 <= 'z')
	}
	for i := 0; i < len(s); i++ {
		if s[i] != '#' {
			continue
		}
		j := i + 1
		for j < len(s) && word(s[j]) {
			j++
		}
		if j > i+1 {
			out = append(out, strings.ToLower(s[i+1:j]))
		}
		i = j - 1
	}
	return out
}

func findDecks(query string, o listOpts) (int, error) {
	q := strings.TrimSpace(query)
	if q == "" {
		core.Usage("hal find -d <pattern>")
		return 129, nil
	}
	decks, err := fetchDecks(1000000)
	if err != nil {
		return 128, err
	}
	lq, tag := strings.ToLower(q), ""
	if q[0] == '#' {
		tag = strings.ToLower(strings.TrimSpace(q[1:]))
	} else if t, ok := strings.CutPrefix(lq, "tag:"); ok {
		tag = strings.TrimSpace(t)
	}
	tag = strings.TrimPrefix(tag, "#")
	terms := strings.Fields(lq)
	type hit struct {
		rank int
		d    deckMap
	}
	var hits []hit
	for _, d := range decks {
		id := core.Str(d, "deckId")
		nick, title, capt := repo.Nick("d", id), core.Str(d, "title"), core.Str(d, "caption")
		rank := 9
		switch {
		case id == q || (nick != "" && strings.EqualFold(nick, q)):
			rank = 0
		case nick != "" && core.Contains(nick, q):
			rank = 1
		case strings.EqualFold(title, q):
			rank = 2
		case core.Contains(title, q):
			rank = 3
		case core.Contains(capt, q):
			rank = 4
		}
		if tag != "" {
			for _, t := range hashtagsOf(title + " " + capt) {
				if t == tag {
					rank = min(rank, 2)
				} else if strings.HasPrefix(t, tag) {
					rank = min(rank, 3)
				}
			}
		} else if rank == 9 && len(terms) > 1 {
			all := strings.ToLower(nick + " " + title + " " + capt)
			if !slices.ContainsFunc(terms, func(t string) bool { return !strings.Contains(all, t) }) {
				rank = 5
			}
		}
		if rank < 9 {
			hits = append(hits, hit{rank, d})
		}
	}
	slices.SortStableFunc(hits, func(a, b hit) int { return cmp.Compare(a.rank, b.rank) })
	var v []deckMap
	for _, h := range hits {
		v = append(v, h.d)
	}
	if o.sorted {
		slices.SortStableFunc(v, func(a, b deckMap) int {
			return strings.Compare(core.Str(b, "lastModified"), core.Str(a, "lastModified"))
		})
		sortDecks(v, o.sort)
	}
	v = applyVis(v, o)
	if len(v) == 0 {
		return 1, nil // like git grep
	}
	printDecks(pageOf(v, o, o.size(100)))
	pageFooter(len(v), o, o.size(100))
	return 0, nil
}

// List is `hal list|ls|find`. cards is called for the -c form (nil until card.go provides it).
func List(cmdName string, a []string) (int, error) {
	o := newListOpts()
	cards, chosen := false, false
	var words []string
	for i := 0; i < len(a); i++ {
		switch x := a[i]; {
		case (x == "-u" || x == "--user") && cmdName != "find":
			if i+1 >= len(a) || strings.TrimPrefix(a[i+1], "@") == "" {
				core.Usage("hal ls -d -u <username|user id>")
				return 129, nil
			}
			i++
			o.user = strings.TrimPrefix(a[i], "@")
		case x == "-c" || x == "--card":
			cards, chosen = true, true
		case x == "-d" || x == "--deck":
			cards, chosen = false, true
		case o.take(x, cmdName != "find"):
		default:
			words = append(words, x)
		}
	}
	if o.user != "" {
		if cards {
			core.Error("-u lists decks only: hal ls -d -u <user>")
			return 129, nil
		}
		chosen = true
	}
	if cmdName != "find" {
		if !chosen || len(words) > 0 {
			core.Usage("hal list (-d | -c) [-u <user>] [<count>] [-a] [-new|-old|-az] [-v|-v:<public|unlisted|private>] [-page:<n>]")
			return 129, nil
		}
		if cards {
			return listCards(o)
		}
		return listDecks(o)
	}
	if !chosen || len(words) == 0 {
		core.Usage("hal find (-d | -c) <pattern | #tag> [-new|-old|-az] [-v|-v:<public|unlisted|private>] [-page:<n>]")
		return 129, nil
	}
	if cards {
		return findCards(strings.Join(words, " "), o)
	}
	return findDecks(strings.Join(words, " "), o)
}

// DeckNew is `hal deck -n [title]`.
func DeckNew(preset string) (int, error) {
	title := strings.TrimSpace(preset)
	if title == "" {
		t, ok := core.Ask("Title", true)
		if !ok {
			return 1, nil
		}
		title = t
	}
	capt, ok := core.Ask("Description (optional)", false)
	if !ok {
		return 1, nil
	}
	nick := ""
	for {
		if nick, ok = core.Ask("Nickname (optional)", false); !ok {
			return 1, nil
		}
		if nick == "" || repo.NickOwner("d", nick) == "" {
			break
		}
		core.Error("nickname '" + nick + "' already exists")
	}
	if !core.Confirm("Create this deck") {
		return 1, nil
	}
	sample := ""
	if ds, err := fetchDecks(1); err == nil && len(ds) > 0 {
		sample = core.Str(ds[0], "deckId")
	}
	if sample == "" {
		return 128, errors.New("need one existing deck to copy the id format from")
	}
	deckID, err := core.NewDeckID(len(sample), sample)
	if err != nil {
		return 128, err
	}
	cardID, err := core.NewDeckID(len(sample), sample)
	if err != nil {
		return 128, err
	}
	deck := deckMap{"deckId": deckID, "title": title, "visibility": "private"}
	if capt != "" {
		deck["caption"] = capt
	}
	var r struct {
		Saved struct {
			Deck deckMap `json:"deck"`
		} `json:"updateCardAndDeckV2"`
	}
	err = netx.Query("mutation($deck: DeckInput!, $card: CardInput!) { updateCardAndDeckV2(deck: $deck, card: $card) { deck { deckId title visibility caption } } }",
		deckMap{"deck": deck, "card": deckMap{"cardId": cardID, "title": title, "blocks": []any{}}}, &r)
	if err != nil {
		return 128, err
	}
	if r.Saved.Deck == nil {
		core.Error("remote did not confirm the new deck")
		core.Hint("check with 'hal list -d'")
		return 128, nil
	}
	id := core.Str(r.Saved.Deck, "deckId")
	if nick != "" {
		if err := repo.SetNick("d", id, nick); err != nil {
			return 128, err
		}
	}
	core.Say("Initialized empty deck '" + core.Str(r.Saved.Deck, "title") + "' in " + core.DeckURL(id))
	core.Hint("run 'hal ok " + cmp.Or(nick, id) + "' to start editing it")
	return 0, nil
}

// DeleteDeck is `hal rm -d <deck> [-y]`.
func DeleteDeck(ref string, yes bool) (int, error) {
	id := repo.ResolveRef("d", ref)
	if id == "" {
		core.Usage("hal rm -d <deck> [-y]")
		return 0, nil
	}
	d, err := queryDeck("deckId title caption visibility cards { cardId }", id)
	if err != nil {
		return 128, err
	}
	if d == nil {
		core.Fatal("deck '" + id + "' not found")
		return 0, nil
	}
	name := core.DeckName(core.Str(d, "title"), id)
	if !yes && !core.Confirm("Delete deck '"+name+"' ("+core.Plural(len(core.Arr(d["cards"])), "card")+"). This cannot be undone") {
		return 0, nil
	}
	var r struct {
		OK any `json:"deleteDeck"`
	}
	if err := netx.Query("mutation DeleteDeck($deckId: ID!) { deleteDeck(deckId: $deckId) }", deckMap{"deckId": id}, &r); err != nil {
		core.Error(err.Error())
		return 0, nil
	}
	if r.OK == nil || r.OK == false {
		core.Warning("no confirmation from server")
		core.Hint("check with 'hal list -d'")
		return 0, nil
	}
	_ = os.Remove(deckCachePath())
	if err := repo.SetNick("d", id, ""); err != nil {
		return 128, err
	}
	core.Say("Deleted deck " + name + " (was " + id + ").")
	return 0, nil
}

func cfgKey(raw string) string {
	k := strings.ToLower(raw)
	switch k {
	case "t", "title":
		return "title"
	case "d", "desc", "description":
		return "description"
	case "v", "vis", "visibility":
		return "visibility"
	case "n", "nick", "nickname":
		return "nickname"
	case "thumb", "thumbnail":
		return "thumb"
	case "thumb.fit", "thumb.bg", "thumb.gravity", "thumb.crop", "thumb.size", "thumb.card", "thumb.raw", "thumb.out", "thumb.dry":
		return k
	}
	return ""
}

// Config is `hal config -d <deck> [key value]...`.
func Config(a []string) (int, error) {
	const synopsis = "hal config -d <deck> [(t|d|v|n|thumb) <value>]... [thumb.fit|bg|gravity|crop|size|card|raw|out|dry <value>]..."
	i, ref := 0, ""
	if len(a) > 0 && (a[0] == "-d" || a[0] == "--deck") {
		if len(a) < 2 {
			core.Usage(synopsis)
			return 129, nil
		}
		ref, i = a[1], 2
	}
	id := repo.ResolveRef("d", ref)
	if id == "" { // no -d: the working deck
		if dir, _ := repo.EditDeckDir(); dir != "" {
			if v, err := core.ReadJSONFile(filepath.Join(dir, "deck.json")); err == nil {
				id = core.Str(core.Obj(v), "deckId")
			}
		}
	}
	type kv struct{ k, v string }
	var sets []kv
	ts := newThumbSettings()
	haveImage, thumbOpt, yes := false, false, false
	take := func(k, v string) bool {
		if !strings.HasPrefix(k, "thumb") {
			sets = append(sets, kv{k, v})
			return true
		}
		if bad := ts.apply(k, v); bad != "" {
			core.Error(bad)
			return false
		}
		if k == "thumb" {
			haveImage = true
		} else {
			thumbOpt = true
		}
		return true
	}
	for i < len(a) {
		t := a[i]
		if t == "-y" || t == "--yes" {
			yes = true
			i++
			continue
		}
		if k, v, ok := strings.Cut(t, "="); ok && cfgKey(k) != "" {
			if !take(cfgKey(k), v) {
				return 129, nil
			}
			i++
		} else if cfgKey(t) != "" {
			if i+1 >= len(a) {
				core.Error("missing value for '" + t + "'")
				return 129, nil
			}
			if !take(cfgKey(t), a[i+1]) {
				return 129, nil
			}
			i += 2
		} else {
			core.Error("key does not exist: " + t)
			core.Hint("keys: t/title, d/description, v/visibility, n/nickname, thumb <image> (+ thumb.fit|bg|gravity|crop|size|card|raw|out|dry)")
			return 1, nil
		}
	}
	if thumbOpt && !haveImage {
		core.Error("thumb.* options need an image")
		core.Hint("hal config -d <deck> thumb <image> thumb.fit cover")
		return 129, nil
	}
	if haveImage {
		if bad := ts.check(); bad != "" {
			core.Error(bad)
			return 1, nil
		}
		if ts.dry {
			if len(sets) > 0 {
				core.Warning("thumb.dry is set: the other keys were not changed")
			}
			return setThumbnail(id, ts)
		}
	}
	if id == "" {
		core.Usage(synopsis)
		return 129, nil
	}
	d, err := queryDeck("deckId title caption visibility initialCard { backgroundImage { fileId width height } } cards { cardId }", id)
	if err != nil {
		return 128, err
	}
	if d == nil {
		core.Fatal("repository '" + id + "' not found")
		return 128, nil
	}
	title, capt, vis, nick := core.Str(d, "title"), core.Str(d, "caption"), visOf(d), repo.Nick("d", id)
	if len(sets) == 0 && !haveImage { // like 'git config --list'
		core.Say("deck.title=" + title)
		core.Say("deck.description=" + core.Flat(capt))
		core.Say("deck.visibility=" + vis)
		core.Say("deck.nickname=" + nick)
		core.Say("deck.thumbnail=" + thumbnailInfo(d))
		return 0, nil
	}
	newTitle, newCap, newVis, newNick, capSet := title, capt, vis, nick, false
	for _, s := range sets {
		v := strings.TrimSpace(s.v)
		switch s.k {
		case "title":
			if v == "" {
				core.Error("title cannot be empty")
				return 1, nil
			}
			newTitle = v
		case "description":
			if v == "-" {
				v = ""
			}
			newCap, capSet = v, true
		case "visibility":
			switch strings.ToLower(v) {
			case "0", "private":
				newVis = "private"
			case "1", "unlisted":
				newVis = "unlisted"
			case "2", "public":
				newVis = "public"
			default:
				core.Error("visibility must be 0 (private), 1 (unlisted) or 2 (public)")
				return 1, nil
			}
		default:
			if v == "-" {
				v = ""
			}
			if v != "" {
				if owner := repo.NickOwner("d", v); owner != "" && owner != id {
					core.Error("nickname '" + v + "' already exists")
					return 1, nil
				}
			}
			newNick = v
		}
	}
	if newVis == "public" && vis != "public" && !yes && !core.Confirm("Make this deck public") {
		return 1, nil
	}
	if newTitle != title || newCap != capt || newVis != vis {
		r, err := castle.UpdateDeckInfo(id, newTitle, newVis, newCap, capSet || newCap != "")
		if err != nil {
			return 128, err
		}
		if r == nil {
			core.Error("remote did not confirm the change")
			return 1, nil
		}
		repo.AutoSyncDeck(id)
	}
	if newNick != nick {
		if err := repo.SetNick("d", id, newNick); err != nil {
			return 128, err
		}
	}
	if haveImage {
		return setThumbnail(id, ts)
	}
	return 0, nil
}
