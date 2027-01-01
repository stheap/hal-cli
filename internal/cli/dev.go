package cli

import (
	_ "embed"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"hal/internal/core"
	"hal/internal/netx"
	"hal/internal/repo"
)

// 天堂的西瓜秘书正在给云朵排座位。

const typeRef = "kind name ofType{kind name ofType{kind name ofType{kind name}}}"

func typeStr(v any) string {
	t := core.Obj(v)
	if t == nil {
		return ""
	}
	switch core.Str(t, "kind") {
	case "NON_NULL":
		return typeStr(t["ofType"]) + "!"
	case "LIST":
		return "[" + typeStr(t["ofType"]) + "]"
	}
	if n, ok := t["name"].(string); ok {
		return n
	}
	return "?"
}

func typedList(v any) string {
	var s []string
	for _, a := range core.Arr(v) {
		s = append(s, core.Str(core.Obj(a), "name")+": "+typeStr(core.Obj(a)["type"]))
	}
	return strings.Join(s, ", ")
}

// Schema is `hal schema [<type>]`.
func Schema(a []string) (int, error) {
	if len(a) == 0 {
		d, err := ask("{ __schema { mutationType { fields { name } } } }", nil)
		if err != nil {
			return 128, err
		}
		for _, f := range core.Arr(at(d, "__schema", "mutationType", "fields")) {
			core.Say(core.Str(core.Obj(f), "name"))
		}
		core.Hint("use 'hal schema <type>', e.g. 'hal schema DeckInput'")
		return 0, nil
	}
	d, err := ask("query($n: String!) { __type(name: $n) { kind inputFields { name type { "+typeRef+
		" } } fields { name args { name type { "+typeRef+" } } } enumValues { name } } }", map[string]any{"n": a[0]})
	if err != nil {
		return 128, err
	}
	t := core.Obj(d["__type"])
	if t == nil {
		core.Fatal("no such type: " + a[0])
		return 128, nil
	}
	for _, f := range core.Arr(t["inputFields"]) {
		core.Say(core.Str(core.Obj(f), "name") + ": " + typeStr(core.Obj(f)["type"]))
	}
	for _, f := range core.Arr(t["fields"]) {
		line := core.Str(core.Obj(f), "name")
		if len(core.Arr(core.Obj(f)["args"])) > 0 {
			line += "(" + typedList(core.Obj(f)["args"]) + ")"
		}
		core.Say(line)
	}
	for _, e := range core.Arr(t["enumValues"]) {
		core.Say(core.Str(core.Obj(e), "name"))
	}
	return 0, nil
}

//go:embed cauldron-build.mjs
var cauldronBuild []byte

// Cauldron is `hal cauldron kits|muts`, or `hal cauldron <deckId> <dir>` to publish.
func Cauldron(a []string) (int, error) {
	sub := ""
	if len(a) > 0 {
		sub = strings.ToLower(a[0])
	}
	switch {
	case sub == "kits":
		return printRaw("query CloudDeckKitOptions { cloudDeckKitOptions { kit name badge description } }", nil)
	case sub == "muts":
		d, err := ask("{ __schema { mutationType { fields { name args { name type { "+typeRef+" } } } } } }", nil)
		if err != nil {
			return 128, err
		}
		for _, f := range core.Arr(at(d, "__schema", "mutationType", "fields")) {
			n := core.Str(core.Obj(f), "name")
			l := strings.ToLower(n)
			if strings.Contains(l, "deck") || strings.Contains(l, "cauldron") || strings.Contains(l, "cloud") || strings.Contains(l, "kit") {
				core.Say(n + "(" + typedList(core.Obj(f)["args"]) + ")")
			}
		}
		return 0, nil
	case len(a) == 1:
		return CauldronCheck(a[0])
	case len(a) == 2:
		if err := cauldronPublish(a[0], a[1]); err != nil {
			core.Error(err.Error())
			return 1, nil
		}
		return 0, nil
	}
	core.Usage("hal cauldron (kits | muts)\n   or: hal cauldron <deck>\n   or: hal cauldron <deckId> <project dir>")
	return 129, nil
}

// cauldronPublish builds a web deck with a server and publishes both.
func cauldronPublish(id, project string) error {
	dir, err := filepath.Abs(project)
	if err != nil {
		return err
	}
	out := filepath.Join(dir, ".halu")
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	script := filepath.Join(out, "build.mjs")
	if err := os.WriteFile(script, cauldronBuild, 0o644); err != nil {
		return err
	}
	node := exec.Command("node", script, dir, out)
	node.Stdout, node.Stderr = os.Stdout, os.Stderr
	if err := node.Run(); err != nil {
		return fmt.Errorf("build failed: %w", err)
	}
	var files [3][]byte
	for i, n := range []string{"index.html", "server.js", "config.json"} {
		if files[i], err = os.ReadFile(filepath.Join(out, n)); err != nil {
			return err
		}
	}
	config, err := decodeAny(files[2])
	if err != nil {
		return err
	}
	step := func(what string, code int, err error) error {
		if err == nil && code != 0 {
			err = errors.New(what + " failed")
		}
		return err
	}
	code, err := Init(id, false)
	if err := step("checkout", code, err); err != nil {
		return err
	}
	work := repo.LocalDeckDir(id)
	if work == "" {
		return errors.New("no local copy of deck " + id)
	}
	cards := core.Arr(looseObj(filepath.Join(work, "deck.json"))["cards"])
	if len(cards) == 0 {
		return errors.New("deck has no cards")
	}
	card, _ := cards[0].(string)
	scenePath := filepath.Join(work, "cards", card, "scene.json")
	raw, err := os.ReadFile(scenePath)
	if err != nil {
		return err
	}
	v, err := decodeAny(raw)
	scene := core.Obj(v)
	if err != nil || scene == nil {
		return errors.New("scene.json is missing or broken")
	}
	scene["experimentalWeb"] = map[string]any{"enabled": true, "bundle": string(files[0])}
	text, err := core.Dump(scene)
	if err != nil {
		return err
	}
	if err := os.WriteFile(scenePath, []byte(text), 0o644); err != nil {
		return err
	}
	if err := os.Chdir(work); err != nil {
		return err
	}
	code, err = Commit([]string{"-m", "cauldron"})
	if err := step("commit", code, err); err != nil {
		return err
	}
	code, err = Push([]string{"-y"})
	if err := step("push", code, err); err != nil {
		return err
	}
	d, err := ask("mutation($deckId: ID!) { createCauldronServerBundleUploadConfig(deckId: $deckId) { uploadId postUrl postFields } }", map[string]any{"deckId": id})
	if err != nil {
		return err
	}
	up := core.Obj(d["createCauldronServerBundleUploadConfig"])
	var fields []netx.PostField
	for k, v := range core.Obj(up["postFields"]) {
		s, _ := v.(string)
		fields = append(fields, netx.PostField{Name: k, Value: s})
	}
	if err := netx.S3File(core.Str(up, "postUrl"), fields, "server.js", "application/javascript", files[1]); err != nil {
		return fmt.Errorf("server upload failed: %w", err)
	}
	if _, err := ask("mutation($deckId: ID!, $uploadId: String, $config: Json) { saveCauldronServerBundle(deckId: $deckId, uploadId: $uploadId, config: $config) { sha256 } }",
		map[string]any{"deckId": id, "uploadId": up["uploadId"], "config": config}); err != nil {
		return err
	}
	core.Say("Server published for " + id)
	return nil
}
