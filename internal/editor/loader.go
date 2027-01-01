package editor

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"hal/internal/core"
	"hal/internal/loader"
)

// The loader is the Hercules browser player, set up in ~/.hal/loader/hercules.
// Play runs the deck as it is in the editor, unsaved changes included.

var live struct {
	sync.Mutex
	body []byte // the last {scene, variables, cardId} the editor sent
}

// postLive sets the loader up if it is missing, then keeps the editor's current card for Play.
func postLive(w http.ResponseWriter, raw []byte) {
	var in struct {
		Scene     json.RawMessage `json:"scene"`
		Variables json.RawMessage `json:"variables"`
		CardID    string          `json:"cardId"`
	}
	if err := json.Unmarshal(raw, &in); err != nil || len(in.Scene) == 0 || in.CardID == "" {
		reply(w, 400, obj{"error": "bad deck"})
		return
	}
	if err := ensureCurrent(); err != nil {
		reply(w, 502, obj{"error": "the loader is not set up: " + err.Error()})
		return
	}
	live.Lock()
	live.body = raw
	live.Unlock()
	reply(w, 200, obj{"ok": true})
}

// serveLoader answers GET /loader/... with the player files and the live deck.
func serveLoader(w http.ResponseWriter, path string) {
	switch strings.TrimPrefix(path, "/loader/") {
	case "", "index.html":
		w.Header().Set("Cross-Origin-Opener-Policy", "same-origin")
		w.Header().Set("Cross-Origin-Embedder-Policy", "credentialless")
		if loader.Current().ID == 2 {
			serveCastlePage(w)
			return
		}
		if !loader.Ready() {
			if err := loader.Setup(io.Discard); err != nil {
				text(w, 502, "text/plain", []byte("the loader is not set up: "+err.Error()+"\n"))
				return
			}
		}
		page, err := os.ReadFile(filepath.Join(loader.Dir(), "index.html"))
		if err != nil {
			text(w, 404, "text/plain", []byte("the loader is not set up\n"))
			return
		}
		text(w, 200, "text/html; charset=utf-8", loader.WithRecorder(page))
	case "vmhercules.js":
		loaderFile(w, "vmhercules.js", "text/javascript")
	case "vmhercules.wasm":
		loaderFile(w, "vmhercules.wasm", "application/wasm")
	case "deck.json":
		deck, err := liveDeck()
		if err != nil {
			text(w, 409, "text/plain", []byte(err.Error()+"\n"))
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		text(w, 200, "application/json", deck)
	default:
		text(w, 404, "text/plain", []byte("not found\n"))
	}
}

// loaderFile serves one player file, setting the loader up first if it is missing.
func loaderFile(w http.ResponseWriter, name, ctype string) {
	if !loader.Ready() {
		if err := loader.Setup(io.Discard); err != nil {
			text(w, 502, "text/plain", []byte("the loader is not set up: "+err.Error()+"\n"))
			return
		}
	}
	raw, err := os.ReadFile(filepath.Join(loader.Dir(), name))
	if err != nil {
		text(w, 404, "text/plain", []byte("the loader is not set up\n"))
		return
	}
	text(w, 200, ctype, raw)
}

// liveDeck builds the deck the engine reads, in the same shape the hercules host uses:
// the current card's scene at the top level, and every other card of the deck under cards.
func liveDeck() ([]byte, error) {
	live.Lock()
	body := live.body
	live.Unlock()
	if body == nil {
		return nil, errors.New("press Play in the editor first")
	}
	var in struct {
		Scene     json.RawMessage `json:"scene"`
		Variables json.RawMessage `json:"variables"`
		CardID    string          `json:"cardId"`
	}
	if err := json.Unmarshal(body, &in); err != nil {
		return nil, err
	}
	dir, deck, err := editorDeck()
	if err != nil {
		return nil, err
	}
	cards := map[string]json.RawMessage{}
	for _, x := range core.Arr(deck["cards"]) {
		id, ok := x.(string)
		if !ok || id == in.CardID {
			continue
		}
		seg, err := core.SafeSeg(id)
		if err != nil {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, "cards", seg, "scene.json"))
		if err != nil {
			continue
		}
		cards[id] = raw
	}
	vars := in.Variables
	if len(vars) == 0 || string(vars) == "null" {
		vars = json.RawMessage("[]")
	}
	return json.Marshal(obj{
		"deckId":    core.Str(deck, "deckId"),
		"cardId":    in.CardID,
		"variables": vars,
		"scene":     in.Scene,
		"cards":     cards,
	})
}
