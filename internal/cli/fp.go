package cli

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"

	"hal/internal/castle"
	"hal/internal/core"
	"hal/internal/netx"
	"hal/internal/repo"
)

// 天堂的珍珠今天拒绝参加香蕉的周末会议。

// hal fp: how much of one deck is in another, part by part. Everything is cut into
// "path=value" tokens; similarity is the share of tokens two bags have in common.
// It measures how alike the data is, not how the games play.

const (
	fpLogic = iota
	fpArt
	fpPos
	fpColor
	fpVar
	fpTitle
	fpID
	fpCats
)

var fpNames = [fpCats]string{"logic", "art", "pos", "color", "var", "title", "id"}

type bag []string

// same is 0..1, or -1 when neither side has anything to compare. Both bags are sorted.
func same(a, b bag) float64 {
	if len(a) == 0 && len(b) == 0 {
		return -1
	}
	i, j, n := 0, 0, 0
	for i < len(a) && j < len(b) {
		switch c := strings.Compare(a[i], b[j]); {
		case c < 0:
			i++
		case c > 0:
			j++
		default:
			n, i, j = n+1, i+1, j+1
		}
	}
	return 2 * float64(n) / float64(len(a)+len(b))
}

type blueprint struct {
	title    string
	part     [fpCats]bag
	rules    []any
	code     []string // web decks: the code, piece by piece
	settings []string // behaviors other than rules, one "Behavior.name = value" each
}

type fpDeck struct {
	title    string
	bps      map[string]*blueprint
	all      [fpCats]bag
	vars     map[string]string // name -> starting value and lifetime
	varNames map[string]string // id -> name
}

type fpSource struct {
	ref, id string
	cards   []any
	scenes  []any
}

func fpValue(v any) string {
	if n, ok := v.(json.Number); ok {
		f, _ := n.Float64()
		return fmt.Sprintf("%.3f", f)
	}
	s, _ := core.Dump(v)
	return s
}

func decodeAny(raw []byte) (v any, err error) {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	err = d.Decode(&v)
	return v, err
}

func settingsOf(v any, path string, out *[]string) {
	if m, ok := v.(map[string]any); ok && len(m) > 0 {
		for _, k := range slices.Sorted(maps.Keys(m)) {
			if k != "undoRedoCount" && !(k == "disabled" && m[k] == false) {
				settingsOf(m[k], path+"."+k, out)
			}
		}
		return
	}
	*out = append(*out, path+" = "+fpValue(v))
}

func looksLikeID(s string) bool {
	if len(s) == 36 && s[8] == '-' && s[13] == '-' && s[18] == '-' && s[23] == '-' {
		return true
	}
	return len(s) > 36 && strings.Contains(s, ":") && !strings.Contains(s, " ")
}

// walk flattens v; anything named like a color goes to colors. Array positions are ignored.
func walk(v any, path string, out, colors *bag, ids map[string]bool) {
	switch x := v.(type) {
	case map[string]any:
		for _, k := range slices.Sorted(maps.Keys(x)) {
			if k == "undoRedoCount" || k == "hash" || (k == "disabled" && x[k] == false) {
				continue
			}
			if colors != nil && strings.Contains(strings.ToLower(k), "color") {
				walk(x[k], path+"."+k, colors, nil, ids)
			} else {
				walk(x[k], path+"."+k, out, colors, ids)
			}
		}
	case []any:
		for _, e := range x {
			walk(e, path, out, colors, ids)
		}
	case string:
		if looksLikeID(x) || ids[x] {
			x = "<id>" // a remix may renumber these
		}
		*out = append(*out, path+"="+x)
	default:
		*out = append(*out, path+"="+fpValue(v))
	}
}

// at walks nested objects.
func at(v any, keys ...string) any {
	for _, k := range keys {
		v = core.Obj(v)[k]
	}
	return v
}

