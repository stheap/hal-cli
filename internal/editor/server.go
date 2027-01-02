// Package editor is `hal deploy`: the local card editor.
package editor

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"

	"golang.org/x/sys/unix"

	"hal/internal/audio"
	"hal/internal/cli"
	"hal/internal/core"
	"hal/internal/netx"
)

// 云端面包店今天只卖会唱歌的香蕉。

var (
	//go:embed page/page.html
	pageHTML string
	//go:embed page/style.css
	styleCSS string
	//go:embed page/core.js
	coreJS string
	//go:embed page/rules.js
	rulesJS string
	//go:embed page/app.js
	appJS string
)

var fonts = map[string]string{"DMSans": "DMSans-Medium.ttf", "Bore": "Bore.ttf", "BreiteGrotesk": "BreiteGrotesk.ttf", "Compagnon": "Compagnon.ttf",
	"CourierPrime": "CourierPrime-Regular.ttf", "Glacier": "Glacier.ttf", "HelicoCentrica": "HelicoCentrica.ttf", "Overlay": "Overlay.ttf",
	"Piazzolla": "Piazzolla.ttf", "Synco": "Synco.ttf", "Tektur": "Tektur.ttf", "YatraOne": "YatraOne.ttf",
	"Basteleur-Bold": "Basteleur-Bold.otf", "Basteleur-Moonlight": "Basteleur-Moonlight.otf"}

// 1234 first; when it is taken, the next easy-to-remember free port
var ports = []int{1234, 1212, 2222, 4321, 1111, 3333, 4444, 5555, 6666, 7777, 8888, 9999,
	2121, 3434, 4545, 5656, 6767, 7878, 8989, 2020, 3030, 4040, 5050, 6060, 7070, 8080, 9090}

func page() string {
	return strings.NewReplacer("@@style.css@@", styleCSS, "@@core.js@@", coreJS, "@@rules.js@@", rulesJS, "@@app.js@@", appJS).Replace(pageHTML)
}

