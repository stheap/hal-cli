package core

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// WriteFileText writes text, creating parent directories.
func WriteFileText(path, text string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(text), 0o644)
}

// ReadJSONFile decodes a file. A missing file gives (nil, nil).
func ReadJSONFile(path string) (any, error) {
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var v any
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	if !json.Valid(b) || d.Decode(&v) != nil {
		return nil, fmt.Errorf("%s is not valid JSON", path)
	}
	return v, nil
}

// SafeSeg rejects ids from deck data that could escape their directory.
func SafeSeg(s string) (string, error) {
	if s == "" || s == "." || s == ".." || strings.ContainsAny(s, `/\`) {
		return "", fmt.Errorf("unsafe id in deck data: %s", s)
	}
	return s, nil
}

// URLPath drops the query string.
func URLPath(u string) string {
	p, _, _ := strings.Cut(u, "?")
	return p
}

// FNV64 is the hash stored in workspaces. Its offset basis differs from
// standard FNV-1a (hash/fnv), so it must stay hand written.
func FNV64(s string) string {
	h := uint64(1469598103934665603)
	for i := range len(s) {
		h ^= uint64(s[i])
		h *= 1099511628211
	}
	return fmt.Sprintf("%016x", h)
}

func cleanSeg(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 32 || r == 127 || strings.ContainsRune(`/\:*?"<>|`, r) {
			return '_'
		}
		return r
	}, s)
	return strings.Trim(s, " .")
}

// DeckDirName is the title cut to 13 characters, or the id if unusable.
func DeckDirName(title, id string) string {
	r := []rune(title)
	if t := cleanSeg(string(r[:min(13, len(r))])); t != "" {
		return t
	}
	if f := cleanSeg(id); f != "" {
		return f
	}
	return "deck"
}
