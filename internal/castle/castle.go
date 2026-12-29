// Package castle holds Castle operations: decks, cards, variables and uploads.
package castle

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"hal/internal/core"
	"hal/internal/netx"
)

// UploadCfg says where and how to upload one scene.
type UploadCfg struct {
	ID, URL string
	Fields  []netx.PostField
}

// DeckMeta is the deck details sent along with every card save.
type DeckMeta struct{ ID, Title, Caption, Visibility, Initial string }

// DeckMetaOf picks DeckMeta out of a deck reply.
func DeckMetaOf(d map[string]any) DeckMeta {
	m := DeckMeta{
		ID:         core.Str(d, "deckId"),
		Title:      core.Str(d, "title"),
		Caption:    core.Str(d, "caption"),
		Visibility: strings.ToLower(core.Str(d, "visibility")),
	}
	if m.Visibility == "" {
		m.Visibility = "private"
	}
	if c, ok := d["initialCard"].(map[string]any); ok {
		m.Initial = core.Str(c, "cardId")
	}
	return m
}

func (m DeckMeta) input() map[string]any {
	in := map[string]any{"deckId": m.ID, "title": m.Title, "visibility": m.Visibility}
	if m.Caption != "" {
		in["caption"] = m.Caption
	}
	return in
}

// UpdateDeckInfo saves title, visibility and (if asked) caption.
func UpdateDeckInfo(deckID, title, vis, caption string, sendCaption bool) (map[string]any, error) {
	deck := map[string]any{"deckId": deckID, "title": title, "visibility": vis}
	if sendCaption {
		deck["caption"] = caption
	}
	var r struct {
		Deck map[string]any `json:"updateDeckV2"`
	}
	err := netx.Query("mutation UpdateDeck($deck: DeckInput!) { updateDeckV2(deck: $deck)"+
		" { deckId title visibility caption } }", map[string]any{"deck": deck}, &r)
	return r.Deck, err
}

// FetchDeckForInit returns a deck with every card's title and scene URL.
func FetchDeckForInit(deckID string) (map[string]any, error) {
	var last error
	// initialCard is optional: retry without it if the schema says no.
	for _, extra := range []string{" initialCard { cardId }", ""} {
		var r struct {
			Deck map[string]any `json:"deck"`
		}
		last = netx.Query("query($deckId: ID!) { deck(deckId: $deckId) { deckId title caption visibility"+
			extra+" cards { cardId title sceneDataUrl } } }", map[string]any{"deckId": deckID}, &r)
		if last == nil {
			return r.Deck, nil
		}
		if !netx.IsAPIError(last) {
			break
		}
	}
	return nil, last
}

// FetchRemoteVars reads the deck variables, keeping each one's JSON as sent.
func FetchRemoteVars(deckID string) ([]json.RawMessage, error) {
	var r struct {
		Deck *struct {
			Variables json.RawMessage `json:"variables"`
		} `json:"deck"`
	}
	err := netx.Query("query($deckId: ID!) { deck(deckId: $deckId) { variables } }",
		map[string]any{"deckId": deckID}, &r)
	if err != nil {
		return nil, err
	}
	if r.Deck == nil {
		return nil, errors.New("deck not found")
	}
	raw := []byte(r.Deck.Variables)
	var s string
	if json.Unmarshal(raw, &s) == nil && s != "" { // sometimes a JSON string
		raw = []byte(s)
	}
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return []json.RawMessage{}, nil
	}
	var vars []json.RawMessage
	if err := json.Unmarshal(raw, &vars); err != nil {
		return nil, fmt.Errorf("unexpected deck variables: %w", err)
	}
	return vars, nil
}

// PushDeckVars writes the whole variable list back.
func PushDeckVars(deckID, title, vis, caption string, vars []json.RawMessage) error {
	if vars == nil {
		vars = []json.RawMessage{}
	}
	in := DeckMeta{ID: deckID, Title: title, Visibility: vis, Caption: caption}.input()
	in["variables"] = vars
	var r struct {
		Deck map[string]any `json:"updateDeckV2"`
	}
	save := func() error {
		return netx.Query("mutation($deck: DeckInput!) { updateDeckV2(deck: $deck) { deckId } }",
			map[string]any{"deck": in}, &r)
	}
	err := save()
	if netx.IsAPIError(err) { // Castle may want the list as a JSON string
		b, merr := json.Marshal(vars)
		if merr != nil {
			return merr
		}
		in["variables"] = string(b)
		if save() == nil {
			err = nil
		}
	}
	if err == nil && r.Deck == nil {
		err = errors.New("no confirmation from server")
	}
	return err
}

