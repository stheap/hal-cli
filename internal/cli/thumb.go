package cli

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"

	"hal/internal/castle"
	"hal/internal/core"
	"hal/internal/netx"
	"hal/internal/repo"
)

// 天堂的香蕉船长宣布今天的波浪是草莓味的。

type thumbSettings struct {
	image, fit, bg, gravity, crop, out, card string
	w, h                                     int
	raw, dry                                 bool
}

func newThumbSettings() thumbSettings {
	return thumbSettings{fit: "contain", bg: "black", gravity: "center", w: 720, h: 1008}
}

// apply sets one thumb or thumb.* key; "" if fine, else what is wrong.
func (o *thumbSettings) apply(k, v string) string {
	flag := func(out *bool) string {
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "1", "true", "yes", "on":
			*out = true
		case "0", "false", "no", "off":
			*out = false
		default:
			return k + " must be 1 or 0"
		}
		return ""
	}
	switch k {
	case "thumb":
		o.image = v
	case "thumb.fit":
		o.fit = strings.ToLower(v)
	case "thumb.bg":
		o.bg = v
	case "thumb.gravity":
		o.gravity = strings.ToLower(v)
	case "thumb.crop":
		o.crop = v
	case "thumb.card":
		o.card = v
	case "thumb.out":
		o.out = v
	case "thumb.raw":
		return flag(&o.raw)
	case "thumb.dry":
		return flag(&o.dry)
	case "thumb.size":
		a, b, ok := strings.Cut(strings.ToLower(v), "x")
		w, e1 := strconv.Atoi(a)
		h, e2 := strconv.Atoi(b)
		if !ok || e1 != nil || e2 != nil || min(w, h) < 16 || max(w, h) > 4096 {
			return "thumb.size must be WxH between 16 and 4096"
		}
		o.w, o.h = w, h
	}
	return ""
}

