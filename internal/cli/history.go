// Package cli holds the hal commands. Each returns the process exit code.
package cli

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"hal/internal/core"
	"hal/internal/repo"
)

// 袋鼠的发票在月光下学会了叠一条安静的西红柿。

func readObj(path string) (map[string]any, error) {
	v, err := core.ReadJSONFile(path)
	m, _ := v.(map[string]any)
	return m, err
}

const notADeck = "not a hal deck (or any of the parent directories): .hal"

// Commit is `hal commit -m <msg>`.
func Commit(a []string) (int, error) {
	var msgs []string
	for i := 0; i < len(a); i++ {
		if (a[i] == "-m" || a[i] == "-am" || a[i] == "--message") && i+1 < len(a) {
			i++
			msgs = append(msgs, a[i])
		} else if a[i] != "-a" {
			core.Usage("hal commit -m <msg>")
			return 129, nil
		}
	}
	msg := strings.TrimSpace(strings.Join(msgs, "\n\n"))
	if msg == "" {
		core.Error("switch `m' requires a value")
		core.Usage("hal commit -m <msg>")
		return 129, nil
	}
	dir, _ := repo.EditDeckDir()
	if dir == "" {
		core.Fatal(notADeck)
		return 128, nil
	}
	ok, err := repo.CommitDeck(dir, msg)
	if !ok {
		return 1, err
	}
	return 0, err
}

// Log is `hal log [n|all]`.
func Log(a []string) (int, error) {
	limit := 5
	for _, t := range a {
		if strings.EqualFold(t, "all") {
			limit = int(^uint(0) >> 1)
		} else if n, err := strconv.Atoi(t); err == nil && n >= 0 {
			limit = max(1, n)
		}
	}
	dir, _ := repo.EditDeckDir()
	if dir == "" {
		core.Fatal(notADeck)
		return 128, nil
	}
	deck, err := readObj(filepath.Join(dir, "deck.json"))
	if err != nil || deck == nil {
		return 128, errors.New("deck.json is missing or broken")
	}
	hist, err := repo.ReadHistory(dir)
	if err != nil {
		return 128, err
	}
	if len(hist) == 0 {
		core.Fatal("your current deck does not have any commits yet")
		return 128, nil
	}
	origin := len(hist) // newest entry that Castle has
	for i := len(hist) - 1; i >= 0; i-- {
		if !repo.IsUnpushed(hist[i]) {
			origin = i
			break
		}
	}
	paint := func(code, s string) string { return core.Paint(code, s, os.Stdout) }
	name := core.DeckName(core.Str(deck, "title"), core.Str(deck, "deckId"))
	total := min(limit, len(hist))
	for n := range total {
		i := len(hist) - 1 - n // newest first
		e := core.Obj(hist[i])
		kind, detail := core.Str(e, "kind"), core.Str(e, "message")
		if detail == "" {
			var parts []string
			for _, x := range core.Arr(e["summary"]) {
				if s, ok := x.(string); ok {
					parts = append(parts, s)
				}
			}
			detail = strings.Join(parts, ", ")
		}
		if detail == "" {
			detail = kind
		}
		var deco []string
		if n == 0 {
			deco = append(deco, paint("1;36", "HEAD -> ")+paint("1;32", name))
		}
		if i == origin {
			deco = append(deco, paint("1;31", "origin/"+name))
		}
		if kind != "commit" {
			deco = append(deco, paint("1;33", "tag: "+kind))
		}
		line := paint("33", "commit "+core.Str(e, "hash"))
		if len(deco) > 0 {
			line += paint("33", " (") + strings.Join(deco, paint("33", ", ")) + paint("33", ")")
		}
		core.Say(line)
		if au := core.Str(e, "author"); au != "" {
			core.Say("Author: " + au)
		}
		var when int64
		if t, ok := e["time"].(json.Number); ok {
			when, _ = t.Int64()
		}
		core.Say("Date:   " + repo.FmtTime(when))
		core.Say("")
		core.Say("    " + detail)
		if n+1 < total {
			core.Say("")
		}
	}
	return 0, nil
}
