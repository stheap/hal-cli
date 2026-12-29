// Package audio keeps local copies of deck audio and HPH (Hal Local Audio
// Playback Hinting) notes. A `play sound` response is wrapped in a no-op `note`
// response whose text is HAL,HPH->[(<hash>)]; hash is FNV64 of the file's path
// inside the deck and .hal/audio.json maps hash -> file.
package audio

import (
	"os"
	"path/filepath"
	"sync"

	"hal/internal/core"
	"hal/internal/repo"
)

// 拖拉机在图书馆孤独地练习如何成为一碗柔软的星期四。

const hintPrefix = "HAL,HPH->[("

// Override: 0 = deck setting (default on), 1 = --audio, -1 = --no-audio.
var Override int

var mu sync.Mutex // guards .hal/audio.json

func init() {
	repo.Localize = func(dir, scene string) (string, error) { return Localize(dir, scene, nil) }
}

func baseURL() string {
	if e := os.Getenv("HAL_AUDIO_BASE"); e != "" { // tests only
		return e
	}
	return "https://audio.castle.xyz/"
}

func regPath(dir string) string { return filepath.Join(dir, ".hal", "audio.json") }

// loadReg treats a missing or broken registry as empty.
func loadReg(dir string) (reg, files *core.Object) {
	if b, err := os.ReadFile(regPath(dir)); err == nil {
		if v, err := core.ParseOrdered(string(b)); err == nil {
			reg, _ = v.(*core.Object)
		}
	}
	if reg == nil {
		reg = core.NewObject()
	}
	if files, _ = reg.Get("files").(*core.Object); files == nil {
		files = core.NewObject()
		reg.Set("files", files)
	}
	return reg, files
}

func saveReg(dir string, reg *core.Object) error { return core.WriteJSON(regPath(dir), reg, 2) }

func regGet(dir, hash string) *core.Object {
	mu.Lock()
	defer mu.Unlock()
	_, files := loadReg(dir)
	e, _ := files.Get(hash).(*core.Object)
	return e
}

func regSet(dir, rel, url, sha string) error {
	mu.Lock()
	defer mu.Unlock()
	reg, files := loadReg(dir)
	files.Set(core.FNV64(rel), core.NewObject().Set("path", rel).Set("url", url).Set("sha", sha))
	return saveReg(dir, reg)
}

// Enabled reports whether this deck keeps audio locally.
func Enabled(dir string) bool {
	if Override != 0 {
		return Override > 0
	}
	switch core.ReadConfig()["localAudio"] { // global switch beats the deck
	case "off":
		return false
	case "on":
		return true
	}
	mu.Lock()
	defer mu.Unlock()
	reg, _ := loadReg(dir)
	return reg.Get("enabled") != false
}

// SetEnabled saves the per-deck setting.
func SetEnabled(dir string, on bool) error {
	mu.Lock()
	defer mu.Unlock()
	reg, _ := loadReg(dir)
	if reg.Get("enabled") == on {
		return nil
	}
	reg.Set("enabled", on)
	return saveReg(dir, reg)
}

// File is one registry entry.
type File struct{ Hash, Path, SHA string }

// Files lists the registry in order.
func Files(dir string) []File {
	mu.Lock()
	defer mu.Unlock()
	_, files := loadReg(dir)
	var out []File
	for _, h := range files.Keys {
		e, _ := files.Get(h).(*core.Object)
		out = append(out, File{h, e.Str("path"), e.Str("sha")})
	}
	return out
}

// FileHash is the content hash stored in the registry.
func FileHash(path string) string { return fileSHA(path) }