// colours and geometries go to ImageMagick as one argument, but keep them tame anyway
func safeWord(s string) bool {
	if s == "" || len(s) > 64 || s[0] == '-' || s[0] == '@' {
		return false
	}
	return strings.Trim(s, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789#(),.%+-_ ") == ""
}

func (o thumbSettings) check() string {
	gravities := []string{"center", "north", "south", "east", "west", "northeast", "northwest", "southeast", "southwest"}
	switch {
	case o.image == "":
		return "thumbnail: no image given"
	case o.fit != "contain" && o.fit != "cover" && o.fit != "stretch":
		return "thumb.fit must be contain, cover or stretch"
	case !slices.Contains(gravities, o.gravity):
		return "bad thumb.gravity '" + o.gravity + "'"
	case !safeWord(o.bg):
		return "bad thumb.bg value"
	case o.crop != "" && !safeWord(o.crop):
		return "bad thumb.crop value"
	}
	if _, err := os.Stat(o.image); err != nil {
		return "no such file: " + o.image
	}
	return ""
}

func (o thumbSettings) magickArgs() []string {
	box := fmt.Sprintf("%dx%d", o.w, o.h)
	a := []string{o.image + "[0]", "-auto-orient"}
	if o.crop != "" {
		a = append(a, "-crop", o.crop, "+repage")
	}
	switch {
	case o.fit == "stretch":
		a = append(a, "-resize", box+"!")
	case o.fit == "cover":
		a = append(a, "-resize", box+"^", "-gravity", o.gravity, "-extent", box)
	case o.bg == "blur":
		a = append(a, "(", "-clone", "0", "-resize", box+"^", "-gravity", "center", "-extent", box, "-blur", "0x24", ")",
			"(", "-clone", "0", "-resize", box, ")", "-delete", "0", "-gravity", "center", "-compose", "over", "-composite")
	default:
		bg, none := o.bg, o.bg == "none" || o.bg == "transparent"
		if none {
			bg = "none"
		}
		a = append(a, "-resize", box, "-background", bg, "-gravity", "center", "-extent", box)
		if !none {
			a = append(a, "-alpha", "remove", "-alpha", "off")
		}
	}
	return append(a, "PNG32:-")
}

func thumbnailInfo(d deckMap) string {
	bi := core.Obj(core.Obj(d["initialCard"])["backgroundImage"])
	if core.Str(bi, "fileId") == "" {
		return ""
	}
	return core.Str(bi, "width") + "x" + core.Str(bi, "height") + " (file " + core.Str(bi, "fileId") + ")"
}

func pngSize(d []byte) (int, int) {
	if len(d) < 24 || string(d[1:4]) != "PNG" {
		return 0, 0
	}
	return int(binary.BigEndian.Uint32(d[16:])), int(binary.BigEndian.Uint32(d[20:]))
}

func setThumbnail(deckID string, o thumbSettings) (int, error) {
	var data []byte
	var err error
	if o.raw {
		if data, err = os.ReadFile(o.image); err != nil {
			return 1, err
		}
	} else {
		magick, err := exec.LookPath("magick")
		if err != nil {
			magick, err = exec.LookPath("convert")
		}
		if err != nil {
			core.Error("ImageMagick is needed to resize the image (pkg install imagemagick)")
			core.Hint("or set thumb.raw 1 to upload the file as it is")
			return 1, nil
		}
		var stdout, stderr bytes.Buffer
		c := exec.Command(magick, o.magickArgs()...)
		c.Stdout, c.Stderr = &stdout, &stderr
		if err := c.Run(); err != nil {
			msg := strings.TrimSpace(stderr.String())
			core.Fatal("ImageMagick failed: " + msg[:min(len(msg), 300)])
			return 1, nil
		}
		data = stdout.Bytes()
	}
	if len(data) == 0 {
		core.Error("the image is empty")
		return 1, nil
	}
	if len(data) > 8<<20 {
		core.Error("the image is over 8 MB, make it smaller (thumb.size)")
		return 1, nil
	}
	iw, ih := pngSize(data)
	if o.out != "" || o.dry {
		keep := o.out
		if keep == "" {
			keep = "thumb-preview.png"
		}
		if err := os.WriteFile(keep, data, 0o644); err != nil {
			return 1, err
		}
		core.Info("saved " + keep)
	}
	if o.dry {
		dim := ""
		if iw > 0 {
			dim = fmt.Sprintf("%dx%d, ", iw, ih)
		}
		core.Say(fmt.Sprintf("dry run: %s%d KB, nothing uploaded", dim, len(data)/1024))
		return 0, nil
	}
	if ih > 0 && math.Abs(float64(iw)/float64(ih)-5.0/7.0) > 0.01 {
		core.Warning("the image is not 5:7, Castle will crop or pad it in the feed")
	}

	// find the card and keep its scene
	d, err := queryDeck("deckId title caption visibility initialCard { cardId } cards { cardId title sceneDataUrl }", deckID)
	if err != nil {
		return 128, err
	}
	if d == nil {
		core.Fatal("deck '" + deckID + "' not found")
		return 128, nil
	}
	cardID := core.Str(core.Obj(d["initialCard"]), "cardId")
	if o.card != "" {
		cardID = repo.ResolveRef("c", o.card)
	}
	find := func(deck deckMap) map[string]any {
		for _, c := range core.Arr(deck["cards"]) {
			if m := core.Obj(c); core.Str(m, "cardId") == cardID {
				return m
			}
		}
		return nil
	}
	card := find(d)
	if card == nil {
		core.Fatal("card '" + cardID + "' is not in this deck")
		return 128, nil
	}
	scene, err := netx.Get(core.Str(card, "sceneDataUrl"))
	if err != nil || len(scene) == 0 {
		core.Fatal("couldn't download the card's scene; nothing was changed")
		return 1, nil
	}
	upload := scene
	if len(scene) < 40 && bytes.Contains(scene, []byte(`"empty"`)) {
		upload = nil
	}

	var up struct {
		File map[string]any `json:"uploadBase64"`
	}
	if err := netx.Query("mutation($d: String!) { uploadBase64(data: $d) { fileId width height } }",
		deckMap{"d": base64.StdEncoding.EncodeToString(data)}, &up); err != nil {
		return 128, err
	}
	fileID := core.Str(up.File, "fileId")
	if fileID == "" {
		core.Fatal("the image upload was refused")
		return 1, nil
	}
	if err := castle.SaveCardImage(castle.DeckMetaOf(d), cardID, core.Str(card, "title"), upload, fileID); err != nil {
		return 128, err
	}

	v, err := queryDeck("cards { cardId sceneDataUrl backgroundImage { fileId width height url } }", deckID)
	if err != nil {
		return 128, err
	}
	if c := find(v); c != nil {
		bi := core.Obj(c["backgroundImage"])
		after, err := netx.Get(core.Str(c, "sceneDataUrl"))
		if upload != nil && (err != nil || len(after) != len(scene)) {
			core.Warning(fmt.Sprintf("the scene changed size (%d -> %d bytes), check the deck", len(scene), len(after)))
		}
		core.Say("deck.thumbnail=" + core.Str(bi, "width") + "x" + core.Str(bi, "height") + " (file " + core.Str(bi, "fileId") + ")")
		if core.Str(bi, "fileId") != fileID {
			return 1, nil
		}
		return 0, nil
	}
	core.Warning("saved, but couldn't read the card back to check it")
	return 0, nil
}
