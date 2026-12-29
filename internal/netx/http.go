// Package netx talks HTTP and GraphQL to Castle.
package netx

import (
	"bytes"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"strings"
	"time"
)

// PostField is one form field of an upload, in the order Castle sent it.
type PostField struct{ Name, Value string }

func client(timeout time.Duration) *http.Client { return &http.Client{Timeout: timeout} }

// Get downloads a URL, trying up to 3 times when the server is busy or flaky.
func Get(url string) ([]byte, error) {
	for try := 1; ; try++ {
		res, err := client(60 * time.Second).Get(url)
		var body []byte
		code := 0
		if err == nil {
			code = res.StatusCode
			body, err = io.ReadAll(res.Body)
			res.Body.Close()
		}
		if err == nil && code/100 == 2 {
			return body, nil
		}
		if try < 3 && (err != nil || code == 429 || code >= 500) {
			time.Sleep(time.Duration(try) * time.Second)
			continue
		}
		if err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("download failed (HTTP %d)", code)
	}
}

// S3Post uploads a scene to a pre-signed URL: form fields first, then the file.
func S3Post(url string, fields []PostField, data []byte) error {
	return S3File(url, fields, "scene.json", "application/json", data)
}

// S3File uploads one file to a pre-signed URL.
func S3File(url string, fields []PostField, name, mime string, data []byte) error {
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	hasType := false
	for _, f := range fields {
		hasType = hasType || strings.EqualFold(f.Name, "content-type")
		if err := w.WriteField(f.Name, f.Value); err != nil {
			return err
		}
	}
	if !hasType {
		if err := w.WriteField("Content-Type", mime); err != nil {
			return err
		}
	}
	if err := filePart(w, "file", name, mime, data); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	res, err := client(120*time.Second).Post(url, w.FormDataContentType(), &body)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode/100 != 2 {
		msg, _ := io.ReadAll(io.LimitReader(res.Body, 300))
		return fmt.Errorf("upload failed (HTTP %d): %s", res.StatusCode, msg)
	}
	return nil
}

func filePart(w *multipart.Writer, field, name, mime string, data []byte) error {
	h := textproto.MIMEHeader{}
	esc := strings.NewReplacer(`\`, `\\`, `"`, `\"`)
	h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="%s"; filename="%s"`, field, esc.Replace(name)))
	h.Set("Content-Type", mime)
	p, err := w.CreatePart(h)
	if err != nil {
		return err
	}
	_, err = p.Write(data)
	return err
}

// ResolveURL follows redirects and returns the final URL (for share links).
func ResolveURL(url string) (string, error) {
	res, err := client(30 * time.Second).Get(url)
	if err != nil {
		return "", err
	}
	res.Body.Close()
	return res.Request.URL.String(), nil
}
