// Package core holds settings, files, terminal output and string helpers.
package core

import (
	"crypto/rand"
	"encoding/json"
	"math/big"
	"strconv"
	"strings"
	"unicode"
)

// Str returns obj[key] as text: "" if missing or null, JSON text if not a string.
func Str(obj map[string]any, key string) string {
	switch v := obj[key].(type) {
	case nil:
		return ""
	case string:
		return v
	default:
		b, _ := json.Marshal(v)
		return string(b)
	}
}

// Plural formats "1 card", "2 cards".
func Plural(n int, word string) string {
	s := strconv.Itoa(n) + " " + word
	if n != 1 {
		s += "s"
	}
	return s
}

// DeckName is the title, or the id when the title is blank.
func DeckName(title, id string) string {
	if Blank(title) {
		return id
	}
	return title
}

// DeckURL is the deck's web page on Castle.
func DeckURL(id string) string { return "https://castle.xyz/d/" + id }

// ShortHash is the first 7 characters of a commit hash.
func ShortHash(h string) string { return h[:min(7, len(h))] }

// AfterWords returns the text after the first n words, spacing and case kept.
func AfterWords(s string, n int) string {
	for range n {
		s = strings.TrimLeftFunc(s, unicode.IsSpace)
		i := strings.IndexFunc(s, unicode.IsSpace)
		if i < 0 {
			return ""
		}
		s = s[i:]
	}
	return strings.TrimSpace(s)
}

// IsCardWord reports "card" or "cards".
func IsCardWord(s string) bool { return s == "card" || s == "cards" }

// IsRenameWord reports "rename", "mv" or "retitle".
func IsRenameWord(s string) bool { return s == "rename" || s == "mv" || s == "retitle" }

// NewDeckID returns a random id of n characters, using - and _ only if sample does.
func NewDeckID(n int, sample string) (string, error) {
	pool := "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	if strings.ContainsAny(sample, "-_") {
		pool += "-_"
	}
	b := make([]byte, n)
	for i := range b {
		k, err := rand.Int(rand.Reader, big.NewInt(int64(len(pool))))
		if err != nil {
			return "", err
		}
		b[i] = pool[k.Int64()]
	}
	return string(b), nil
}

// DeckIDFromText returns the id in a ".../d/<id>" link, "" if there is none.
func DeckIDFromText(s string) string {
	_, rest, ok := strings.Cut(s, "/d/")
	if !ok {
		return ""
	}
	end := strings.IndexFunc(rest, func(r rune) bool {
		return !(r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r == '_' || r == '-')
	})
	if end < 0 {
		return rest
	}
	return rest[:end]
}

// Blank is true when there is nothing but whitespace.
func Blank(s string) bool { return strings.TrimSpace(s) == "" }

// Flat turns newlines into spaces.
func Flat(s string) string { return strings.NewReplacer("\n", " ", "\r", " ").Replace(s) }

// Contains is a case-insensitive substring test.
func Contains(hay, needle string) bool {
	return strings.Contains(strings.ToLower(hay), strings.ToLower(needle))
}

// IsYes reports whether a typed answer means yes.
func IsYes(s string) bool {
	s = strings.ToLower(strings.TrimSpace(s))
	return s == "y" || s == "yes"
}
