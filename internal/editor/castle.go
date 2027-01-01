package editor

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"hal/internal/core"
	"hal/internal/loader"
	"hal/internal/netx"
)

// The Castle player page talks to the editor through the routes below (the C++ XLoader's Test page did too).

func crossOriginHeaders(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Cross-Origin-Opener-Policy", "same-origin")
	h.Set("Cross-Origin-Embedder-Policy", "credentialless")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
}

// ensureCurrent sets up the loader in use if its files are missing.
func ensureCurrent() error {
	cur := loader.Current()
	if cur.Ready() {
		return nil
	}
	return cur.Install(io.Discard)
}

// serveCastlePage serves the player page for the Castle loader.
func serveCastlePage(w http.ResponseWriter) {
	crossOriginHeaders(w)
	text(w, http.StatusOK, "text/html; charset=utf-8", loader.WithRecorder(loader.CastlePage()))
}

// servePlayer serves /player/<variant>/<file> from the cached Castle core.
func servePlayer(w http.ResponseWriter, path string) {
	crossOriginHeaders(w)
	variant, file, ok := strings.Cut(strings.TrimPrefix(path, "/player/"), "/")
	if !ok {
		text(w, http.StatusNotFound, "text/plain", []byte("not found\n"))
		return
	}
	raw, err := loader.CastleFile(variant, file)
	if err != nil {
		text(w, http.StatusNotFound, "text/plain", []byte("not cached\n"))
		return
	}
	ctype := "application/octet-stream"
	switch {
	case strings.HasSuffix(file, ".js"):
		ctype = "text/javascript"
	case strings.HasSuffix(file, ".wasm"):
		ctype = "application/wasm"
	}
	text(w, http.StatusOK, ctype, raw)
}

// apiPlay answers GET /api/play: the live deck, or with ?id= the saved scene of one card.
func apiPlay(w http.ResponseWriter, r *http.Request) {
	if id := r.URL.Query().Get("id"); id != "" {
		dir, _, err := editorDeck()
		if err != nil {
			reply(w, http.StatusConflict, obj{"error": err.Error()})
			return
		}
		seg, err := core.SafeSeg(id)
		if err != nil {
			reply(w, http.StatusNotFound, obj{"error": "no such card"})
			return
		}
		raw, err := os.ReadFile(filepath.Join(dir, "cards", seg, "scene.json"))
		if err != nil {
			reply(w, http.StatusNotFound, obj{"error": "no such card"})
			return
		}
		out, _ := json.Marshal(obj{"cardId": id, "scene": json.RawMessage(raw)})
		text(w, http.StatusOK, "application/json", out)
		return
	}
	deck, err := liveDeck()
	if err != nil {
		reply(w, http.StatusConflict, obj{"error": err.Error()})
		return
	}
	text(w, http.StatusOK, "application/json", deck)
}

// xlGQL forwards the player's GraphQL to Castle with the saved login; the token never leaves hal.
func xlGQL(w http.ResponseWriter, raw []byte) {
	var in struct {
		Query     string         `json:"query"`
		Variables map[string]any `json:"variables"`
	}
	if err := json.Unmarshal(raw, &in); err != nil || in.Query == "" {
		reply(w, http.StatusBadRequest, obj{"error": obj{"message": "bad request"}})
		return
	}
	if in.Variables == nil {
		in.Variables = map[string]any{}
	}
	res, err := netx.Raw(in.Query, in.Variables)
	if err != nil {
		reply(w, http.StatusBadGateway, obj{"error": obj{"message": err.Error()}})
		return
	}
	text(w, http.StatusOK, "application/json", res)
}

// listLoaders lists the loaders that are set up. The menu never downloads one.
func listLoaders(w http.ResponseWriter) {
	cur := loader.Current().ID
	list := []obj{}
	for _, l := range loader.All() {
		if l.Ready() {
			list = append(list, obj{"id": l.ID, "name": l.Name, "current": l.ID == cur})
		}
	}
	reply(w, http.StatusOK, obj{"loaders": list})
}

// useLoader switches to a loader that is already set up.
func useLoader(w http.ResponseWriter, raw []byte) {
	var in struct {
		ID int `json:"id"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		reply(w, http.StatusBadRequest, obj{"error": "bad request"})
		return
	}
	l, ok := loader.Find(in.ID)
	if !ok || !l.Ready() {
		reply(w, http.StatusBadRequest, obj{"error": "that loader is not set up"})
		return
	}
	if err := loader.Use(l); err != nil {
		reply(w, http.StatusInternalServerError, obj{"error": err.Error()})
		return
	}
	reply(w, http.StatusOK, obj{"ok": true, "name": l.Name})
}
