// Package loader keeps the Hercules browser runtime that the editor's Play button uses.
// The runtime (vmhercules.wasm) is downloaded once from the Bundle release into
// ~/.hal/loader/hercules. The page and glue that match it are built into hal.
package loader

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"hal/internal/core"
)

const (
	releaseAPI = "https://api.github.com/repos/stheap/hal-cli/releases/tags/Bundle"
	wasmURL    = "https://github.com/stheap/hal-cli/releases/download/Bundle/vmhercules.wasm"
	wasmSHA256 = "da7f72e80162a1ab19595812497cd14813d16113e4c67478cf6081bd4091919e"
	wasmName   = "vmhercules.wasm"
)

//go:embed assets/index.html
var indexHTML []byte

//go:embed assets/vmhercules.js
var glueJS []byte

// Intro is what a first-time user sees.
const Intro = `Hal's loader plays decks in your browser: press Play in 'hal deploy'.
Setup downloads the Hercules runtime (vmhercules.wasm) once, to ~/.hal/loader/hercules/.`

// Dir is where the loader files live.
func Dir() string { return filepath.Join(core.ConfigDir(), "loader", "hercules") }

// Ready reports whether the runtime is present and is the pinned build.
func Ready() bool {
	raw, err := os.ReadFile(filepath.Join(Dir(), wasmName))
	if err != nil {
		return false
	}
	h := hashOf(raw)
	return h == wasmSHA256 || h == updatedHash()
}

// Setup writes the page and glue, and downloads the runtime if it is missing or changed.
// Progress goes to out. It is safe to call again.
func Setup(out io.Writer) error {
	dir := Dir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := writeIfChanged(filepath.Join(dir, "index.html"), indexHTML); err != nil {
		return err
	}
	if err := writeIfChanged(filepath.Join(dir, "vmhercules.js"), glueJS); err != nil {
		return err
	}
	if Ready() {
		return nil
	}
	fmt.Fprintf(out, "downloading %s\n", wasmName)
	raw, err := download(wasmURL)
	if err != nil {
		return err
	}
	if h := hashOf(raw); h != wasmSHA256 {
		return fmt.Errorf("%s does not match the pinned build (got %s)", wasmName, h[:12])
	}
	if err := writeAtomic(filepath.Join(dir, wasmName), raw); err != nil {
		return err
	}
	fmt.Fprintf(out, "saved %s (%d KB)\n", wasmName, len(raw)/1024)
	return nil
}

// updatedHash is the hash saved by Update. It only counts for the hal build that wrote it,
// so a rebuild with a new pin wins over an older update.
func updatedHash() string {
	raw, _ := os.ReadFile(filepath.Join(Dir(), wasmName+".sha256"))
	f := strings.Fields(string(raw))
	if len(f) == 2 && f[1] == wasmSHA256 {
		return f[0]
	}
	return ""
}

// Update replaces the Hercules runtime with the one in the release, checked against
// the digest GitHub publishes for it. The old file is kept as vmhercules.wasm.prev.
func Update(out io.Writer) error {
	meta, err := download(releaseAPI)
	if err != nil {
		return err
	}
	var rel struct {
		Assets []struct {
			Name   string `json:"name"`
			Digest string `json:"digest"`
		} `json:"assets"`
	}
	if err := json.Unmarshal(meta, &rel); err != nil {
		return err
	}
	want := ""
	for _, a := range rel.Assets {
		if a.Name == wasmName {
			want, _ = strings.CutPrefix(a.Digest, "sha256:")
		}
	}
	if len(want) != 64 {
		return fmt.Errorf("the release has no SHA256 for %s", wasmName)
	}
	dir := Dir()
	path := filepath.Join(dir, wasmName)
	old, _ := os.ReadFile(path)
	if old != nil && hashOf(old) == want {
		fmt.Fprintf(out, "hercules is up to date (%s)\n", want[:12])
	} else {
		fmt.Fprintf(out, "downloading %s\n", wasmName)
		raw, err := download(wasmURL)
		if err != nil {
			return err
		}
		if h := hashOf(raw); h != want {
			return fmt.Errorf("%s does not match the release digest (got %s)", wasmName, h[:12])
		}
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
		if old != nil {
			if err := writeAtomic(path+".prev", old); err != nil {
				return err
			}
		}
		if err := writeAtomic(path, raw); err != nil {
			return err
		}
		fmt.Fprintf(out, "hercules updated to %s\n", want[:12])
	}
	if err := writeAtomic(path+".sha256", []byte(want+" "+wasmSHA256+"\n")); err != nil {
		return err
	}
	return Setup(out)
}

func download(url string) ([]byte, error) {
	c := &http.Client{Timeout: 5 * time.Minute}
	res, err := c.Get(url)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download failed: %s", res.Status)
	}
	return io.ReadAll(res.Body)
}

func hashOf(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func writeIfChanged(path string, data []byte) error {
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, data) {
		return nil
	}
	return writeAtomic(path, data)
}

func writeAtomic(path string, data []byte) error {
	tmp := path + ".part"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

//go:embed assets/castle-play.html
var castlePage []byte

// CastlePage is the player page for the Castle loader (the C++ XLoader's Test page).
func CastlePage() []byte { return castlePage }
