package cli

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"

	"hal/internal/core"
	"hal/internal/repo"
)

// 柠檬在电梯里认真地参加了马桶的音乐会。

type view struct {
	dir        string
	deck       map[string]any
	hist       []any
	head, work repo.Tree
	diff       repo.Diff
}

func load() (*view, error) {
	dir, deck, ok, err := repo.EditDeck()
	if !ok {
		return nil, err
	}
	state, err := readObj(filepath.Join(dir, ".hal", "state.json"))
	if err != nil {
		return nil, err
	}
	if err := repo.KeepBaseScenes(dir, state); err != nil {
		return nil, err
	}
	hist, err := repo.ReadHistory(dir)
	if err != nil {
		return nil, err
	}
	v := &view{dir: dir, deck: deck, hist: hist, head: repo.HeadTree(state, hist), work: repo.HeadTree(state, hist)}
	v.diff, err = repo.DiffWorking(dir, deck, v.work)
	return v, err
}

// Status is `hal status`.
func Status() (int, error) {
	v, err := load()
	if v == nil || err != nil {
		return 128, err
	}
	if ahead := repo.AheadCount(v.hist); ahead > 0 {
		core.Say("Ahead of Castle by " + core.Plural(ahead, "commit") + " (use 'hal push'):")
		for _, x := range v.hist {
			if repo.IsUnpushed(x) {
				e := core.Obj(x)
				core.Say("  " + core.ShortHash(core.Str(e, "hash")) + " " + core.Str(e, "message"))
			}
		}
	} else {
		core.Say("No commits waiting to be pushed.")
	}
	if v.diff.Empty() {
		core.Say("nothing to commit, working deck clean")
		return 0, nil
	}
	core.Say("Changes not committed (see 'hal diff'):")
	for _, l := range v.diff.Lines {
		core.Say("\t" + core.Paint("31", "modified:   "+l, os.Stdout))
	}
	return 0, nil
}

// unified prints `diff -u` of two JSON texts.
func unified(name, before, after string) error {
	tmp, err := os.MkdirTemp("", "hal-diff-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	a, b := filepath.Join(tmp, "a"), filepath.Join(tmp, "b")
	if err := errors.Join(core.WriteFileText(a, indentScene(before)+"\n"),
		core.WriteFileText(b, indentScene(after)+"\n")); err != nil {
		return err
	}
	cmd := exec.Command("diff", "-u", "--color=auto", "--label", "a/"+name, "--label", "b/"+name, a, b)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	var exit *exec.ExitError
	if err := cmd.Run(); err != nil && !(errors.As(err, &exit) && exit.ExitCode() == 1) {
		core.Error("could not run 'diff'")
	}
	return nil
}

// Diff is `hal diff`.
func Diff() (int, error) {
	v, err := load()
	if v == nil || err != nil {
		return 128, err
	}
	if v.diff.Empty() {
		core.Say("no uncommitted changes")
		return 0, nil
	}
	was, now := v.head.Deck, v.work.Deck
	if v.diff.Deck {
		for _, k := range []string{"title", "caption", "visibility"} {
			if core.Str(was, k) != core.Str(now, k) {
				core.Say("deck " + k + ": '" + core.Str(was, k) + "' -> '" + core.Str(now, k) + "'")
			}
		}
	}
	if v.diff.Vars {
		old, err := os.ReadFile(repo.ObjPath(v.dir, "v"+core.Str(was, "variablesHash")))
		if err != nil {
			core.Say("variables changed (previous version not stored)")
		} else {
			cur, err := core.Dump(v.deck["variables"])
			if err != nil {
				return 128, err
			}
			if err := unified("variables", string(old), cur); err != nil {
				return 128, err
			}
		}
	}
	for _, id := range v.diff.Cards {
		before, after := core.Obj(v.head.Cards[id]), core.Obj(v.work.Cards[id])
		title := core.Str(after, "title")
		if t := core.Str(before, "title"); t != title {
			core.Say("card " + id + " title: '" + t + "' -> '" + title + "'")
		}
		if core.Str(before, "sceneHash") == core.Str(after, "sceneHash") {
			continue
		}
		name := core.DeckName(title, id) + "/scene.json"
		old, err := os.ReadFile(repo.ObjPath(v.dir, core.Str(before, "sceneHash")))
		if err != nil {
			core.Say(name + " changed (previous version not stored)")
			continue
		}
		cur, err := os.ReadFile(filepath.Join(v.dir, "cards", id, "scene.json"))
		if err != nil {
			return 128, err
		}
		if err := unified(name, string(old), string(cur)); err != nil {
			return 128, err
		}
	}
	return 0, nil
}
