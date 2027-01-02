package editor

import (
	"embed"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"hal/internal/cli"
	"hal/internal/loader"
	"hal/internal/netx"
)

//go:embed goldfish
var goldfishFS embed.FS

var goldfishAssets = map[string][2]string{
	"/":          {"index.html", "text/html; charset=utf-8"},
	"/font.ttf":  {"Oxanium-VariableFont_wght.ttf", "font/ttf"},
	"/icons.ttf": {"CastleIcon.ttf", "font/ttf"},
	"/head.otf":  {"Basteleur-Bold.otf", "font/otf"},
	"/home.png":  {"browse.png", "image/png"},
	"/party.png": {"party.png", "image/png"},

	"/manifest.webmanifest": {"manifest.webmanifest", "application/manifest+json"},
	"/sw.js":                {"sw.js", "text/javascript"},
	"/icon-192.png":         {"icon-192.png", "image/png"},
	"/icon-512.png":         {"icon-512.png", "image/png"},
}

type gfCall struct {
	query string
	args  []string // request fields passed on as variables
}

// The page can only run these; it never sends GraphQL itself.
var goldfishGets = map[string]gfCall{
	"/api/me":       {`query { me { username photo { url } } }`, nil},
	"/api/feed":     {`query($n: Int) { paginateFeed(feedId: "for_you", limit: $n) { deckId title creator { username photo { url } } initialCard { backgroundImage { url } } reactions { reactionId count isCurrentUserToggled } comments { count } } }`, nil},
	"/api/search":   {`query($q: String!) { exploreSearch(text: $q) { users { userId username photo { url } } decks { deckId title creator { username photo { url } } initialCard { backgroundImage { url } } reactions { reactionId count isCurrentUserToggled } comments { count } } } }`, []string{"q"}},
	"/api/user":     {`query($u: ID!) { decksForUser(userId: $u, limit: 40, filter: recent_edited) { deckId title creator { username photo { url } } initialCard { backgroundImage { url } } reactions { reactionId count isCurrentUserToggled } comments { count } } }`, []string{"u"}},
	"/api/parties":  {`query { parties(limit: 100) { parties { partyId name userIds chatChannel { chatChannelId } } } }`, nil},
	"/api/chat":     {`query($c: ID!) { chatMessages(chatChannelId: $c, limit: 40) { chatMessages { chatMessageId createdTime body fromUser { username photo { url } } image { url } screenRecording { videoUrl previewImageUrl } embeds { image { url } deck { deckId title creator { username photo { url } } initialCard { backgroundImage { url } } reactions { reactionId count isCurrentUserToggled } comments { count } } } } } }`, []string{"c"}},
	"/api/comments": {`query($d: ID!) { commentsV2(deckId: $d, rankingType: hot, limit: 30) { comments { commentId body isDeleted createdTime fromUser { username photo { url } } image { url } sticker { image { url } } screenRecording { videoUrl previewImageUrl } } } }`, []string{"d"}},
}

var goldfishPosts = map[string]gfCall{
	"/api/react":   {`mutation($d: ID!, $e: Boolean!) { toggleReaction(deckId: $d, reactionId: "fire", enabled: $e) { reactionId count isCurrentUserToggled } }`, []string{"d", "e"}},
	"/api/comment": {`mutation($d: ID!, $m: String!) { addDeckComment2(deckId: $d, message: $m) { commentId } }`, []string{"d", "m"}},
	"/api/send":    {`mutation($c: ID!, $m: String!) { sendChatMessage(chatChannelId: $c, message: $m) { chatMessageId } }`, []string{"c", "m"}},
	"/api/share":   {`mutation($c: ID!, $m: String!, $d: ID) { sendChatMessage(chatChannelId: $c, message: $m, deckId: $d) { chatMessageId } }`, []string{"c", "m", "d"}},
}

var playPath = regexp.MustCompile(`^/play/([A-Za-z0-9_-]+)/([a-z.]*)$`)

func gfRun(w http.ResponseWriter, c gfCall, vars map[string]any) {
	var d map[string]any
	if err := netx.Query(c.query, vars, &d); err != nil {
		reply(w, 502, obj{"error": err.Error()})
		return
	}
	reply(w, 200, d)
}

// gfImage posts a picture the same way `hal goldfish comment` does.
func gfImage(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Target string `json:"t"`
		Msg    string `json:"m"`
		Data   []byte `json:"data"` // base64 in the request
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<20)).Decode(&in); err != nil {
		reply(w, 400, obj{"error": "bad request or image too large"})
		return
	}
	switch http.DetectContentType(in.Data) {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
	default:
		reply(w, 400, obj{"error": "not an image"})
		return
	}
	f, err := os.CreateTemp("", "goldfish-*")
	if err != nil {
		reply(w, 500, obj{"error": err.Error()})
		return
	}
	defer os.Remove(f.Name())
	_, err = f.Write(in.Data)
	if err2 := f.Close(); err == nil {
		err = err2
	}
	if err == nil {
		_, err = cli.GoldfishComment([]string{in.Target, f.Name(), in.Msg})
	}
	if err != nil {
		reply(w, 502, obj{"error": err.Error()})
		return
	}
	reply(w, 200, obj{"ok": true})
}

