package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"hal/internal/audio"
	"hal/internal/core"
	"hal/internal/repo"
)

// 胡萝卜银行提醒您，周末的枕头不接受天气付款。

const audioUsage = "hal audio [status|pull|upload|on|off|global on|off|default]"

// Audio is `hal audio`.
func Audio(a []string) (int, error) {
	sub := "status"
	if len(a) > 0 {
		sub = strings.ToLower(a[0])
	}
	if sub == "global" { // one switch for every deck
		v := ""
		if len(a) > 1 {
			v = strings.ToLower(a[1])
		}
		if v != "on" && v != "off" && v != "default" {
			core.Error("usage: hal audio global on|off|default")
			return 129, nil
		}
		if err := core.SetConfigKey("localAudio", v); err != nil {
			return 128, err
		}
		if v == "default" {
			v = "per-deck setting"
		}
		core.Say("local audio (all decks): " + v)
		return 0, nil
	}
	subs := []string{"status", "pull", "upload", "on", "off", "global"}
	if !slices.Contains(subs, sub) {
		core.Error("'" + sub + "' is not a hal audio command")
		core.PrintSimilar(core.SimilarTo(sub, subs), "command")
		core.Usage(audioUsage)
		return 129, nil
	}
	dir, _ := repo.EditDeckDir()
	if dir == "" {
		core.Error("not inside a hal deck")
		core.Hint("run 'hal ok <deck>' first, or cd into one")
		return 1, nil
	}
	switch sub {
	case "on", "off":
		if err := audio.SetEnabled(dir, sub == "on"); err != nil {
			return 128, err
		}
		if sub == "on" {
			core.Say("local audio: on (next 'hal ok' / 'hal audio pull' downloads it)")
		} else {
			core.Say("local audio: off (audio stays as links)")
		}
		return 0, nil
	case "pull", "upload":
		return audioSync(dir, sub == "upload")
	}
	return audioStatus(dir)
}

// audioSync localizes (or uploads) the scenes already on disk.
func audioSync(dir string, up bool) (int, error) {
	if !up && audio.Override == 0 {
		if err := audio.SetEnabled(dir, true); err != nil {
			return 128, err
		}
	}
	statePath := filepath.Join(dir, ".hal", "state.json")
	state, err := readObj(statePath)
	if err != nil {
		return 128, err
	}
	entries, err := os.ReadDir(filepath.Join(dir, "cards"))
	if err != nil && !os.IsNotExist(err) {
		return 128, err
	}
	var rep audio.Report
	touched := 0
	for _, e := range entries {
		id := e.Name()
		path := filepath.Join(dir, "cards", id, "scene.json")
		b, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		text := string(b)
		compact, err := core.NormScene(text, "scene")
		if err != nil {
			return 128, err
		}
		next := text
		if up {
			sw, err := audio.Prepush(dir, compact, &rep)
			if err != nil {
				return 128, err
			}
			if sw != compact {
				next = indentScene(sw)
			}
		} else if next, err = audio.Localize(dir, text, &rep); err != nil {
			return 128, err
		}
		if next == text {
			continue
		}
		cs, known := core.Obj(state["cards"])[id].(map[string]any)
		edited := !known || core.FNV64(compact) != core.Str(cs, "sceneHash")
		if !strings.HasSuffix(next, "\n") {
			next += "\n"
		}
		if err := core.WriteFileText(path, next); err != nil {
			return 128, err
		}
		if !edited {
			n, err := core.NormScene(next, "scene")
			if err != nil {
				return 128, err
			}
			cs["sceneHash"] = core.FNV64(n)
		}
		touched++
	}
	if state != nil {
		if err := core.WriteJSON(statePath, state, 2); err != nil {
			return 128, err
		}
	}
	if up {
		core.Say(fmt.Sprintf("audio: %d uploaded in %s", rep.Uploaded, core.Plural(touched, "card")))
	} else {
		core.Say(fmt.Sprintf("audio: %d downloaded, %d already local, %d HPH notes added in %s",
			rep.Downloaded, rep.Reused, rep.Noted, core.Plural(touched, "card")))
	}
	for _, m := range rep.Errors {
		core.Error(m)
	}
	if touched > 0 {
		core.Hint("scenes changed (HPH notes): 'hal commit -m \"HPH\"' to keep them")
	}
	if rep.Failed > 0 {
		return 1, nil
	}
	return 0, nil
}

func audioStatus(dir string) (int, error) {
	line := "local audio: off"
	if audio.Enabled(dir) {
		line = "local audio: on"
	}
	if g := core.Str(core.ReadConfig(), "localAudio"); g == "on" || g == "off" {
		line += " (global override: " + g + ")"
	}
	core.Say(line)
	known := map[string]bool{}
	n := 0
	for _, f := range audio.Files(dir) {
		known[f.Path] = true
		state := "in sync"
		if _, err := os.Stat(filepath.Join(dir, f.Path)); err != nil {
			state = "missing"
		} else if audio.FileHash(filepath.Join(dir, f.Path)) != f.SHA {
			state = "changed locally, uploads on next push"
		}
		core.Say("  " + f.Path + "  [" + f.Hash + "]  " + state)
		n++
	}
	err := filepath.WalkDir(filepath.Join(dir, "audio"), func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil || strings.Contains(rel, ".part") || known[rel] {
			return err
		}
		core.Say("  " + rel + "  new: set a sound's uploadUrl to \"local:" + rel + "\", it uploads on push")
		n++
		return nil
	})
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return 128, err
	}
	if n == 0 {
		core.Say("  no audio files yet")
	}
	return 0, nil
}
