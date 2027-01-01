package loader

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"hal/internal/core"
)

// Castle's public player CDN. Nothing from it is bundled: hal fetches it at runtime, as a browser would.
// This is a Go port of the C++ XLoader fetcher (src/xl/cdn.cpp, cache.cpp). Access refusals (401/403)
// count as missing files; they are never worked around.
const (
	castleCDN     = "https://cdn.castle.xyz/player/"
	castleUA      = "hal-xloader-loader/1"
	castleRecheck = 6 * time.Hour
)

var (
	castleVariants = []string{"main", "nothread"}
	castleCore     = []string{"castle-core.js", "castle-core.wasm"} // the engine cannot run without these
	castleExtra    = []string{"castle-core.worker.js", "castle-core.data", "english.marisa"}
)

// CastleDir is where the Castle core is cached: ~/.hal/loader/castle.
func CastleDir() string { return filepath.Join(core.ConfigDir(), "loader", "castle") }

// CastleState is what a check of one variant found.
type CastleState struct {
	Variant string
	Tag     string
	Note    string
	Online  bool
	Updated bool
	Gated   []string
	Absent  []string
}

type head struct {
	code   int
	length int64
	etag   string
	vid    string
	net    bool
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

func validVariant(v string) bool { return v == "main" || v == "nothread" }

func safeName(n string) bool {
	if n == "" || n[0] == '.' || len(n) > 64 {
		return false
	}
	for _, ch := range n {
		if !(ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' || ch == '.' || ch == '-' || ch == '_') {
			return false
		}
	}
	return true
}

// currentTag is the cached build a variant points at, "" when none.
func currentTag(v string) string {
	raw, err := os.ReadFile(filepath.Join(CastleDir(), v, "current"))
	if err != nil {
		return ""
	}
	tag := strings.TrimSpace(string(raw))
	if !safeName(tag) || !fileExists(filepath.Join(CastleDir(), v, tag, "manifest.json")) {
		return ""
	}
	return tag
}

// castleReady reports whether a complete Castle core is cached for some variant.
func castleReady() bool {
	for _, v := range castleVariants {
		tag := currentTag(v)
		if tag == "" {
			continue
		}
		ok := true
		for _, f := range castleCore {
			ok = ok && fileExists(filepath.Join(CastleDir(), v, tag, f))
		}
		if ok {
			return true
		}
	}
	return false
}

func stateFile() string { return filepath.Join(CastleDir(), "state.json") }

func lastCheck(v string) time.Time {
	s := map[string]int64{}
	b, err := os.ReadFile(stateFile())
	if err != nil || json.Unmarshal(b, &s) != nil {
		return time.Time{}
	}
	return time.Unix(s[v], 0)
}

func setLastCheck(v string) {
	s := map[string]int64{}
	if b, err := os.ReadFile(stateFile()); err == nil {
		_ = json.Unmarshal(b, &s)
	}
	s[v] = time.Now().Unix()
	if b, err := json.Marshal(s); err == nil {
		_ = core.WriteFileText(stateFile(), string(b))
	}
}

// prune keeps the current build and one older one, and drops stale temp dirs from crashed downloads.
func prune(v, keep string) {
	base := filepath.Join(CastleDir(), v)
	ents, _ := os.ReadDir(base)
	type old struct {
		t time.Time
		p string
	}
	var olds []old
	for _, e := range ents {
		n := e.Name()
		p := filepath.Join(base, n)
		if !e.IsDir() || n == keep {
			continue
		}
		if strings.HasPrefix(n, ".tmp-") {
			os.RemoveAll(p)
			continue
		}
		if info, err := e.Info(); err == nil {
			olds = append(olds, old{info.ModTime(), p})
		}
	}
	sort.Slice(olds, func(i, j int) bool { return olds[i].t.After(olds[j].t) })
	for i := 1; i < len(olds); i++ {
		os.RemoveAll(olds[i].p)
	}
}

// wasmMagic: every wasm module starts with 00 61 73 6d.
func wasmMagic(p string) bool {
	f, err := os.Open(p)
	if err != nil {
		return false
	}
	defer f.Close()
	var m [4]byte
	_, err = io.ReadFull(f, m[:])
	return err == nil && m == [4]byte{0, 'a', 's', 'm'}
}

// headOf asks the CDN about one file; net is false when the CDN could not be reached.
func headOf(u string) head {
	h := head{length: -1, net: true}
	req, err := http.NewRequest(http.MethodHead, u, nil)
	if err != nil {
		h.net = false
		return h
	}
	req.Header.Set("User-Agent", castleUA)
	req.Header.Set("Accept-Encoding", "identity") // the CDN refuses gzip requests; curl sends none, so do the same
	res, err := (&http.Client{Timeout: 15 * time.Second}).Do(req)
	if err != nil {
		h.net = false
		return h
	}
	defer res.Body.Close()
	h.code = res.StatusCode
	h.etag = res.Header.Get("ETag")
	h.vid = res.Header.Get("X-Amz-Version-Id")
	if res.ContentLength >= 0 {
		h.length = res.ContentLength
	}
	return h
}

// download GETs u into dst.
func castleGet(u, dst string) error {
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", castleUA)
	req.Header.Set("Accept-Encoding", "identity") // the CDN refuses gzip requests; curl sends none, so do the same
	res, err := (&http.Client{Timeout: 10 * time.Minute}).Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", res.StatusCode)
	}
	f, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, res.Body)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

