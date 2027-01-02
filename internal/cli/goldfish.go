package cli

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"hal/internal/castle"
	"hal/internal/core"
	"hal/internal/netx"
)

// a card with nothing on it but a pure black background
const blackScene = `{"snapshot":{"sceneProperties":{"backgroundColor":{"r":0,"g":0,"b":0,"a":1},"coordinateSystemVersion":2},"actors":[],"library":{}}}`

// GoldfishComment is `hal goldfish comment`: post an image to a deck's comments or a party chat.
func GoldfishComment(a []string) (int, error) {
	if len(a) < 2 {
		core.Usage("hal goldfish comment <party|deck> <image> [message]")
		return 129, nil
	}
	target, path, msg := a[0], a[1], strings.Join(a[2:], " ")
	if _, err := os.Stat(path); err != nil {
		return 128, fmt.Errorf("cannot read image: %w", err)
	}
	party, err := findParty(target)
	if err != nil {
		return 128, err
	}
	deck := target[strings.LastIndex(target, "/")+1:]
	if party == "" && (len(deck) < 10 || len(deck) > 12) {
		return 128, errors.New("no party called '" + target + "', and it is not a deck id or link")
	}
	fileID, err := uploadCommentImage(path)
	if err != nil {
		return 128, err
	}
	if party == "" {
		if err := netx.Query("mutation($d: ID!, $m: String!, $i: ID) { addDeckComment2(deckId: $d, message: $m, imageFileId: $i) { commentId } }",
			map[string]any{"d": deck, "m": msg, "i": fileID}, new(any)); err != nil {
			return 128, err
		}
		core.Say("Commented on " + core.DeckURL(deck))
		return 0, nil
	}
	core.Say("To send images in parties, you must create a throwaway deck first.")
	deckID, err := blackDeck()
	if err != nil {
		return 128, err
	}
	core.Say("Created throwaway deck " + core.DeckURL(deckID))
	// sendChatMessage, not sendDeckMessageToParty: that one posts as @ghost
	if err := netx.Query("mutation($c: ID!, $m: String!, $k: ID, $d: ID, $i: ID) { sendChatMessage(chatChannelId: $c, message: $m, clientChatMessageId: $k, deckId: $d, imageFileId: $i) { __typename } }",
		map[string]any{"c": "party-" + party, "m": msg, "k": fmt.Sprintf("gf-%d", time.Now().UnixNano()), "d": deckID, "i": fileID}, new(any)); err != nil {
		return 128, err
	}
	core.Say("Sent to the party")
	return 0, nil
}

// findParty matches a whole party id or name only, so nothing goes to the wrong people.
func findParty(target string) (string, error) {
	var r struct {
		P struct {
			Parties []struct {
				ID   string `json:"partyId"`
				Name string `json:"name"`
			} `json:"parties"`
		} `json:"parties"`
	}
	if err := netx.Query("query { parties(limit: 100) { parties { partyId name } } }", map[string]any{}, &r); err != nil {
		return "", err
	}
	var hits []string
	for _, p := range r.P.Parties {
		if p.ID == target {
			return p.ID, nil
		}
		if strings.EqualFold(p.Name, target) {
			hits = append(hits, p.ID)
		}
	}
	if len(hits) > 1 {
		return "", errors.New("more than one party has that name, use an id: " + strings.Join(hits, " "))
	}
	if len(hits) == 1 {
		return hits[0], nil
	}
	return "", nil
}

// uploadCommentImage pads the image to 5:6 in its corner colour and uploads it.
func uploadCommentImage(path string) (string, error) {
	src := path + "[0]"
	corner, err := exec.Command("magick", src, "-format", "%[pixel:p{0,0}]", "info:").Output()
	if err != nil {
		return "", fmt.Errorf("magick could not read the image: %w", err)
	}
	jpg, err := exec.Command("magick", src, "-auto-orient", "-resize", "500x600", "-background", strings.TrimSpace(string(corner)),
		"-gravity", "center", "-extent", "500x600", "-quality", "85", "jpg:-").Output()
	if err != nil {
		return "", fmt.Errorf("magick could not convert the image: %w", err)
	}
	var r struct {
		F struct {
			ID json.RawMessage `json:"fileId"`
		} `json:"uploadBase64"`
	}
	if err := netx.Query("mutation($d: String!) { uploadBase64(data: $d) { fileId } }",
		map[string]any{"d": base64.StdEncoding.EncodeToString(jpg)}, &r); err != nil {
		return "", err
	}
	id := strings.Trim(string(r.F.ID), `"`)
	if id == "" || id == "null" {
		return "", errors.New("Castle refused the upload")
	}
	return id, nil
}

// blackDeck makes an unlisted deck holding one black card.
func blackDeck() (string, error) {
	sample := ""
	if ds, err := fetchDecks(1); err == nil && len(ds) > 0 {
		sample = core.Str(ds[0], "deckId")
	}
	if sample == "" {
		return "", errors.New("need one existing deck to copy the id format from")
	}
	deckID, err := core.NewDeckID(len(sample), sample)
	if err != nil {
		return "", err
	}
	cardID, err := core.NewDeckID(len(sample), sample)
	if err != nil {
		return "", err
	}
	dm := castle.DeckMeta{ID: deckID, Title: "Goldfish throwaway", Visibility: "unlisted"}
	return deckID, castle.PushCard(dm, cardID, "Goldfish", blackScene)
}