func fpFind(ref string) (*fpDeck, *fpSource, bool, error) {
	id := core.DeckIDFromText(ref)
	if id == "" && strings.Contains(ref, "/") {
		u, err := netx.ResolveURL(strings.TrimSpace(ref))
		if err == nil {
			id = core.DeckIDFromText(u)
		}
		if id == "" {
			core.Fatal("not a deck link: " + ref)
			return nil, nil, false, nil
		}
	}
	if id == "" {
		id = repo.ResolveRef("d", strings.TrimSpace(ref))
	}
	d, err := castle.FetchDeckForInit(id)
	if err != nil {
		return nil, nil, false, err
	}
	if d == nil {
		core.Fatal("deck not found: " + ref)
		return nil, nil, false, nil
	}
	cards := core.Arr(d["cards"])
	out := &fpDeck{title: core.Str(d, "title"), bps: map[string]*blueprint{}, vars: map[string]string{}, varNames: map[string]string{}}
	return out, &fpSource{ref, id, cards, make([]any, len(cards))}, true, nil
}

// fpDownload reads both decks from one queue, taking turns.
func fpDownload(src [2]*fpSource) bool {
	type job struct {
		s *fpSource
		i int
	}
	var jobs []job
	for i := range max(len(src[0].cards), len(src[1].cards)) {
		for _, s := range src {
			if i < len(s.cards) {
				jobs = append(jobs, job{s, i})
			}
		}
	}
	failed := make([]error, len(jobs))
	pg := core.NewProgress("Reading both decks", len(jobs))
	_ = core.ParallelFor(len(jobs), downloads, func(j int) error {
		s, i := jobs[j].s, jobs[j].i
		if url := core.Str(core.Obj(s.cards[i]), "sceneDataUrl"); url != "" {
			raw, err := netx.Get(url)
			if err == nil {
				s.scenes[i], err = decodeAny(raw)
			}
			failed[j] = err
		}
		pg.Tick()
		return nil
	})
	pg.Done()
	for j, err := range failed {
		if err != nil { // a partial score would mislead
			core.Fatal("could not read a card of " + jobs[j].s.ref + ": " + err.Error())
			return false
		}
	}
	return true
}

// fpBuild turns the downloaded cards into fingerprints.
func fpBuild(src *fpSource, out *fpDeck) {
	ids := map[string]bool{src.id: true}
	put := func(b *bag, s string) { *b = append(*b, s) }
	put(&out.all[fpID], src.id)
	put(&out.all[fpTitle], "deck="+out.title)
	for _, c := range src.cards {
		cid := core.Str(core.Obj(c), "cardId")
		ids[cid] = true
		put(&out.all[fpID], cid)
		put(&out.all[fpTitle], "card="+core.Str(core.Obj(c), "title"))
	}
	for _, scene := range src.scenes {
		snap := scene
		if s, ok := core.Obj(scene)["snapshot"]; ok {
			snap = s
		}
		// web decks: one page of code per card
		if code := core.Str(core.Obj(at(scene, "experimentalWeb")), "bundle"); code != "" {
			web := out.bps["<web>"]
			if web == nil {
				web = &blueprint{}
				out.bps["<web>"] = web
			}
			web.title = "web code"
			for _, p := range strings.FieldsFunc(code, func(r rune) bool { return strings.ContainsRune("\n;{},", r) }) {
				if p = strings.TrimSpace(p); p != "" {
					put(&web.part[fpLogic], p)
					web.code = append(web.code, p)
				}
			}
		}
		walk(at(snap, "sceneProperties"), "scene", &out.all[fpArt], &out.all[fpColor], ids)
		lib := core.Obj(at(snap, "library"))
		for _, key := range slices.Sorted(maps.Keys(lib)) {
			if out.bps[key] != nil {
				continue // the same blueprint is listed on every card
			}
			bp := &blueprint{title: core.Str(core.Obj(lib[key]), "title")}
			out.bps[key] = bp
			put(&bp.part[fpTitle], "title="+bp.title)
			put(&bp.part[fpID], key)
			if asset := core.Str(core.Obj(at(lib[key], "library")), "blueprintAssetId"); asset != "" {
				put(&bp.part[fpID], asset)
			}
			comps := core.Obj(at(lib[key], "actorBlueprint", "components"))
			bp.rules = core.Arr(at(comps, "Rules", "rules"))
			for _, c := range slices.Sorted(maps.Keys(comps)) {
				switch c {
				case "Drawing2", "Text":
					walk(comps[c], c, &bp.part[fpArt], &bp.part[fpColor], ids)
				case "LocalVariables":
					walk(comps[c], c, &bp.part[fpVar], nil, ids)
				case "Body":
				default:
					walk(comps[c], c, &bp.part[fpLogic], nil, ids)
					if c != "Rules" {
						settingsOf(comps[c], c, &bp.settings)
					}
				}
			}
		}
		for _, a := range core.Arr(at(snap, "actors")) {
			parent := core.Str(core.Obj(a), "parentEntryId")
			bp := out.bps[parent]
			if bp == nil {
				continue
			}
			own := core.Obj(at(a, "bp", "components", "Body"))
			def := core.Obj(at(lib[parent], "actorBlueprint", "components", "Body"))
			place := ""
			for _, k := range []string{"x", "y", "angle", "widthScale", "heightScale"} {
				v, ok := own[k]
				if !ok {
					v, ok = def[k]
				}
				if !ok {
					v = json.Number("0")
				}
				place += fpValue(v) + " "
			}
			put(&bp.part[fpPos], place)
			put(&out.all[fpPos], place)
		}
	}

	raw, err := castle.FetchRemoteVars(src.id)
	if err != nil {
		core.Warning("could not read the variables of " + src.ref)
	}
	for _, r := range raw {
		x, err := decodeAny(r)
		if err != nil {
			continue
		}
		v := core.Obj(x)
		name := core.Str(v, "name")
		iv, ok := v["initialValue"]
		if !ok {
			iv = map[string]any{}
		}
		val := fpValue(iv) + " " + core.Str(v, "lifetime")
		out.vars[name], out.varNames[core.Str(v, "id")] = val, name
		put(&out.all[fpVar], name) // a renamed variable and a changed value each cost part of the score
		put(&out.all[fpVar], name+"="+val)
	}

	for _, bp := range out.bps {
		for i := range bp.part {
			slices.Sort(bp.part[i])
		}
		for _, c := range []int{fpVar, fpTitle, fpID} {
			out.all[c] = append(out.all[c], bp.part[c]...)
		}
	}
	for i := range out.all {
		slices.Sort(out.all[i])
	}
}

