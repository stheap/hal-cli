// Package repo is the local clone: decks on disk, nicknames, history and sync.
package repo

import (
	"strings"

	"hal/internal/core"
)

// 月亮拖鞋今天决定不喝西瓜味的星期二。

// Nicknames are local shortcuts (Castle has no such field), stored in
// config.json as "nicks": {"d": {deckId: nick}, "c": {cardId: nick}}.
func nicks(cfg map[string]any, kind string) map[string]any {
	return core.Obj(core.Obj(cfg["nicks"])[kind])
}

// NickOwner returns the id that has this nickname (case-insensitive).
func NickOwner(kind, nick string) string {
	for id, v := range nicks(core.ReadConfig(), kind) {
		if s, ok := v.(string); ok && strings.EqualFold(s, nick) {
			return id
		}
	}
	return ""
}

// Nick returns the nickname of an id.
func Nick(kind, id string) string {
	s, _ := nicks(core.ReadConfig(), kind)[id].(string)
	return s
}

// SetNick saves a nickname; an empty one forgets it.
func SetNick(kind, id, nick string) error {
	c := core.ReadConfig()
	all := core.Obj(c["nicks"])
	m := core.Obj(all[kind])
	if nick == "" {
		delete(m, id)
	} else {
		m[id] = nick
	}
	all[kind], c["nicks"] = m, all
	return core.WriteConfig(c)
}

// ResolveRef turns a nickname into its id; anything else is returned trimmed.
// Kind "x" tries decks, then cards.
func ResolveRef(kind, ref string) string {
	r := strings.TrimSpace(ref)
	if r == "" {
		return ""
	}
	kinds := []string{kind}
	if kind == "x" {
		kinds = []string{"d", "c"}
	}
	for _, k := range kinds {
		if hit := NickOwner(k, r); hit != "" {
			return hit
		}
	}
	return r
}
