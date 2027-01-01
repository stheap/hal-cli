package editor

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

const recDir = "/storage/emulated/0/Download/hal-rec"

// saveRec stores a recording sent by the player page.
func saveRec(w http.ResponseWriter, r *http.Request) {
	who, ext := r.URL.Query().Get("who"), r.URL.Query().Get("ext")
	if (who != "castle" && who != "hercules") || (ext != "mp4" && ext != "webm") {
		reply(w, 400, obj{"error": "bad request"})
		return
	}
	name := who + "-" + time.Now().Format("20060102-150405") + "." + ext
	err := os.MkdirAll(recDir, 0o755)
	var f *os.File
	if err == nil {
		f, err = os.Create(filepath.Join(recDir, name))
	}
	if err == nil {
		_, err = io.Copy(f, http.MaxBytesReader(w, r.Body, 1<<30))
		if e := f.Close(); err == nil {
			err = e
		}
	}
	if err != nil {
		reply(w, 500, obj{"error": err.Error()})
		return
	}
	reply(w, 200, obj{"name": name})
}