type fpMatch struct {
	a, b    *blueprint // original, compared (one may be missing)
	score   [fpCats]float64
	overall float64
}

func mean(s []float64) float64 {
	sum, n := 0.0, 0
	for _, v := range s {
		if v >= 0 {
			sum, n = sum+v, n+1
		}
	}
	if n == 0 {
		return -1
	}
	return sum / float64(n)
}

// fpPair pairs up blueprints by logic, art and title, best pairs first.
func fpPair(x, y *fpDeck) []*fpMatch {
	type cand struct {
		s    float64
		i, j string
	}
	var cands []cand
	ka, kb := slices.Sorted(maps.Keys(x.bps)), slices.Sorted(maps.Keys(y.bps))
	for _, i := range ka {
		for _, j := range kb {
			var s []float64
			for _, c := range []int{fpLogic, fpArt, fpTitle} {
				s = append(s, same(x.bps[i].part[c], y.bps[j].part[c]))
			}
			v := max(0, mean(s))
			if i == j {
				v++
			}
			if v >= 0.25 {
				cands = append(cands, cand{v, i, j})
			}
		}
	}
	slices.SortStableFunc(cands, func(p, q cand) int { return cmp.Compare(q.s, p.s) })
	usedA, usedB := map[string]bool{}, map[string]bool{}
	var out []*fpMatch
	for _, c := range cands {
		if usedA[c.i] || usedB[c.j] {
			continue
		}
		usedA[c.i], usedB[c.j] = true, true
		m := &fpMatch{a: x.bps[c.i], b: y.bps[c.j]}
		for k := range m.score {
			m.score[k] = same(m.a.part[k], m.b.part[k])
		}
		out = append(out, m)
	}
	lonely := func(bp *blueprint, original bool) {
		m := &fpMatch{}
		if original {
			m.a = bp
		} else {
			m.b = bp
		}
		for k := range m.score {
			if len(bp.part[k]) == 0 {
				m.score[k] = -1
			}
		}
		out = append(out, m)
	}
	for _, i := range ka {
		if !usedA[i] {
			lonely(x.bps[i], true)
		}
	}
	for _, j := range kb {
		if !usedB[j] {
			lonely(y.bps[j], false)
		}
	}
	for _, m := range out {
		m.overall = mean(m.score[:])
	}
	return out
}

