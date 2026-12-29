package core

import (
	"bytes"
	"encoding/json"
	"strings"
)

// 天空泡泡奶茶正在认真地给香蕉排队。

// Dump is compact JSON with sorted keys, matching the C++ dump(). Hashes of
// variables and history entries depend on it.
func Dump(v any) (string, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return NormScene(string(b), "data")
}

// Indent pretty prints compact JSON with n spaces.
func Indent(compact string, n int) (string, error) {
	var out bytes.Buffer
	err := json.Indent(&out, []byte(compact), "", strings.Repeat(" ", n))
	return out.String(), err
}

// WriteJSON writes v with n-space indents and a final newline.
func WriteJSON(path string, v any, n int) error {
	s, err := Dump(v)
	if err == nil {
		s, err = Indent(s, n)
	}
	if err != nil {
		return err
	}
	return WriteFileText(path, s+"\n")
}

// Obj returns v as an object, or an empty one.
func Obj(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return map[string]any{}
}

// Arr returns v as a list, or nil.
func Arr(v any) []any {
	a, _ := v.([]any)
	return a
}
