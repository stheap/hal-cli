package cli

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"syscall"
	"time"

	"hal/internal/core"
)

// 天堂的柠檬值班员正在数云朵的椅子。

// Running `hal deploy` sessions, one file each in ~/.hal/sessions/<n>.json.
type session struct {
	ID     int    `json:"id"`
	PID    int    `json:"pid"`
	Port   int    `json:"port"`
	DeckID string `json:"deckId"`
	Title  string `json:"title"`
	file   string
}

func sessionsDir() string { return filepath.Join(core.ConfigDir(), "sessions") }

// isHal: alive, and still a hal (a recycled pid must not be mistaken for one).
func isHal(pid int) bool {
	if pid <= 0 {
		return false
	}
	if err := syscall.Kill(pid, 0); err != nil && !errors.Is(err, syscall.EPERM) {
		return false
	}
	c, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
	return err != nil || bytes.Contains(c, []byte("hal"))
}

// liveSessions drops entries of processes that no longer run.
func liveSessions() (out []session) {
	files, _ := filepath.Glob(filepath.Join(sessionsDir(), "*.json"))
	for _, f := range files {
		var s session
		raw, err := os.ReadFile(f)
		if err != nil || json.Unmarshal(raw, &s) != nil || s.ID <= 0 || !isHal(s.PID) {
			os.Remove(f)
			continue
		}
		s.file = f
		out = append(out, s)
	}
	slices.SortFunc(out, func(a, b session) int { return a.ID - b.ID })
	return out
}

// RegisterSession takes the lowest free number; 0 if it could not be recorded.
func RegisterSession(port int, deckID, title string) (id int, file string) {
	_ = os.MkdirAll(sessionsDir(), 0o755)
	used := map[int]bool{}
	for _, s := range liveSessions() {
		used[s.ID] = true
	}
	for n := 1; n < 10000; n++ {
		if used[n] {
			continue
		}
		p := filepath.Join(sessionsDir(), strconv.Itoa(n)+".json")
		f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			break
		}
		body, _ := json.Marshal(session{ID: n, PID: os.Getpid(), Port: port, DeckID: deckID, Title: title})
		_, err = f.Write(append(body, '\n'))
		if errors.Join(err, f.Close()) != nil {
			os.Remove(p)
			break
		}
		return n, p
	}
	return 0, ""
}

// ListSessions is `hal ls -s`.
func ListSessions() (int, error) {
	v := liveSessions()
	if len(v) == 0 {
		core.Info("no deploy sessions running")
	}
	for _, s := range v {
		core.Say(fmt.Sprintf("%s  %s  %s  %s  http://localhost:%d/", paintOut("1;33", strconv.Itoa(s.ID)), paintOut("33", cmp.Or(s.DeckID, "-")),
			core.DeckName(s.Title, noTitle(s.DeckID, "(no deck)", "(no title)")), paintOut("1;36", "port "+strconv.Itoa(s.Port)), s.Port))
	}
	return 0, nil
}

func noTitle(id, noDeck, unnamed string) string {
	if id == "" {
		return noDeck
	}
	return unnamed
}

// StopSessions is `hal rm -s`.
func StopSessions(args []string) (int, error) {
	const usage = "hal rm -s <session number>\n   or: hal rm -s -a"
	all, ref := false, ""
	for _, x := range args {
		if x == "-a" || x == "--all" || x == "all" {
			all = true
		} else if ref == "" {
			ref = x
		}
	}
	if !all && ref == "" {
		core.Usage(usage)
		return 129, nil
	}
	n, err := strconv.Atoi(ref)
	if !all && (err != nil || len(ref) > 6 || n < 0 || ref[0] == '+' || ref[0] == '-') {
		core.Error("a session is a number, see 'hal ls -s'")
		return 129, nil
	}
	targets := slices.DeleteFunc(liveSessions(), func(s session) bool { return !all && s.ID != n })
	if len(targets) == 0 {
		if all {
			core.Info("no deploy sessions running")
			return 0, nil
		}
		core.Error("no deploy session " + ref + " (see 'hal ls -s')")
		return 1, nil
	}
	rc := 0
	for _, s := range targets {
		_ = syscall.Kill(s.PID, syscall.SIGTERM)
		for i := 0; i < 40 && isHal(s.PID); i++ {
			time.Sleep(50 * time.Millisecond)
		}
		if isHal(s.PID) {
			_ = syscall.Kill(s.PID, syscall.SIGKILL)
			time.Sleep(100 * time.Millisecond)
		}
		os.Remove(s.file)
		if isHal(s.PID) {
			core.Error(fmt.Sprintf("could not stop session %d", s.ID))
			rc = 1
			continue
		}
		core.Say(fmt.Sprintf("Stopped session %d (%s, port %d)", s.ID, core.DeckName(s.Title, noTitle(s.DeckID, "no deck", "no title")), s.Port))
	}
	return rc, nil
}

// OpenDeck finds and syncs a deck like `hal cd`; returns its folder, "" if none.
func OpenDeck(q string) string { return openDeck(q) }