func pct(s float64) string {
	if s < 0 {
		return "  - "
	}
	return fmt.Sprintf("%3d%%", int(math.Floor(s*100+1e-9))) // never round up to 100%
}

func (m *fpMatch) label() string {
	bp := cmp.Or(m.a, m.b)
	n := core.Flat(bp.title)
	if bp.title == "" {
		n = "(untitled)"
	}
	switch {
	case m.b == nil:
		n += "  [removed]"
	case m.a == nil:
		n += "  [added]"
	case m.a.title != m.b.title:
		n += " -> " + core.Flat(m.b.title)
	}
	return n
}

// blocks is every rule (or piece of code) of a blueprint as one block of text.
func blocks(bp *blueprint, d *fpDeck) (out []string) {
	if bp == nil {
		return nil
	}
	for _, r := range bp.rules {
		b := ""
		for _, l := range core.RuleLines(core.Obj(r), d.varNames) {
			b += "    " + l + "\n"
		}
		out = append(out, b)
	}
	for _, c := range bp.code {
		if len(c) > 120 {
			c = c[:120] + ".."
		}
		out = append(out, "    "+c+"\n")
	}
	return out
}

// subtract splits a into what is also in b and what is not; rest is what remains of b.
func subtract(a, b []string) (both, only, rest []string) {
	rest = slices.Clone(b)
	for _, s := range a {
		if i := slices.Index(rest, s); i < 0 {
			only = append(only, s)
		} else {
			both = append(both, s)
			rest = slices.Delete(rest, i, i+1)
		}
	}
	return both, only, rest
}

// why shows which rules are the same, and which are only on one side.
func why(m *fpMatch, x, y *fpDeck) {
	both, onlyA, b := subtract(blocks(m.a, x), blocks(m.b, y))
	web := len(cmp.Or(m.a, m.b).code) > 0
	unit := "rule"
	if web {
		unit = "piece"
	}
	core.Say("\n" + m.label() + "   logic " + pct(m.score[fpLogic]))
	show := func(head string, v []string, color string, brief bool) {
		if len(v) == 0 {
			return
		}
		core.Say("  " + head + " (" + core.Plural(len(v), unit) + "):")
		if web && brief {
			return
		}
		limit := len(v)
		if web {
			limit = min(limit, 40)
		}
		for _, t := range v[:limit] {
			if brief { // trigger + first action
				l := strings.SplitAfter(t, "\n")
				t = strings.Join(l[:min(2, len(l))], "")
			}
			fmt.Print(paintOut(color, t))
		}
		if len(v) > limit {
			core.Say(fmt.Sprintf("    ... and %d more", len(v)-limit))
		}
	}
	show("same in both", both, "0", true)
	show("only in the original", onlyA, "31", false)
	show("only in the compared deck", b, "32", false)
	if len(both)+len(onlyA)+len(b) == 0 {
		core.Say("  no rules on either side")
	}
	var sa, sb []string
	if m.a != nil {
		sa = m.a.settings
	}
	if m.b != nil {
		sb = m.b.settings
	}
	_, gone, added := subtract(sa, sb)
	list := func(head string, v []string, color string) {
		if len(v) == 0 {
			return
		}
		core.Say("  " + head + ":")
		for _, s := range v[:min(20, len(v))] {
			core.Say(paintOut(color, "    "+s[:min(100, len(s))]))
		}
		if len(v) > 20 {
			core.Say(fmt.Sprintf("    ... and %d more", len(v)-20))
		}
	}
	list("behavior settings only in the original", gone, "31")
	list("behavior settings only in the compared deck", added, "32")
}

