package loader

import (
	"bytes"
	_ "embed"
)

//go:embed assets/rec.js
var recJS []byte

// WithRecorder puts the recorder script ahead of the page's own scripts.
func WithRecorder(page []byte) []byte {
	tag := append(append([]byte("<script>\n"), recJS...), []byte("</script>\n")...)
	i := bytes.Index(page, []byte("<style>"))
	if i < 0 {
		return page
	}
	out := append([]byte{}, page[:i]...)
	return append(append(out, tag...), page[i:]...)
}
