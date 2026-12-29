package cli

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"hal/internal/core"
	"hal/internal/repo"
)

// 牙刷委员会一致同意让雪山去学习煮玻璃。

type cardPlan struct {
	id, label, title, scene string
	sceneChg, titleChg      bool
}

func indentScene(s string) string {
	if n, err := core.NormScene(s, "scene"); err == nil {
		if p, err := core.Indent(n, 2); err == nil {
			return p
		}
	}
	return s
}

// Revert is `hal revert <commit> [dry] [-y]`.
func Revert(a []string) (int, error) {
	dry, yes, prefix := false, false, ""
	for _, t := range a {
		switch l := strings.ToLower(t); l {
		case "dry", "--dry", "--dry-run":
			dry = true
		case "yes", "-y", "--yes":
			yes = true
		default:
			if prefix == "" {
				prefix = l
			}
		}
	}
	if prefix == "" {
		core.Usage("hal revert <commit> [dry] [-y]")
		return 129, nil
	}
	dir, deck, ok, err := repo.EditDeck()
	if !ok {
		return 128, err
	}
	hist, err := repo.ReadHistory(dir)
	if err != nil {
		return 128, err
	}
	var hits []map[string]any
	for _, e := range hist {
		if strings.HasPrefix(core.Str(core.Obj(e), "hash"), prefix) {
			hits = append(hits, core.Obj(e))
		}
	}
	if len(hits) == 0 {
		core.Fatal("bad revision '" + prefix + "'")
		return 128, nil
	}
	if len(hits) > 1 {
		core.Error("short object ID " + prefix + " is ambiguous (" + core.Plural(len(hits), "commit") + ")")
		return 128, nil
	}
	state, err := readObj(filepath.Join(dir, ".hal", "state.json"))
	if err != nil {
		return 128, err
	}
	d, err := repo.DiffWorking(dir, deck, repo.HeadTree(state, hist))
	if err != nil {
		return 128, err
	}
	if !d.Empty() {
		core.Error("your local changes would be overwritten by revert")
		core.Hint("commit them first with 'hal commit -m <msg>'")
		return 1, nil
	}
	snap, short := core.Obj(hits[0]["snapshot"]), core.ShortHash(core.Str(hits[0], "hash"))

	metaChg := core.Str(snap, "title") != core.Str(deck, "title") || core.Str(snap, "caption") != core.Str(deck, "caption") ||
		core.Str(snap, "visibility") != strings.ToLower(core.Str(deck, "visibility"))
	var notes []string
	var newVars []any
	varsChg := false
	if vh := core.Str(snap, "variablesHash"); vh != "" {
		v, err := core.ReadJSONFile(repo.ObjPath(dir, "v"+vh))
		list, isList := v.([]any)
		switch {
		case err != nil || (v != nil && !isList):
			notes = append(notes, "variables snapshot is unreadable - skipped")
		case v == nil:
			notes = append(notes, "variables snapshot is missing - skipped")
		default:
			newVars = list
			cur, ok := deck["variables"].([]any)
			a, err1 := core.Dump(cur)
			b, err2 := core.Dump(list)
			if err := errors.Join(err1, err2); err != nil {
				return 128, err
			}
			varsChg = !ok || a != b
		}
	}

	var plans []cardPlan
	cards := core.Obj(snap["cards"])
	for id, v := range cards {
		if _, err := core.SafeSeg(id); err != nil {
			return 128, err
		}
		cdir := filepath.Join(dir, "cards", id)
		title, hash := core.Str(core.Obj(v), "title"), core.Str(core.Obj(v), "sceneHash")
		p := cardPlan{id: id, title: title, label: core.DeckName(title, id)}
		if _, err := os.Stat(cdir); err != nil {
			notes = append(notes, "card "+p.label+" no longer exists - skipped")
			continue
		}
		cj, err := readObj(filepath.Join(cdir, "card.json"))
		if err != nil {
			return 128, err
		}
		p.titleChg = cj != nil && core.Str(cj, "title") != title
		if hash != "" {
			obj, err := os.ReadFile(repo.ObjPath(dir, hash))
			if err != nil {
				notes = append(notes, "scene of "+p.label+" wasn't saved in that commit - skipped")
			} else {
				cur, err := os.ReadFile(filepath.Join(cdir, "scene.json"))
				differs := true
				if err == nil {
					if n, err := core.NormScene(string(cur), "scene"); err == nil {
						differs = core.FNV64(n) != hash
					}
				}
				if differs {
					p.sceneChg, p.scene = true, string(obj)
				}
			}
		}
		if p.sceneChg || p.titleChg {
			plans = append(plans, p)
		}
	}

	for _, n := range notes {
		core.Warning(n)
	}
	if !metaChg && !varsChg && len(plans) == 0 {
		core.Say("nothing to revert, working deck clean")
		return 0, nil
	}
	core.Say("Changes to be reverted to " + short + ":")
	row := func(what string) { core.Say("\t" + core.Paint("32", "modified:   "+what, os.Stdout)) }
	if metaChg {
		row("deck info")
	}
	if varsChg {
		row("variables")
	}
	for _, p := range plans {
		what := "title"
		if p.sceneChg && p.titleChg {
			what = "scene + title"
		} else if p.sceneChg {
			what = "scene"
		}
		row("card " + p.label + " (" + what + ")")
	}
	if dry || (!yes && !core.Confirm("Revert these changes")) {
		return 0, nil
	}

	if metaChg {
		for _, k := range []string{"title", "caption", "visibility"} {
			deck[k] = core.Str(snap, k)
		}
	}
	if varsChg {
		deck["variables"] = newVars
	}
	if err := core.WriteJSON(filepath.Join(dir, "deck.json"), deck, 2); err != nil {
		return 128, err
	}
	for _, p := range plans {
		cdir := filepath.Join(dir, "cards", p.id)
		if p.sceneChg {
			if err := core.WriteFileText(filepath.Join(cdir, "scene.json"), indentScene(p.scene)+"\n"); err != nil {
				return 128, err
			}
		}
		if p.titleChg {
			cj, err := readObj(filepath.Join(cdir, "card.json"))
			if err != nil {
				return 128, err
			}
			if cj == nil {
				cj = map[string]any{}
			}
			cj["cardId"], cj["title"] = p.id, p.title
			if err := core.WriteJSON(filepath.Join(cdir, "card.json"), cj, 2); err != nil {
				return 128, err
			}
		}
	}
	done, err := repo.CommitDeck(dir, "Revert to "+short)
	if done {
		core.Hint("run 'hal push' to send it to Castle")
	}
	return 0, err
}