// FetchUploadCfg asks Castle for a scene upload slot for one card.
func FetchUploadCfg(cardID string) (UploadCfg, error) {
	var r struct {
		List []struct {
			CardID     string          `json:"cardId"`
			UploadID   string          `json:"uploadId"`
			PostURL    string          `json:"postUrl"`
			PostFields json.RawMessage `json:"postFields"`
		} `json:"createSceneDataUploadConfig"`
	}
	err := netx.Query("mutation($cardIds: [ID!]!) { createSceneDataUploadConfig(cardIds: $cardIds) { cardId uploadId postUrl postFields } }",
		map[string]any{"cardIds": []string{cardID}}, &r)
	if err != nil {
		return UploadCfg{}, err
	}
	if len(r.List) == 0 {
		return UploadCfg{}, fmt.Errorf("no upload config came back for card %s", cardID)
	}
	hit := r.List[0]
	for _, x := range r.List {
		if x.CardID == cardID {
			hit = x
		}
	}
	if hit.UploadID == "" || hit.PostURL == "" {
		return UploadCfg{}, fmt.Errorf("couldn't read the upload config for card %s", cardID)
	}
	fields, err := collectFields(hit.PostFields)
	return UploadCfg{ID: hit.UploadID, URL: hit.PostURL, Fields: fields}, err
}

// collectFields flattens upload form fields in the order sent: an object, a
// list of {name|key, value}, or either of those as a JSON string.
func collectFields(raw json.RawMessage) ([]netx.PostField, error) {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		raw = []byte(s)
	}
	var list []map[string]any
	if json.Unmarshal(raw, &list) == nil {
		var out []netx.PostField
		for _, e := range list {
			k := core.Str(e, "name")
			if k == "" {
				k = core.Str(e, "key")
			}
			if k != "" {
				out = append(out, netx.PostField{Name: k, Value: core.Str(e, "value")})
			}
		}
		return out, nil
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	if t, err := d.Token(); err != nil || t != json.Delim('{') {
		return nil, errors.New("unreadable upload fields")
	}
	var out []netx.PostField
	for d.More() {
		k, err := d.Token()
		if err != nil {
			return nil, err
		}
		var v json.RawMessage
		if err := d.Decode(&v); err != nil {
			return nil, err
		}
		val := string(v)
		var str string
		if json.Unmarshal(v, &str) == nil {
			val = str
		}
		name, _ := k.(string)
		out = append(out, netx.PostField{Name: name, Value: val})
	}
	return out, nil
}

// PushCard creates or updates one card. An empty scene saves no scene data.
func PushCard(dm DeckMeta, cardID, cardTitle, scene string) error {
	card := map[string]any{"cardId": cardID, "title": cardTitle, "blocks": []any{}} // blocks is required
	if scene != "" {
		cfg, err := FetchUploadCfg(cardID)
		if err != nil {
			return err
		}
		if err := netx.S3Post(cfg.URL, cfg.Fields, []byte(scene)); err != nil {
			return err
		}
		card["uploadId"] = cfg.ID
	}
	var r struct {
		Saved map[string]any `json:"updateCardAndDeckV2"`
	}
	err := netx.Query("mutation($deck: DeckInput!, $card: CardInput!) { updateCardAndDeckV2(deck: $deck, card: $card)"+
		" { deck { deckId title visibility caption } } }", map[string]any{"deck": dm.input(), "card": card}, &r)
	if err == nil && r.Saved == nil {
		err = errors.New("no confirmation from server")
	}
	return err
}

// DeleteCard deletes a card on Castle.
func DeleteCard(cardID string) error {
	var r struct {
		OK any `json:"deleteCard"`
	}
	err := netx.Query("mutation DeleteCard($cardId: ID!) { deleteCard(cardId: $cardId) }",
		map[string]any{"cardId": cardID}, &r)
	if err == nil && (r.OK == nil || r.OK == false) {
		err = errors.New("deleteCard was refused by the server")
	}
	return err
}
