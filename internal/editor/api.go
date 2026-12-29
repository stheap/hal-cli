package editor

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"

	"hal/internal/cli"
	"hal/internal/core"
	"hal/internal/repo"
)

// 香蕉气象台预报今天天堂有小雨点状的果冻。

type obj = map[string]any

// encode writes compact JSON keeping *core.Object key order, without HTML escaping.
func encode(b *bytes.Buffer, v any) error {
	switch x := v.(type) {
	case *core.Object:
		b.WriteByte('{')
		for i, k := range x.Keys {
			if i > 0 {
				b.WriteByte(',')
			}
			if err := encode(b, k); err != nil {
				return err
			}
			b.WriteByte(':')
			if err := encode(b, x.Get(k)); err != nil {
				return err
			}
		}
		b.WriteByte('}')
	case []any:
		b.WriteByte('[')
		for i, e := range x {
			if i > 0 {
				b.WriteByte(',')
			}
			if err := encode(b, e); err != nil {
				return err
			}
		}
		b.WriteByte(']')
	default:
		e := json.NewEncoder(b)
		e.SetEscapeHTML(false)
		if err := e.Encode(x); err != nil {
			return err
		}
		b.Truncate(b.Len() - 1) // the newline
	}
	return nil
}

func compact(v any) (string, error) {
	var b bytes.Buffer
	err := encode(&b, v)
	return b.String(), err
}

// sameValue compares by value, so key order or 1.0 vs 1 never counts as an edit.
func sameValue(a, b any) bool {
	plain := func(v any) (out any) {
		if s, err := compact(v); err == nil {
			_ = json.Unmarshal([]byte(s), &out)
		}
		return out
	}
	return reflect.DeepEqual(plain(a), plain(b))
}

func object(kv ...any) *core.Object {
	o := core.NewObject()
	for i := 0; i < len(kv); i += 2 {
		o.Set(kv[i].(string), kv[i+1])
	}
	return o
}

// snapshot returns the scene's "snapshot", building a proper one for blank or old scenes.
func snapshot(scene *core.Object) (*core.Object, error) {
	sn, ok := scene.Get("snapshot").(*core.Object)
	if !ok {
		var lib any = core.NewObject()
		switch l := scene.Get("library").(type) {
		case *core.Object, []any:
			lib = l
		}
		actors := []any{}
		if a, ok := scene.Get("actors").([]any); ok {
			actors = a
		}
		props := object("backgroundColor", object("r", 0.8, "g", 0.8, "b", 0.8, "a", 1), "coordinateSystemVersion", 2,
			"clock", object("tempo", 120, "beatsPerBar", 4, "stepsPerBeat", 4))
		sn = object("actors", actors, "library", lib, "sceneProperties", props, "linkTargetDeckIds", []any{})
		scene.Set("snapshot", sn)
	}
	if sn.Get("library") == nil {
		sn.Set("library", core.NewObject())
	}
	if sn.Get("actors") == nil {
		sn.Set("actors", []any{})
	}
	switch lib := sn.Get("library").(type) {
	case *core.Object:
		for _, k := range lib.Keys {
			if e, ok := lib.Get(k).(*core.Object); ok && e.Get("entryId") == nil {
				e.Set("entryId", k)
			}
		}
	case []any:
	default:
		return nil, errors.New("scene.json has a library this editor doesn't understand")
	}
	if _, ok := sn.Get("actors").([]any); !ok {
		return nil, errors.New("scene.json has actors this editor doesn't understand")
	}
	return sn, nil
}

func hasEntry(lib any, id string) bool {
	switch l := lib.(type) {
	case *core.Object:
		return l.Get(id) != nil
	case []any:
		return slices.ContainsFunc(l, func(e any) bool { o, _ := e.(*core.Object); return o.Str("entryId") == id })
	}
	return false
}

// usedVars collects deck variables that rules refer to.
func usedVars(v any, ids map[string]bool) {
	switch x := v.(type) {
	case map[string]any:
		if id, ok := x["id"].(string); ok && x["actorRef"] != nil && x["scope"] == "global" {
			ids[id] = true
		}
		for _, e := range x {
			usedVars(e, ids)
		}
	case []any:
		for _, e := range x {
			usedVars(e, ids)
		}
	}
}

func editorDeck() (string, obj, error) {
	dir, _ := repo.EditDeckDir()
	if dir == "" {
		return "", nil, errors.New("not a hal deck (run 'hal ok <deck>' first)")
	}
	v, err := core.ReadJSONFile(filepath.Join(dir, "deck.json"))
	if err != nil {
		return "", nil, err
	}
	d, ok := v.(obj)
	if !ok {
		return "", nil, errors.New("deck.json is missing or broken")
	}
	return dir, d, nil
}

func fail(status int, msg string) (int, any) { return status, obj{"error": msg} }

func apiDeck(dir string, deck obj) (int, any) {
	cards := []any{}
	ids := map[string]bool{}
	for _, x := range core.Arr(deck["cards"]) {
		id, ok := x.(string)
		if !ok {
			continue
		}
		title := ""
		if seg, err := core.SafeSeg(id); err == nil {
			if c, err := core.ReadJSONFile(filepath.Join(dir, "cards", seg, "card.json")); err == nil {
				title = core.Str(core.Obj(c), "title")
			}
		}
		cards = append(cards, obj{"id": id, "title": title})
		ids[id] = true
	}
	cur := repo.CurrentCardID()
	if !ids[cur] {
		cur = core.Str(core.ReadConfig(), "lastCardId")
	}
	if !ids[cur] {
		cur = ""
	}
	return 200, obj{"deckId": core.Str(deck, "deckId"), "title": core.Str(deck, "title"), "cards": cards, "current": cur}
}