func keeping(tag string) string {
	if tag == "" {
		return "nothing"
	}
	return tag
}

// Fetch checks Castle's CDN for one variant and stores a newer core when there is one.
// Without force it skips the check if it ran within six hours. Offline, it keeps the cache.
func Fetch(v string, force bool) CastleState {
	st := CastleState{Variant: v, Tag: currentTag(v), Online: true}
	if !validVariant(v) {
		st.Note = "unknown variant " + v
		return st
	}
	base := filepath.Join(CastleDir(), v)
	if err := os.MkdirAll(base, 0o700); err != nil {
		st.Note = err.Error()
		return st
	}
	if !force && st.Tag != "" && time.Since(lastCheck(v)) < castleRecheck {
		st.Note = "Castle core " + st.Tag + " checked recently"
		return st
	}

	names := append(append([]string{}, castleCore...), castleExtra...)
	heads := map[string]head{}
	for _, n := range names {
		h := headOf(castleCDN + v + "/" + n)
		if !h.net && n == castleCore[0] {
			st.Online = false
			if st.Tag == "" {
				st.Note = "offline and no Castle core cached"
			} else {
				st.Note = "offline, using cached Castle core " + st.Tag
			}
			return st
		}
		heads[n] = h
	}
	for _, n := range castleCore {
		if c := heads[n].code; c != http.StatusOK {
			st.Note = fmt.Sprintf("the CDN did not serve %s (HTTP %d)", n, c)
			return st
		}
	}

	// the version ids decide whether anything changed
	var sig strings.Builder
	gated, absent := []string{}, []string{}
	for _, n := range names {
		h := heads[n]
		switch {
		case h.code == http.StatusOK:
			fmt.Fprintf(&sig, "%s=%s|%s|%d;", n, h.etag, h.vid, h.length)
		case h.code == http.StatusUnauthorized || h.code == http.StatusForbidden:
			gated = append(gated, n)
		case h.code == http.StatusNotFound:
			absent = append(absent, n)
		}
	}
	tag := core.FNV64(sig.String())
	st.Gated, st.Absent = gated, absent
	if st.Tag == tag {
		setLastCheck(v)
		st.Note = "Castle core " + tag + " is up to date"
		return st
	}

	// download into a temp dir, verify, then swap in
	tmp := filepath.Join(base, fmt.Sprintf(".tmp-%d", os.Getpid()))
	os.RemoveAll(tmp)
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		st.Note = err.Error()
		return st
	}
	files := map[string]any{}
	for _, n := range names {
		h := heads[n]
		if h.code != http.StatusOK {
			continue
		}
		dst := filepath.Join(tmp, n)
		if err := castleGet(castleCDN+v+"/"+n, dst); err != nil {
			os.RemoveAll(tmp)
			st.Online = !strings.Contains(err.Error(), "HTTP ")
			st.Note = "downloading " + n + " failed (" + err.Error() + "); keeping " + keeping(st.Tag)
			return st
		}
		info, err := os.Stat(dst)
		if err != nil {
			os.RemoveAll(tmp)
			st.Note = err.Error()
			return st
		}
		got := info.Size()
		good := got > 0 && (h.length < 0 || got == h.length)
		if n == "castle-core.wasm" {
			good = good && wasmMagic(dst)
		}
		if !good {
			os.RemoveAll(tmp)
			st.Note = n + " came down damaged; keeping " + keeping(st.Tag)
			return st
		}
		files[n] = map[string]any{"bytes": got, "etag": h.etag, "versionId": h.vid}
	}
	m := map[string]any{
		"variant": v, "tag": tag, "fetchedAt": time.Now().UTC().Format(time.RFC3339),
		"source": castleCDN + v + "/", "files": files, "gated": gated, "absent": absent,
	}
	mb, err := json.MarshalIndent(m, "", " ")
	if err == nil {
		err = os.WriteFile(filepath.Join(tmp, "manifest.json"), mb, 0o600)
	}
	if err != nil {
		os.RemoveAll(tmp)
		st.Note = err.Error()
		return st
	}
	dst := filepath.Join(base, tag)
	os.RemoveAll(dst)
	if err := os.Rename(tmp, dst); err != nil {
		os.RemoveAll(tmp)
		st.Note = "could not store Castle core: " + err.Error()
		return st
	}
	curTmp := filepath.Join(base, ".current.tmp")
	if err := core.WriteFileText(curTmp, tag+"\n"); err != nil {
		st.Note = err.Error()
		return st
	}
	if err := os.Rename(curTmp, filepath.Join(base, "current")); err != nil { // atomic swap
		st.Note = "could not switch to the new Castle core: " + err.Error()
		return st
	}
	prune(v, tag)
	setLastCheck(v)
	st.Tag, st.Updated = tag, true
	st.Note = "downloaded Castle core " + tag
	return st
}

