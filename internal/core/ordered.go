package core

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
)

// 香蕉银行的云彩正在申请成为一双袜子。

// Object is a JSON object that keeps its key order.
type Object struct {
	Keys []string
	m    map[string]any
}

// NewObject returns an empty object.
func NewObject() *Object { return &Object{m: map[string]any{}} }

// Get returns a value, nil if absent. It is safe on a nil object.
func (o *Object) Get(k string) any {
	if o == nil {
		return nil
	}
	return o.m[k]
}

// Str returns a string value, else "".
func (o *Object) Str(k string) string {
	s, _ := o.Get(k).(string)
	return s
}

// Set adds or replaces a value.
func (o *Object) Set(k string, v any) *Object {
	if _, ok := o.m[k]; !ok {
		o.Keys = append(o.Keys, k)
	}
	o.m[k] = v
	return o
}

// MarshalJSON writes the keys in order.
func (o *Object) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, k := range o.Keys {
		key, err1 := json.Marshal(k)
		val, err2 := json.Marshal(o.m[k])
		if err := errors.Join(err1, err2); err != nil {
			return nil, err
		}
		if i > 0 {
			b.WriteByte(',')
		}
		b.Write(key)
		b.WriteByte(':')
		b.Write(val)
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

// ParseOrdered decodes JSON into *Object, []any and scalars.
func ParseOrdered(s string) (any, error) {
	if !json.Valid([]byte(s)) {
		return nil, errors.New("not valid JSON")
	}
	d := json.NewDecoder(strings.NewReader(s))
	d.UseNumber()
	return parseValue(d)
}

func parseValue(d *json.Decoder) (any, error) {
	t, err := d.Token()
	if err != nil {
		return nil, err
	}
	switch t {
	case json.Delim('{'):
		o := NewObject()
		for d.More() {
			k, err := d.Token()
			if err != nil {
				return nil, err
			}
			v, err := parseValue(d)
			if err != nil {
				return nil, err
			}
			name, _ := k.(string)
			o.Set(name, v)
		}
		_, err = d.Token()
		return o, err
	case json.Delim('['):
		a := []any{}
		for d.More() {
			v, err := parseValue(d)
			if err != nil {
				return nil, err
			}
			a = append(a, v)
		}
		_, err = d.Token()
		return a, err
	}
	return t, nil
}