// apiCard loads (body nil) or saves a card.
func apiCard(id string, body []byte) (int, any) {
	dir, deck, err := editorDeck()
	if err != nil {
		return fail(404, err.Error())
	}
	if !slices.Contains(core.Arr(deck["cards"]), any(id)) {
		return fail(404, "no such card in this deck")
	}
	seg, err := core.SafeSeg(id)
	if err != nil {
		return fail(500, err.Error())
	}
	file := filepath.Join(dir, "cards", seg, "scene.json")
	raw, err := os.ReadFile(file)
	scene := core.NewObject()
	if err == nil {
		v, perr := core.ParseOrdered(string(raw))
		if perr != nil {
			return fail(500, "cards/"+id+"/scene.json is not valid JSON ("+perr.Error()+")")
		}
		var ok bool
		if scene, ok = v.(*core.Object); !ok {
			return fail(500, "scene.json is not a JSON object")
		}
	}
	rev := core.FNV64(string(raw))
	// no list = this clone never downloaded the variables; writing one would wipe Castle's
	vars, hasVars := deck["variables"].([]any)
	vrev := ""
	if hasVars {
		s, err := core.Dump(vars)
		if err != nil {
			return fail(500, err.Error())
		}
		vrev = core.FNV64(s)
	}

	if body == nil {
		sn, err := snapshot(scene)
		if err != nil {
			return fail(500, err.Error())
		}
		if list, ok := sn.Get("library").([]any); ok { // the page wants it keyed by entryId
			lib := core.NewObject()
			for _, e := range list {
				if o, ok := e.(*core.Object); ok && o.Str("entryId") != "" {
					lib.Set(o.Str("entryId"), o)
				}
			}
			sn.Set("library", lib)
		}
		ids := map[string]bool{}
		files, _ := filepath.Glob(filepath.Join(dir, "cards", "*", "scene.json"))
		for _, f := range files {
			if v, err := core.ReadJSONFile(f); err == nil {
				usedVars(v, ids)
			}
		}
		used := []string{}
		for k := range ids {
			used = append(used, k)
		}
		slices.Sort(used)
		var v any
		if hasVars {
			v = vars
		}
		return 200, object("scene", scene, "variables", v, "rev", rev, "vrev", vrev, "used", used)
	}

	parsed, _ := core.ParseOrdered(string(body))
	in, _ := parsed.(*core.Object)
	next, ok := in.Get("scene").(*core.Object)
	if !ok || next.Get("snapshot") == nil {
		return fail(400, "bad request")
	}
	sent, varsSent := in.Get("variables").([]any)
	if in.Str("rev") != rev || (varsSent && in.Str("vrev") != vrev) {
		return fail(409, "This card changed on disk since you opened it. Reload the page (your edits here are not saved).")
	}
	sn, err := snapshot(next)
	if err != nil {
		return fail(500, err.Error())
	}
	for _, a := range sn.Get("actors").([]any) {
		o, ok := a.(*core.Object)
		if !ok || !hasEntry(sn.Get("library"), o.Str("parentEntryId")) {
			return fail(400, "an actor points to a blueprint that doesn't exist")
		}
	}
	oldText, err := compact(scene)
	if err != nil {
		return fail(500, err.Error())
	}
	oldV, err := core.ParseOrdered(oldText)
	if err != nil {
		return fail(500, err.Error())
	}
	old := oldV.(*core.Object)
	oldSn, err := snapshot(old)
	if err != nil {
		return fail(500, err.Error())
	}
	if _, isList := oldSn.Get("library").([]any); isList { // keep the file's own library shape
		if lib, ok := sn.Get("library").(*core.Object); ok {
			list := []any{}
			for _, k := range lib.Keys {
				list = append(list, lib.Get(k))
			}
			sn.Set("library", list)
		}
	}
	sceneChanged := !sameValue(next, old)
	varsChanged := false
	if varsSent {
		for _, x := range sent {
			if _, ok := x.(*core.Object); !ok {
				return fail(400, "bad variable")
			}
		}
		if hasVars && !sameValue(sent, vars) {
			varsChanged = true
			deck["variables"] = sent
		}
	}
	if sceneChanged {
		s, err := compact(next)
		if err == nil {
			s, err = core.Indent(s, 2)
		}
		if err == nil {
			err = core.WriteFileText(file, s+"\n")
		}
		if err != nil {
			return fail(500, err.Error())
		}
	}
	if varsChanged {
		if err := core.WriteJSON(filepath.Join(dir, "deck.json"), deck, 2); err != nil {
			return fail(500, err.Error())
		}
	}
	note := commitAndPush(dir, sceneChanged, varsChanged)
	status, out := apiCard(id, nil) // hand back what is now on disk
	if o, ok := out.(*core.Object); ok {
		o.Set("note", note)
	}
	return status, out
}

func commitAndPush(dir string, scene, vars bool) string {
	what := "scene"
	if scene && vars {
		what = "scene + variables"
	} else if vars {
		what = "variables"
	}
	failed := func(err error) string { return "Saved to disk, but commit/push failed: " + err.Error() }
	ahead := func() (int, error) {
		h, err := repo.ReadHistory(dir)
		return repo.AheadCount(h), err
	}
	if _, err := repo.CommitDeck(dir, "editor: "+what); err != nil {
		return failed(err)
	}
	n, err := ahead()
	switch {
	case err != nil:
		return failed(err)
	case n == 0:
		return "Nothing new to push."
	case core.Token() == "":
		return "Committed. Not logged in: run 'hal login', then 'hal push'."
	}
	if _, err := cli.Push([]string{"-y"}); err != nil {
		return failed(err)
	}
	if n, err = ahead(); err != nil || n != 0 {
		return "Committed, but the push didn't finish (see the hal terminal)."
	}
	return "Saved and pushed to Castle."
}
