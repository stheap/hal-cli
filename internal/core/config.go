package core

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
)

var configMu sync.Mutex

// ConfigDir is where hal keeps its settings: $HAL_HOME, else ~/.hal.
func ConfigDir() string {
	if d := os.Getenv("HAL_HOME"); d != "" {
		return d
	}
	h, err := os.UserHomeDir()
	if err != nil {
		h = "."
	}
	return filepath.Join(h, ".hal")
}

// ReadConfig returns config.json as an object; empty if missing or broken.
func ReadConfig() map[string]any {
	c := map[string]any{}
	b, err := os.ReadFile(filepath.Join(ConfigDir(), "config.json"))
	if err != nil || json.Unmarshal(b, &c) != nil || c == nil {
		return map[string]any{}
	}
	return c
}

// WriteConfig atomically replaces config.json, readable by the owner only.
func WriteConfig(c map[string]any) error {
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(ConfigDir(), 0o700); err != nil {
		return err
	}
	// CreateTemp makes the file 0600 with a unique name.
	f, err := os.CreateTemp(ConfigDir(), "config-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(b)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(ConfigDir(), "config.json"))
}

// Token is the saved Castle login token, "" when logged out.
func Token() string {
	t, _ := ReadConfig()["token"].(string)
	return t
}

// SetConfigKey sets one string in config.json.
func SetConfigKey(k, v string) error {
	configMu.Lock()
	defer configMu.Unlock()
	c := ReadConfig()
	if old, ok := c[k].(string); ok && old == v {
		return nil
	}
	c[k] = v
	return WriteConfig(c)
}

// SetToken saves the login token.
func SetToken(t string) error { return SetConfigKey("token", t) }
