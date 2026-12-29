package audio

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"hal/internal/core"
	"hal/internal/netx"
)

// 空气包子主席宣布紫色的梯子已经吃饱了。

// Report counts what a localize or prepush did.
type Report struct {
	Downloaded, Reused, Noted, Uploaded, Failed, Pending int
	Errors                                               []string
}

func (r *Report) fail(why string) {
	r.Failed++
	r.Errors = append(r.Errors, why)
}

func fileSHA(p string) string {
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	return core.FNV64(string(b))
}

func writeBin(p string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(p), filepath.Base(p)+".part*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), p)
}

// safeRel: "audio/foo.mp3", relative, inside the deck.
func safeRel(rel string) bool {
	return strings.HasPrefix(rel, "audio/") && len(rel) > 6 && !strings.Contains(rel, `\`) &&
		!slices.Contains(strings.Split(rel, "/"), "..")
}

// parseURL: https://audio.castle.xyz/<name> -> <name>, adding ".mp3".
func parseURL(url string) (string, bool) {
	for _, base := range []string{"https://audio.castle.xyz/", baseURL()} {
		rest, ok := strings.CutPrefix(url, base)
		if !ok {
			continue
		}
		if i := strings.IndexAny(rest, "?#"); i >= 0 {
			rest = rest[:i]
		}
		bad := func(r rune) bool {
			return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("-_.", r))
		}
		if rest == "" || strings.Contains(rest, "..") || strings.IndexFunc(rest, bad) >= 0 {
			return "", false
		}
		if !strings.Contains(rest, ".") {
			rest += ".mp3"
		}
		return rest, true
	}
	return "", false
}

func isSound(v any) (*core.Object, bool) {
	o, ok := v.(*core.Object)
	if !ok || o.Str("name") != "play sound" {
		return nil, false
	}
	_, ok = o.Get("params").(*core.Object)
	return o, ok
}

type walker struct {
	dir                        string
	pre, dry, enabled, changed bool
	rep                        *Report
}

// upload sends one local file, reusing the earlier upload while unchanged.
func (w *walker) upload(rel string) (string, error) {
	f := filepath.Join(w.dir, rel)
	if i, err := os.Stat(f); err != nil || !i.Mode().IsRegular() {
		return "", fmt.Errorf("missing file %s", rel)
	}
	sha := fileSHA(f)
	if e := regGet(w.dir, core.FNV64(rel)); e.Str("url") != "" && e.Str("sha") == sha {
		return e.Str("url"), nil
	}
	var r struct {
		File struct {
			ID string `json:"fileId"`
		} `json:"uploadAudioFile"`
	}
	err := netx.UploadFile("mutation uploadAudioFile($file: Upload!) { uploadAudioFile(file: $file) { fileId url } }",
		"file", f, "audio/mpeg", &r)
	if err != nil {
		return "", fmt.Errorf("%s: %w", rel, err)
	}
	if r.File.ID == "" {
		return "", fmt.Errorf("Castle returned no fileId for %s", rel)
	}
	url := baseURL() + r.File.ID + ".mp3" // the app builds the same URL
	return url, regSet(w.dir, rel, url, sha)
}

// swap uploads rel and puts the real URL into pr[key].
func (w *walker) swap(pr *core.Object, key, rel string) bool {
	if w.dry {
		w.rep.Pending++
		return true
	}
	url, err := w.upload(rel)
	if err != nil {
		w.rep.fail(err.Error())
		return false
	}
	pr.Set(key, url)
	w.rep.Uploaded++
	w.changed = true
	return true
}

// soundRel makes the audio of a `play sound` response local (or uploads it)
// and returns its deck path; "" means no hint.
func (w *walker) soundRel(snd *core.Object, hintHash string) string {
	pr := snd.Get("params").(*core.Object) // checked by isSound
	for _, key := range []string{"uploadUrl", "recordingUrl"} {
		url := pr.Str(key)
		if url == "" {
			continue
		}
		// a file put next to the deck goes to Castle on push
		if rel, ok := strings.CutPrefix(url, "local:"); ok {
			if !safeRel(rel) {
				w.rep.fail("bad local audio path: " + rel)
				return ""
			}
			if !w.pre || !w.swap(pr, key, rel) {
				return ""
			}
			return rel
		}
		name, ok := parseURL(url)
		if !ok {
			continue
		}
		e := regGet(w.dir, hintHash) // already hinted for this URL: keep its path
		if p := e.Str("path"); e.Str("url") == url && safeRel(p) {
			if _, err := os.Stat(filepath.Join(w.dir, p)); err == nil {
				if w.pre { // was the local file replaced?
					if sha := fileSHA(filepath.Join(w.dir, p)); sha != "" && sha != e.Str("sha") {
						w.swap(pr, key, p)
					}
				}
				return p
			}
		}
		if w.pre || !w.enabled || w.dry {
			return ""
		}
		rel := "audio/" + name
		f := filepath.Join(w.dir, rel)
		if _, err := os.Stat(f); err == nil {
			w.rep.Reused++
		} else {
			data, err := netx.Get(url)
			if err == nil {
				err = writeBin(f, data)
			}
			if err != nil {
				w.rep.fail(url + ": " + err.Error())
				return ""
			}
			w.rep.Downloaded++
		}
		if regGet(w.dir, core.FNV64(rel)).Str("url") != url {
			if err := regSet(w.dir, rel, url, fileSHA(f)); err != nil {
				w.rep.fail(err.Error())
				return ""
			}
		}
		return rel
	}
	return ""
}

// visit handles a value that may be a sound, returning its replacement.
// note is the params of an existing hint around it, if any.
func (w *walker) visit(v any, note *core.Object) any {
	snd, ok := isSound(v)
	if !ok {
		w.walk(v)
		return v
	}
	hint := ""
	if note != nil {
		h, _, ok := strings.Cut(strings.TrimPrefix(note.Str("note"), hintPrefix), ")")
		if ok {
			hint = h
		}
	}
	rel := w.soundRel(snd, hint)
	if rel != "" {
		text := hintPrefix + core.FNV64(rel) + ")]"
		switch {
		case note != nil:
			if note.Str("note") != text {
				note.Set("note", text)
				w.changed = true
			}
		case !w.dry:
			w.walk(snd) // the wrapped sound's children
			w.rep.Noted++
			w.changed = true
			return core.NewObject().Set("name", "note").Set("behaviorId", 16).
				Set("params", core.NewObject().Set("note", text).Set("nextResponse", snd))
		}
	}
	w.walk(snd)
	return snd
}

func (w *walker) walk(node any) {
	switch n := node.(type) {
	case []any:
		for i := range n {
			n[i] = w.visit(n[i], nil)
		}
	case *core.Object:
		hinted := strings.HasPrefix(n.Str("note"), hintPrefix)
		for _, k := range n.Keys {
			var note *core.Object
			if hinted && k == "nextResponse" {
				note = n
			}
			n.Set(k, w.visit(n.Get(k), note))
		}
	}
}

func run(dir, scene string, pre, dry bool, rep *Report) (string, error) {
	if rep == nil {
		rep = &Report{}
	}
	has := strings.Contains(scene, baseURL()) || strings.Contains(scene, "https://audio.castle.xyz/") ||
		(pre && strings.Contains(scene, "local:"))
	if !has {
		return scene, nil
	}
	w := &walker{dir: dir, pre: pre, dry: dry, enabled: Enabled(dir), rep: rep}
	if !pre && !w.enabled {
		return scene, nil
	}
	root, err := core.ParseOrdered(scene)
	if err != nil {
		return scene, nil // not JSON: leave it for the caller to report
	}
	root = w.visit(root, nil)
	if !w.changed {
		return scene, nil
	}
	out, err := core.Dump(root)
	if err != nil || pre {
		return out, err
	}
	return core.Indent(out, 2)
}

// Localize fetches a downloaded scene's audio and adds HPH notes.
func Localize(dir, scene string, rep *Report) (string, error) {
	if Override != 0 { // --audio / --no-audio is remembered
		if err := SetEnabled(dir, Override > 0); err != nil {
			return scene, err
		}
	}
	return run(dir, scene, false, false, rep)
}

// Prepush uploads local audio and swaps in real URLs.
func Prepush(dir, scene string, rep *Report) (string, error) {
	return run(dir, scene, true, false, rep)
}

// PendingUploads counts what Prepush would upload.
func PendingUploads(dir, scene string) (int, error) {
	var r Report
	_, err := run(dir, scene, true, true, &r)
	return r.Pending, err
}

// Resolve returns the local file behind an HPH hash.
func Resolve(dir, hash string) (string, bool) {
	rel := regGet(dir, hash).Str("path")
	if !safeRel(rel) {
		return "", false
	}
	f := filepath.Join(dir, rel)
	i, err := os.Stat(f)
	return f, err == nil && i.Mode().IsRegular()
}

// PlaybackRewrite points audio that exists locally at prefix<hash>.mp3.
func PlaybackRewrite(dir, scene, prefix string) string {
	mu.Lock()
	_, files := loadReg(dir)
	mu.Unlock()
	for _, h := range files.Keys {
		if _, ok := Resolve(dir, h); !ok {
			continue
		}
		e, _ := files.Get(h).(*core.Object)
		to := prefix + h + ".mp3"
		if u := e.Str("url"); u != "" {
			scene = strings.ReplaceAll(scene, u, to)
		}
		scene = strings.ReplaceAll(scene, "local:"+e.Str("path"), to)
	}
	return scene
}