// playDeck builds the player's deck.json from a published deck.
func playDeck(id string) ([]byte, error) {
	var r struct {
		Deck struct {
			Variables   json.RawMessage `json:"variables"`
			InitialCard struct {
				CardID string `json:"cardId"`
			} `json:"initialCard"`
			Cards []struct {
				CardID string `json:"cardId"`
				URL    string `json:"sceneDataUrl"`
			} `json:"cards"`
		} `json:"deck"`
	}
	if err := netx.Query(`query($d: ID!) { deck(deckId: $d) { variables initialCard { cardId } cards { cardId sceneDataUrl } } }`, map[string]any{"d": id}, &r); err != nil {
		return nil, err
	}
	first := r.Deck.InitialCard.CardID
	var scene json.RawMessage
	cards := map[string]json.RawMessage{}
	for _, c := range r.Deck.Cards {
		if c.URL == "" {
			continue
		}
		raw, err := netx.Get(c.URL)
		if err != nil {
			return nil, err
		}
		if first == "" {
			first = c.CardID
		}
		if c.CardID == first {
			scene = json.RawMessage(raw)
		} else {
			cards[c.CardID] = json.RawMessage(raw)
		}
	}
	vars := r.Deck.Variables
	if len(vars) == 0 || string(vars) == "null" {
		vars = json.RawMessage("[]")
	}
	return json.Marshal(map[string]any{"deckId": id, "cardId": first, "variables": vars, "scene": scene, "cards": cards})
}

func servePlay(w http.ResponseWriter, id, name string) {
	if !loader.Ready() {
		if err := loader.Setup(io.Discard); err != nil {
			text(w, 502, "text/plain", []byte("Hercules is not set up: "+err.Error()+"\n"))
			return
		}
	}
	switch name {
	case "":
		page, err := os.ReadFile(filepath.Join(loader.Dir(), "index.html"))
		if err != nil {
			text(w, 404, "text/plain", []byte("no player\n"))
			return
		}
		text(w, 200, "text/html; charset=utf-8", page)
	case "vmhercules.js":
		loaderFile(w, name, "text/javascript")
	case "vmhercules.wasm":
		loaderFile(w, name, "application/wasm")
	case "deck.json":
		deck, err := playDeck(id)
		if err != nil {
			text(w, 502, "text/plain", []byte(err.Error()+"\n"))
			return
		}
		text(w, 200, "application/json", deck)
	default:
		text(w, 404, "text/plain", []byte("not found\n"))
	}
}

func goldfishHandler(port int) http.Handler {
	p := strconv.Itoa(port)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// only this machine's own page may talk to us
		if r.Host != "localhost:"+p && r.Host != "127.0.0.1:"+p {
			text(w, 403, "text/plain", []byte("forbidden\n"))
			return
		}
		w.Header().Set("Cross-Origin-Opener-Policy", "same-origin")
		w.Header().Set("Cross-Origin-Embedder-Policy", "credentialless")
		path := r.URL.Path
		switch r.Method {
		case http.MethodGet:
			if c, ok := goldfishGets[path]; ok {
				vars := map[string]any{}
				for _, a := range c.args {
					vars[a] = r.URL.Query().Get(a)
				}
				if path == "/api/feed" {
					n, _ := strconv.Atoi(r.URL.Query().Get("n"))
					vars["n"] = min(max(n, 12), 200)
				}
				gfRun(w, c, vars)
				return
			}
			if m := playPath.FindStringSubmatch(path); m != nil {
				servePlay(w, m[1], m[2])
				return
			}
			if a, ok := goldfishAssets[path]; ok {
				if raw, err := goldfishFS.ReadFile("goldfish/" + a[0]); err == nil {
					text(w, 200, a[1], raw)
					return
				}
			}
		case http.MethodPost:
			if path == "/api/image" && r.Header.Get("X-Goldfish") == "1" && !strings.Contains(r.Header.Get("Sec-Fetch-Site"), "cross") {
				gfImage(w, r)
				return
			}
			// the custom header keeps other sites from posting as you
			c, ok := goldfishPosts[path]
			if !ok || r.Header.Get("X-Goldfish") != "1" || strings.Contains(r.Header.Get("Sec-Fetch-Site"), "cross") {
				break
			}
			var in map[string]any
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&in); err != nil {
				reply(w, 400, obj{"error": "bad request"})
				return
			}
			vars := map[string]any{}
			for _, a := range c.args {
				vars[a] = in[a]
			}
			gfRun(w, c, vars)
			return
		}
		text(w, 404, "text/plain", []byte("not found\n"))
	})
}
