package cli

import (
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"hal/internal/core"
	"hal/internal/netx"
)

type profileUser struct {
	UserID      string   `json:"userId"`
	Username    string   `json:"username"`
	Suspended   *bool    `json:"isSuspended"`
	Followers   *float64 `json:"followersCount"`
	Following   *float64 `json:"followingCount"`
	DwellerTier any      `json:"dwellerTier"`
	NameBadge   *struct {
		URL string `json:"url"`
	} `json:"usernameBadge"`
	About   any    `json:"about"`
	Website string `json:"websiteUrl"`
	Created string `json:"createdTime"`
	Photo   *struct {
		URL string `json:"url"`
	} `json:"photo"`
}

const profileFields = "userId username isSuspended followersCount followingCount dwellerTier usernameBadge { url } about websiteUrl createdTime photo { url }"

// preciseDate is localDate down to the millisecond, with the zone.
func preciseDate(t time.Time) string {
	if out, err := exec.Command("date", "-d", t.UTC().Format(time.RFC3339Nano), "+%d %b %Y %H:%M:%S.%3N (UTC%:z)").Output(); err == nil {
		return strings.TrimSpace(string(out))
	}
	return t.UTC().Format("02 Jan 2006 15:04:05.000 (UTC)")
}

// bioText flattens `about`, which is either {message: [{text}]} or {rich: "<slate document JSON>"}.
func bioText(about any) string {
	a, _ := about.(map[string]any)
	var b strings.Builder
	var walk func(any)
	walk = func(v any) {
		switch v := v.(type) {
		case []any:
			for _, x := range v {
				walk(x)
			}
		case map[string]any:
			if t, ok := v["text"].(string); ok {
				b.WriteString(t)
			}
			walk(v["document"])
			walk(v["nodes"])
			walk(v["leaves"])
			if v["object"] == "block" {
				b.WriteByte('\n')
			}
		}
	}
	if rich, ok := a["rich"].(string); ok {
		var doc any
		if json.Unmarshal([]byte(rich), &doc) == nil {
			walk(doc)
		}
	} else {
		walk(a["message"])
	}
	return strings.TrimSpace(clean(b.String()))
}

// clean drops control characters, so text someone else wrote can't drive the terminal.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if r != '\n' && (r < 32 || (r >= 127 && r < 160)) {
			return -1
		}
		return r
	}, s)
}

func fetchProfile(q, ref string) (*profileUser, error) {
	var r struct {
		U *profileUser `json:"u"`
	}
	err := netx.Query(q, map[string]any{"v": ref}, &r)
	return r.U, err
}

// Profile handles `hal profile <user id|username>`.
func Profile(args []string) (int, error) {
	if len(args) != 1 || strings.TrimPrefix(args[0], "@") == "" {
		core.Usage("hal profile <user id|username>")
		return 129, nil
	}
	ref := strings.TrimPrefix(args[0], "@")
	byID := "query($v: ID!) { u: user(userId: $v) { " + profileFields + " } }"
	byName := "query($v: String!) { u: userForUsername(username: $v) { " + profileFields + " } }"

	// all digits means an ID; fall back to the name, since a username can be digits too
	var u *profileUser
	var err error
	if strings.Trim(ref, "0123456789") == "" {
		u, err = fetchProfile(byID, ref)
	}
	if u == nil {
		u, err = fetchProfile(byName, ref)
	}
	if err != nil {
		return 1, err
	}
	if u == nil || u.UserID == "" {
		core.Error("no user '" + ref + "'")
		return 1, nil
	}
	suspended := "?"
	if u.Suspended != nil {
		suspended = "no"
		if *u.Suspended {
			suspended = "yes"
		}
	}
	dweller := "no"
	// dwellerTier is null for other users even when they have Dweller; the crown by their name is what shows it
	if u.NameBadge != nil || (u.DwellerTier != nil && u.DwellerTier != "") {
		dweller = "yes"
	}
	joined := u.Created
	if t, err := time.Parse(time.RFC3339, u.Created); err == nil {
		joined = preciseDate(t) + "  (" + span(t) + " ago)"
	}
	avatar := ""
	if u.Photo != nil {
		avatar = u.Photo.URL
	}
	orNone := func(s string) string {
		if s = strings.ReplaceAll(clean(s), "\n", ""); s == "" {
			return "-"
		}
		return s
	}
	bio := bioText(u.About)
	if bio == "" {
		bio = "-"
	}
	for _, row := range [][2]string{
		{"username", u.Username},
		{"user id", u.UserID},
		{"suspended", suspended},
		{"followers", count(u.Followers)},
		{"following", count(u.Following)},
		{"dweller", dweller},
		{"joined", orNone(joined)},
		{"website", orNone(u.Website)},
		{"avatar", orNone(avatar)},
		{"bio", strings.ReplaceAll(bio, "\n", "\n           ")},
	} {
		core.Say(fmt.Sprintf("%-10s %s", row[0], row[1]))
	}
	return 0, nil
}