// installCastle fetches both variants and fails when no usable core ends up cached.
func installCastle(out io.Writer) error {
	var notes []string
	for _, v := range castleVariants {
		st := Fetch(v, false)
		fmt.Fprintln(out, st.Note)
		notes = append(notes, st.Variant+": "+st.Note)
	}
	if castleReady() {
		return nil
	}
	return fmt.Errorf("no Castle core cached (%s)", strings.Join(notes, "; "))
}

// updateCastle checks both variants now, ignoring the recheck interval.
func updateCastle(out io.Writer) error {
	var failed []string
	for _, v := range castleVariants {
		st := Fetch(v, true)
		fmt.Fprintln(out, v+": "+st.Note)
		if !st.Updated && !strings.HasSuffix(st.Note, "is up to date") {
			failed = append(failed, v)
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("could not update Castle core: %s", strings.Join(failed, ", "))
	}
	return nil
}

// castleServable reports whether name is a file of the Castle core that the player may load.
func castleServable(name string) bool {
	for _, f := range append(append([]string{}, castleCore...), castleExtra...) {
		if f == name {
			return true
		}
	}
	return false
}

// CastleFile returns one file of the cached Castle core for a variant.
func CastleFile(v, name string) ([]byte, error) {
	tag := currentTag(v)
	if tag == "" || !validVariant(v) || !castleServable(name) {
		return nil, fmt.Errorf("not found")
	}
	return os.ReadFile(filepath.Join(CastleDir(), v, tag, name))
}
