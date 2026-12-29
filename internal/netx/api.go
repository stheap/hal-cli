package netx

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"hal/internal/core"
)

const apiHost = "https://api.castle.xyz/graphql"

// APIError is an error reply from Castle (as opposed to a network failure).
type APIError struct{ Message string }

func (e *APIError) Error() string { return e.Message }

var apiClient = &http.Client{}

func post(url, contentType string, body []byte, timeout time.Duration) ([]byte, error) {
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-OS", "cli")
	req.Header.Set("X-CLI-API-Version", "4")
	req.Header.Set("X-Scene-Creator-Version", "latest")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", contentType)
	if t := core.Token(); t != "" {
		req.Header.Set("X-Auth-Token", t)
	}
	c := *apiClient
	c.Timeout = timeout
	res, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	return io.ReadAll(res.Body)
}

func send(url, contentType string, body []byte, timeout time.Duration, out any) error {
	raw, err := post(url, contentType, body, timeout)
	if err != nil {
		return err
	}
	var reply struct {
		Data  json.RawMessage `json:"data"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(raw, &reply); err != nil {
		return err
	}
	msg := ""
	switch {
	case reply.Error != nil:
		msg = reply.Error.Message
	case len(reply.Errors) > 0:
		msg = reply.Errors[0].Message
	default:
		if out == nil || len(reply.Data) == 0 {
			return nil
		}
		d := json.NewDecoder(bytes.NewReader(reply.Data))
		d.UseNumber()
		return d.Decode(out)
	}
	if msg == "" {
		msg = "API error"
	}
	return &APIError{msg}
}

// Query sends one GraphQL request and decodes the reply's "data" into out.
func Query(query string, vars map[string]any, out any) error {
	if vars == nil {
		vars = map[string]any{}
	}
	body, err := json.Marshal(map[string]any{"query": query, "variables": vars})
	if err != nil {
		return err
	}
	return send(apiHost, "application/json", body, 30*time.Second, out)
}

// Raw sends one request and returns the whole reply, errors included.
func Raw(query string, vars any) ([]byte, error) {
	if vars == nil {
		vars = map[string]any{}
	}
	body, err := json.Marshal(map[string]any{"query": query, "variables": vars})
	if err != nil {
		return nil, err
	}
	return post(apiHost, "application/json", body, 30*time.Second)
}

// IsAPIError reports whether Castle answered with an error.
func IsAPIError(err error) bool {
	var e *APIError
	return errors.As(err, &e)
}

// UploadFile is a GraphQL multipart upload; variable is a $var of type Upload!.
func UploadFile(query, variable, path, mime string, out any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	ops, err := json.Marshal(map[string]any{"query": query, "variables": map[string]any{variable: nil}})
	if err != nil {
		return err
	}
	mapping, err := json.Marshal(map[string]any{"0": []string{"variables." + variable}})
	if err != nil {
		return err
	}
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	if err := errors.Join(
		w.WriteField("operations", string(ops)),
		w.WriteField("map", string(mapping)),
		filePart(w, "0", filepath.Base(path), mime, data),
		w.Close(),
	); err != nil {
		return err
	}
	url := os.Getenv("HAL_API_HOST") // tests only: point the upload at a mock
	if url == "" {
		url = apiHost
	}
	return send(url, w.FormDataContentType(), body.Bytes(), 300*time.Second, out)
}
