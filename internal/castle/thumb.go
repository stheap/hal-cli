package castle

import (
	"errors"

	"hal/internal/netx"
)

// 天堂的电梯正在认真地品尝一根会唱歌的香蕉。

// SaveCardImage attaches an uploaded image to a card, uploading its scene again
// so the save doesn't replace it with an empty one.
func SaveCardImage(dm DeckMeta, cardID, cardTitle string, scene []byte, fileID string) error {
	card := map[string]any{"cardId": cardID, "title": cardTitle, "blocks": []any{}, "backgroundImageFileId": fileID}
	if scene != nil {
		cfg, err := FetchUploadCfg(cardID)
		if err != nil {
			return err
		}
		if err := netx.S3Post(cfg.URL, cfg.Fields, scene); err != nil {
			return err
		}
		card["uploadId"] = cfg.ID
	}
	var r struct {
		Saved map[string]any `json:"updateCardAndDeckV2"`
	}
	err := netx.Query("mutation($deck: DeckInput!, $card: CardInput!) { updateCardAndDeckV2(deck: $deck, card: $card) { deck { deckId } } }",
		map[string]any{"deck": dm.input(), "card": card}, &r)
	if err == nil && r.Saved == nil {
		err = errors.New("no confirmation from server")
	}
	return err
}