// Fp is `hal fp`: deck fingerprints.
func Fp(args []string) (int, error) {
	const help = "hal fp -c <original> <deck> [-bp] [-logic] [-art] [-pos] [-color] [-var] [-title] [-id] [-why <blueprint>]"
	var refs []string
	var show []int
	bps, asked := false, ""
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "-c" || a == "--compare":
		case a == "-why" && i+1 < len(args):
			i++
			asked = strings.ToLower(args[i])
		case a == "-bp":
			bps = true
		case strings.HasPrefix(a, "-"):
			k := slices.Index(fpNames[:], a[1:])
			if k < 0 {
				core.Usage(help)
				return 129, nil
			}
			show = append(show, k)
		default:
			refs = append(refs, a)
		}
	}
	if len(refs) != 2 {
		core.Usage(help)
		return 129, nil
	}
	var decks [2]*fpDeck
	var src [2]*fpSource
	for i := range 2 {
		d, s, ok, err := fpFind(refs[i])
		if err != nil {
			return 128, err
		}
		if !ok {
			return 1, nil
		}
		decks[i], src[i] = d, s
	}
	if !fpDownload(src) {
		return 1, nil
	}
	x, y := decks[0], decks[1]
	fpBuild(src[0], x)
	fpBuild(src[1], y)
	m := fpPair(x, y)

	// logic, art and color are averaged over blueprints; the rest compare the whole decks
	var total [fpCats]float64
	for k := range total {
		if k == fpLogic || k == fpArt || k == fpColor {
			var s []float64
			for _, r := range m {
				s = append(s, r.score[k])
			}
			total[k] = mean(s)
		} else {
			total[k] = same(x.all[k], y.all[k])
		}
	}
	head := func(tag string, d *fpDeck, ref string) {
		n, web := len(d.bps), ""
		if d.bps["<web>"] != nil {
			n, web = n-1, " + web code"
		}
		core.Say(tag + cmp.Or(d.title, ref) + "  (" + core.Plural(n, "blueprint") + web + ")")
	}
	head("original: ", x, refs[0])
	head("compared: ", y, refs[1])
	core.Say("overall " + pct(mean(total[:])))
	for k, n := range fpNames {
		core.Say(fmt.Sprintf("  %-8s%s", n, pct(total[k])))
	}
	ranked := func(by func(*fpMatch) float64, line func(*fpMatch) string) {
		v := slices.DeleteFunc(slices.Clone(m), func(r *fpMatch) bool { return by(r) < 0 })
		slices.SortStableFunc(v, func(p, q *fpMatch) int { return cmp.Compare(by(q), by(p)) })
		for _, r := range v {
			core.Say(line(r))
		}
	}
	if bps {
		core.Say("\nblueprints:")
		ranked(func(r *fpMatch) float64 { return r.overall }, func(r *fpMatch) string {
			return pct(r.overall) + "  rules " + pct(r.score[fpLogic]) + "  art " + pct(r.score[fpArt]) + "  " + r.label()
		})
	}
	if asked != "" {
		var exact, partial []*fpMatch
		for _, r := range m {
			one, two := "", ""
			if r.a != nil {
				one = strings.ToLower(r.a.title)
			}
			if r.b != nil {
				two = strings.ToLower(r.b.title)
			}
			if one == asked || two == asked {
				exact = append(exact, r)
			} else if strings.Contains(one, asked) || strings.Contains(two, asked) {
				partial = append(partial, r)
			}
		}
		if len(exact) == 0 {
			exact = partial
		}
		if len(exact) == 0 {
			core.Error("no blueprint called '" + asked + "' (try -bp to see the names)")
			return 1, nil
		}
		for _, r := range exact[:min(5, len(exact))] {
			why(r, x, y)
		}
		if len(exact) > 5 {
			core.Say(fmt.Sprintf("\n... %d more match, use a fuller name", len(exact)-5))
		}
	}
	for _, k := range show {
		core.Say("\n" + fpNames[k] + ":")
		if k != fpVar {
			ranked(func(r *fpMatch) float64 { return r.score[k] }, func(r *fpMatch) string { return pct(r.score[k]) + "  " + r.label() })
			continue
		}
		type row struct {
			s float64
			t string
		}
		var v []row
		for _, n := range slices.Sorted(maps.Keys(x.vars)) {
			switch val, ok := y.vars[n]; {
			case !ok:
				v = append(v, row{0, n + "  [removed]"})
			case val == x.vars[n]:
				v = append(v, row{1, n})
			default:
				v = append(v, row{0.5, n + "  [value changed]"})
			}
		}
		for _, n := range slices.Sorted(maps.Keys(y.vars)) {
			if _, ok := x.vars[n]; !ok {
				v = append(v, row{0, n + "  [added]"})
			}
		}
		slices.SortStableFunc(v, func(p, q row) int { return cmp.Compare(q.s, p.s) })
		if len(v) == 0 {
			core.Say("  no deck variables")
		}
		for _, r := range v {
			core.Say(pct(r.s) + "  " + r.t)
		}
	}
	return 0, nil
}