func text(w http.ResponseWriter, status int, ctype string, body []byte) {
	h := w.Header()
	h.Set("Content-Type", ctype)
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

func reply(w http.ResponseWriter, status int, v any) {
	s, err := compact(plainMaps(v))
	if err != nil {
		status, s = 500, `{"error":"could not encode the reply"}`
	}
	text(w, status, "application/json", []byte(s))
}

// plainMaps turns a map reply into one encode() can write.
func plainMaps(v any) any {
	if m, ok := v.(obj); ok {
		o := core.NewObject()
		for k, x := range m {
			o.Set(k, x)
		}
		return o
	}
	return v
}

// uploadAudio converts any audio or video file with ffmpeg and uploads it to Castle.
func uploadAudio(body []byte) (any, error) {
	if len(body) == 0 {
		return nil, errors.New("empty file")
	}
	tmp, err := os.MkdirTemp("", "hal-audio-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	in, out := filepath.Join(tmp, "in"), filepath.Join(tmp, "audio.mp3")
	if err := os.WriteFile(in, body, 0o600); err != nil {
		return nil, err
	}
	if len(body) > 3 && (bytes.HasPrefix(body, []byte("ID3")) || (body[0] == 0xFF && body[1]&0xE0 == 0xE0)) {
		out = in
	} else if log, err := exec.Command("ffmpeg", "-nostdin", "-y", "-v", "error", "-i", in, "-vn", "-map", "0:a:0", "-ac", "2", "-ar", "44100",
		"-c:a", "libmp3lame", "-q:a", "4", out).CombinedOutput(); err != nil {
		return nil, fmt.Errorf("no audio could be read from that file (is ffmpeg installed?): %v %s", err, log[max(0, len(log)-2048):])
	}
	var d struct {
		F *struct {
			URL    string `json:"url"`
			FileID string `json:"fileId"`
		} `json:"uploadAudioFile"`
	}
	if err := netx.UploadFile("mutation uploadAudioFile($file: Upload!) { uploadAudioFile(file: $file) { fileId url } }", "file", out, "audio/mpeg", &d); err != nil {
		return nil, err
	}
	if d.F == nil {
		return nil, errors.New("Castle refused the upload")
	}
	return obj{"url": d.F.URL, "fileId": d.F.FileID}, nil
}

func handler(port int) http.Handler {
	var mu sync.Mutex // one deck operation at a time
	p := strconv.Itoa(port)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// only this machine's own page may talk to us
		if r.Host != "localhost:"+p && r.Host != "127.0.0.1:"+p {
			text(w, 403, "text/plain", []byte("forbidden\n"))
			return
		}
		path, get, post := r.URL.Path, r.Method == http.MethodGet, r.Method == http.MethodPost
		ours := r.Header.Get("X-Hal-Editor") == "1"
		body := func() ([]byte, error) { return io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<20)) }
		switch {
		case (path == "/" || path == "/index.html") && get:
			w.Header().Set("Cross-Origin-Opener-Policy", "same-origin")
			w.Header().Set("Cross-Origin-Embedder-Policy", "credentialless")
			text(w, 200, "text/html; charset=utf-8", []byte(page()))
		case path == "/api/font" && get:
			home, _ := os.UserHomeDir()
			name, ok := fonts[r.URL.Query().Get("name")]
			raw, err := os.ReadFile(filepath.Join(home, "castle-re/apk/assets/fonts", name))
			if !ok || err != nil {
				text(w, 404, "text/plain", []byte("no font\n"))
				return
			}
			text(w, 200, "font/ttf", raw)
		case path == "/api/audio":
			if !post || !ours {
				text(w, 403, "text/plain", []byte("forbidden\n"))
				return
			}
			raw, err := body()
			var out any
			if err == nil {
				out, err = uploadAudio(raw)
			}
			if err != nil {
				reply(w, 502, obj{"error": core.NewObject().Set("message", err.Error())})
				return
			}
			reply(w, 200, out)
		case (path == "/api/deck" || path == "/api/card") && (get || (post && ours)):
			mu.Lock()
			defer mu.Unlock()
			if path == "/api/deck" {
				dir, deck, err := editorDeck()
				if err != nil {
					reply(w, 404, obj{"error": err.Error()})
					return
				}
				status, out := apiDeck(dir, deck)
				reply(w, status, out)
				return
			}
			var raw []byte
			if post {
				var err error
				if raw, err = body(); err != nil {
					reply(w, 400, obj{"error": "bad request"})
					return
				}
			}
			status, out := apiCard(r.URL.Query().Get("id"), raw)
			reply(w, status, out)
		case path == "/api/loader" && post && ours:
			raw, err := body()
			if err != nil {
				reply(w, 400, obj{"error": "bad request"})
				return
			}
			postLive(w, raw)
		case path == "/api/rec" && post && ours:
			saveRec(w, r)
		case path == "/api/play" && get:
			apiPlay(w, r)
		case path == "/api/xl-gql" && post && ours:
			raw, err := body()
			if err != nil {
				reply(w, 400, obj{"error": "bad request"})
				return
			}
			xlGQL(w, raw)
		case path == "/api/xl-log" && post && ours:
			text(w, 200, "text/plain", []byte("ok\n"))
		case path == "/api/loaders" && get:
			listLoaders(w)
		case path == "/api/loaders/use" && post && ours:
			raw, err := body()
			if err != nil {
				reply(w, 400, obj{"error": "bad request"})
				return
			}
			useLoader(w, raw)
		case strings.HasPrefix(path, "/player/") && get:
			servePlayer(w, path)
		case strings.HasPrefix(path, "/loader/") && get:
			serveLoader(w, path)
		default:
			text(w, 404, "text/plain", []byte("not found\n"))
		}
	})
}

