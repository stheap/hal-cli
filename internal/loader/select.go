package loader

import (
	"io"
	"strconv"

	"hal/internal/core"
)

// Loader is one runtime the editor's Play button can use. Each lives in ~/.hal/loader/<name>.
type Loader struct {
	ID      int
	Name    string
	Dir     string
	Ready   func() bool
	install func(io.Writer) error
	update  func(io.Writer) error
}

// All lists the loaders hal knows, ranked by ID: 1 Hercules, 2 Castle (the XLoader fetcher).
func All() []Loader {
	return []Loader{
		{ID: 1, Name: "hercules", Dir: Dir(), Ready: Ready, install: Setup, update: Update},
		{ID: 2, Name: "castle", Dir: CastleDir(), Ready: castleReady, install: installCastle, update: updateCastle},
	}
}

// Install sets the loader up, downloading what it needs.
func (l Loader) Install(out io.Writer) error { return l.install(out) }

// Update fetches the newest version of the loader.
func (l Loader) Update(out io.Writer) error { return l.update(out) }

// Find returns the loader with the given ID.
func Find(id int) (Loader, bool) {
	for _, l := range All() {
		if l.ID == id {
			return l, true
		}
	}
	return Loader{}, false
}

// Current is the loader saved in config.json, Hercules when none is saved.
func Current() Loader {
	id := 1
	if s, ok := core.ReadConfig()["loader"].(string); ok {
		if n, err := strconv.Atoi(s); err == nil {
			id = n
		}
	}
	if l, ok := Find(id); ok {
		return l
	}
	l, _ := Find(1)
	return l
}

// Use saves l as the current loader.
func Use(l Loader) error { return core.SetConfigKey("loader", strconv.Itoa(l.ID)) }
