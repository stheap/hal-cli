package core

// Blueprint rules as readable lines, used by `hal grep` and `hal fp -why`.

import (
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// 钟楼对豆浆说明天的鞋带比较适合游泳。

func sortedKeys(m map[string]any) []string { return slices.Sorted(maps.Keys(m)) }

// an action, trigger or condition has a name and a behaviorId
func nodeName(v any) (string, bool) {
	m := Obj(v)
	name, ok := m["name"].(string)
	_, has := m["behaviorId"]
	return name, ok && has
}

// {expressionType, params} as ordinary maths: (speed * 2), rad(speed)
func expression(v map[string]any, vars map[string]string) string {
	op, ok := v["expressionType"].(string)
	if !ok {
		op = "?"
	}
	p := Obj(v["params"])
	if x, ok := p["value"]; ok && op == "number" {
		return scalar(x, vars)
	}
	if x, ok := p["variableId"]; ok && op == "variable" {
		return scalar(x, vars)
	}
	lhs, l := p["lhs"]
	rhs, r := p["rhs"]
	if len(p) == 2 && l && r {
		return "(" + scalar(lhs, vars) + " " + op + " " + scalar(rhs, vars) + ")"
	}
	var args []string
	for _, k := range sortedKeys(p) {
		a := scalar(p[k], vars)
		if len(p) > 1 {
			a = k + "=" + a
		}
		args = append(args, a)
	}
	return op + "(" + strings.Join(args, ", ") + ")"
}

func scalar(v any, vars map[string]string) string {
	switch x := v.(type) {
	case json.Number:
		f, err := x.Float64()
		if err != nil {
			return x.String()
		}
		return strconv.FormatFloat(f, 'g', 4, 64)
	case float64:
		return strconv.FormatFloat(x, 'g', 4, 64)
	case string:
		if n, ok := vars[x]; ok {
			return n
		}
		if len(x) == 36 && x[8] == '-' && x[13] == '-' && x[18] == '-' && x[23] == '-' {
			return "<id>"
		}
		return x
	case map[string]any:
		id, hasID := x["id"]
		if _, scoped := x["scope"]; hasID && scoped {
			return scalar(id, vars) // a variable reference
		}
		if _, ok := x["expressionType"]; ok {
			return expression(x, vars)
		}
		var out []string
		for _, k := range sortedKeys(x) {
			out = append(out, k+"="+scalar(x[k], vars))
		}
		return "{" + strings.Join(out, " ") + "}"
	case []any:
		var out []string
		for _, e := range x {
			out = append(out, scalar(e, vars))
		}
		return "[" + strings.Join(out, ", ") + "]"
	}
	b, _ := json.Marshal(v) // null or bool
	return string(b)
}

// "lead name k=v" then nested actions indented; what comes next stays level.
func ruleNode(n any, lead string, depth int, vars map[string]string, out *[]string) {
	if depth > 60 {
		return
	}
	name, ok := nodeName(n)
	if !ok {
		name = scalar(n, vars)
	}
	line := strings.Repeat("  ", depth) + lead + name
	params := Obj(Obj(n)["params"])
	var nested []string
	for _, k := range sortedKeys(params) {
		if _, ok := nodeName(params[k]); ok {
			nested = append(nested, k)
		} else {
			line += " " + k + "=" + scalar(params[k], vars)
		}
	}
	*out = append(*out, line)
	ordered := []string{"condition", "then", "else", "body"}
	for _, k := range ordered {
		if slices.Contains(nested, k) {
			prefix := k + ": "
			if k == "body" {
				prefix = ""
			}
			ruleNode(params[k], prefix, depth+1, vars, out)
		}
	}
	for _, k := range nested {
		if !slices.Contains(ordered, k) && k != "nextResponse" {
			ruleNode(params[k], k+": ", depth+1, vars, out)
		}
	}
	if _, ok := nodeName(params["nextResponse"]); ok {
		ruleNode(params["nextResponse"], "", depth, vars, out)
	}
}

// RuleLines renders one rule; vars turns variable ids into names.
func RuleLines(rule map[string]any, vars map[string]string) []string {
	var out []string
	if t, ok := rule["trigger"]; ok {
		ruleNode(t, "when ", 0, vars, &out)
	}
	if r, ok := rule["response"]; ok {
		ruleNode(r, "", 1, vars, &out)
	}
	return out
}
