package cli

import (
	"fmt"
	"os"
	"strconv"

	"hal/internal/core"
	"hal/internal/loader"
)

// Loader handles `hal loader [<ID>]`: with no ID it prints the current loader, else switches to it,
// setting it up first if its files are missing.
func Loader(args []string) (int, error) {
	if len(args) == 0 {
		cur := loader.Current()
		core.Say(fmt.Sprintf("%d %s", cur.ID, cur.Name))
		return 0, nil
	}
	if args[0] == "update" {
		return loaderUpdate(args[1:])
	}
	if len(args) > 1 {
		core.Usage("hal loader [<ID>]")
		return 129, nil
	}
	id, err := strconv.Atoi(args[0])
	l, ok := loader.Find(id)
	if err != nil || !ok {
		core.Error(fmt.Sprintf("'%s' is not a loader ID", args[0]))
		core.Usage("hal loader [<ID>]   (see: hal ls -l)")
		return 129, nil
	}
	if !l.Ready() {
		core.Info(l.Name + " loader is not set up yet, setting it up")
		if err := l.Install(os.Stderr); err != nil {
			core.Error(err.Error())
			return 1, nil
		}
	}
	if err := loader.Use(l); err != nil {
		return 128, err
	}
	core.Say(fmt.Sprintf("Loader set to %d %s.", l.ID, l.Name))
	return 0, nil
}

// loaderUpdate handles `hal loader update [<ID>]`: with no ID it updates every loader.
func loaderUpdate(args []string) (int, error) {
	list := loader.All()
	if len(args) > 0 {
		id, err := strconv.Atoi(args[0])
		l, ok := loader.Find(id)
		if len(args) > 1 || err != nil || !ok {
			core.Usage("hal loader update [<ID>]")
			return 129, nil
		}
		list = []loader.Loader{l}
	}
	rc := 0
	for _, l := range list {
		if err := l.Update(os.Stderr); err != nil {
			core.Error(err.Error())
			rc = 1
		}
	}
	return rc, nil
}

// LoaderList handles `hal ls -l`: every loader, ranked by ID, with the current one marked.
func LoaderList() (int, error) {
	cur := loader.Current()
	for _, l := range loader.All() {
		mark, state := " ", "not set up"
		if l.ID == cur.ID {
			mark = "*"
		}
		if l.Ready() {
			state = "ready"
		}
		core.Say(fmt.Sprintf("%s %d  %-10s %-11s %s", mark, l.ID, l.Name, state, l.Dir))
	}
	return 0, nil
}