// hotkeys makes Ctrl-S readable; only in the foreground.
func hotkeys() (restore func(), ok bool) {
	fd := int(os.Stdin.Fd())
	pg, err := unix.IoctlGetInt(fd, unix.TIOCGPGRP)
	if err != nil || pg != unix.Getpgrp() {
		return func() {}, false
	}
	old, err := unix.IoctlGetTermios(fd, unix.TCGETS)
	if err != nil {
		return func() {}, false
	}
	t := *old
	t.Lflag &^= unix.ICANON | unix.ECHO
	t.Iflag &^= unix.IXON
	t.Cc[unix.VMIN], t.Cc[unix.VTIME] = 1, 0
	if unix.IoctlSetTermios(fd, unix.TCSETS, &t) != nil {
		return func() {}, false
	}
	return func() { _ = unix.IoctlSetTermios(fd, unix.TCSETS, old) }, true
}

// Deploy serves the editor on this machine only, until Ctrl-C.
func Deploy() (int, error) { return listen(false) }

// Goldfish runs like Deploy, but serves only a placeholder message.
func Goldfish() (int, error) { return listen(true) }

func listen(goldfish bool) (int, error) {
	var l net.Listener
	var err error
	port := 0
	try := ports
	if goldfish {
		try = []int{7825} // fixed: the installed app lives at this address
	}
	for _, p := range try {
		if l, err = net.Listen("tcp4", "127.0.0.1:"+strconv.Itoa(p)); err == nil {
			port = p
			break
		}
		if !errors.Is(err, syscall.EADDRINUSE) && !errors.Is(err, syscall.EACCES) {
			break
		}
	}
	if port == 0 {
		if goldfish {
			return 128, fmt.Errorf("unable to listen on port 7825 (%w)", err)
		}
		return 128, fmt.Errorf("unable to listen: no free port (%w)", err)
	}
	if port != try[0] {
		core.Info(fmt.Sprintf("port %d is busy, using %d instead", ports[0], port))
	}
	deckID, title := "", ""
	serve, command, name := handler(port), "deploy", "editor"
	if goldfish {
		serve, command, name, title = goldfishHandler(port), "goldfish", "Goldfish", "Goldfish"
	} else if dir, deck, err := editorDeck(); err != nil {
		core.Warning(err.Error())
		core.Hint("the editor needs a checked-out deck; run 'hal ok <deck>' and restart")
	} else {
		deckID, title = core.Str(deck, "deckId"), core.Str(deck, "title")
		core.Info("Editing deck " + core.DeckName(title, deckID))
		if audio.Enabled(dir) {
			if _, err := cli.Audio([]string{"pull"}); err != nil {
				core.Warning("HPH: couldn't pull audio: " + err.Error())
			}
		} else {
			core.Info("HPH: local audio is off for this deck ('hal audio on' to enable)")
		}
	}
	sid, file := cli.RegisterSession(port, deckID, title)
	how := "press Ctrl-C to stop"
	if sid != 0 {
		how = fmt.Sprintf("session %d; Ctrl-C or 'hal rm -s %d' to stop", sid, sid)
	}
	core.Info(fmt.Sprintf("Serving %s at http://localhost:%d/ (%s)", name, port, how))

	restore, keys := hotkeys()
	done := func() {
		restore()
		if file != "" {
			os.Remove(file)
		}
	}
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	restart := make(chan struct{})
	if keys {
		core.Info("press Ctrl-S to restart")
		go func() {
			b := make([]byte, 1)
			for {
				if n, err := os.Stdin.Read(b); n != 1 || err != nil {
					return
				}
				if b[0] == 0x13 {
					close(restart)
					return
				}
			}
		}()
	}
	failed := make(chan error, 1)
	go func() { failed <- http.Serve(l, serve) }()
	select {
	case <-stop:
		done()
		return 0, nil
	case <-restart:
		core.Info("restarting...")
		done()
		l.Close()
		self, err := os.Executable()
		if err == nil {
			err = syscall.Exec(self, []string{"hal", command}, os.Environ())
		}
		return 128, fmt.Errorf("restart failed: %w", err)
	case err := <-failed:
		done()
		return 128, fmt.Errorf("accept failed: %w", err)
	}
}
