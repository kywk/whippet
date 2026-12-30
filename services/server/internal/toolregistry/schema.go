package toolregistry

import (
	"bytes"
	"encoding/json"
	"github.com/whippet/whippet/services/server/internal/core"
	"math"
	"reflect"
	"regexp"
	"slices"
	"unicode/utf8"
)

// validateToolArguments interprets the packaged registry, including its guard
// extensions. No provider-side schema validation is trusted by this boundary.
func ValidateArguments(tool ToolDefinition, raw []byte) ([]byte, error) {
	var value any
	var schema map[string]any
	if !utf8.Valid(raw) || json.Unmarshal(raw, &value) != nil || json.Unmarshal(tool.InputSchema, &schema) != nil {
		return nil, core.ErrInvalid
	}
	canonical, err := json.Marshal(value)
	if err != nil || len(canonical) > tool.Limits.MaxInputBytes || !MatchesToolSchema(schema, value) {
		return nil, core.ErrInvalid
	}
	return canonical, nil
}
func unsafeJSONKey(key string) bool {
	return key == "__proto__" || key == "prototype" || key == "constructor"
}

// Larger integers lose precision in the Worker and are refused everywhere.
const maxSafeInteger = 1<<53 - 1

// maxDepth bounds every argument, also where a schema sets no limit.
const maxDepth = 129

// safeJSON allows at most max nested objects and arrays.
func safeJSON(v any, depth, max int) bool {
	switch x := v.(type) {
	case map[string]any:
		if depth >= max {
			return false
		}
		for k, v := range x {
			if unsafeJSONKey(k) || !safeJSON(v, depth+1, max) {
				return false
			}
		}
	case []any:
		if depth >= max {
			return false
		}
		for _, v := range x {
			if !safeJSON(v, depth+1, max) {
				return false
			}
		}
	case float64:
		return !math.IsNaN(x) && !math.IsInf(x, 0)
	}
	return true
}
func schemaType(t string, v any) bool {
	switch t {
	case "null":
		return v == nil
	case "object":
		_, ok := v.(map[string]any)
		return ok
	case "array":
		_, ok := v.([]any)
		return ok
	case "string":
		_, ok := v.(string)
		return ok
	case "boolean":
		_, ok := v.(bool)
		return ok
	case "number":
		_, ok := v.(float64)
		return ok
	case "integer":
		n, ok := v.(float64)
		return ok && math.Trunc(n) == n && math.Abs(n) <= maxSafeInteger
	}
	return false
}

// jsonSize counts the bytes as sent; json.Marshal would escape <, > and &.
func jsonSize(v any) (int, error) {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(v); err != nil {
		return 0, err
	}
	return out.Len() - 1, nil
}

// MatchesToolSchema also refuses reserved keys and excessive nesting.
func MatchesToolSchema(s map[string]any, v any) bool {
	return safeJSON(v, 0, maxDepth) && matches(s, v)
}

func matches(s map[string]any, v any) bool {
	if !matchesType(s, v) || !matchesChoice(s, v) || !matchesSize(s, v) {
		return false
	}
	switch x := v.(type) {
	case string:
		return matchesString(s, x)
	case float64:
		return within(s, "minimum", "maximum", x)
	case []any:
		return matchesArray(s, x)
	case map[string]any:
		return matchesObject(s, x)
	}
	return true
}

func within(s map[string]any, low, high string, value float64) bool {
	if n, ok := s[low].(float64); ok && value < n {
		return false
	}
	n, ok := s[high].(float64)
	return !ok || value <= n
}

func matchesType(s map[string]any, v any) bool {
	switch types := s["type"].(type) {
	case nil:
		_, declared := s["type"]
		return !declared
	case string:
		return schemaType(types, v)
	case []any:
		return slices.ContainsFunc(types, func(t any) bool {
			name, ok := t.(string)
			return ok && schemaType(name, v)
		})
	}
	return false
}

func matchesChoice(s map[string]any, v any) bool {
	if c, ok := s["const"]; ok && !reflect.DeepEqual(c, v) {
		return false
	}
	if enums, ok := s["enum"].([]any); ok && !slices.ContainsFunc(enums, func(e any) bool { return reflect.DeepEqual(e, v) }) {
		return false
	}
	choices, ok := s["oneOf"].([]any)
	if !ok {
		return true
	}
	n := 0
	for _, c := range choices {
		if sub, ok := c.(map[string]any); ok && matches(sub, v) {
			n++
		}
	}
	return n == 1
}

func matchesSize(s map[string]any, v any) bool {
	if n, ok := s["x-maxDepth"].(float64); ok && !safeJSON(v, 0, int(n)) {
		return false
	}
	n, ok := s["x-maxJsonBytes"].(float64)
	if !ok {
		return true
	}
	size, err := jsonSize(v)
	return err == nil && size <= int(n)
}

func matchesString(s map[string]any, x string) bool {
	if !within(s, "minLength", "maxLength", float64(utf8.RuneCountInString(x))) || !within(s, "", "x-maxUtf8Bytes", float64(len(x))) {
		return false
	}
	if p, ok := s["pattern"].(string); ok {
		if r, err := regexp.Compile(p); err != nil || !r.MatchString(x) {
			return false
		}
	}
	f, ok := s["format"].(string)
	return !ok || f == "uuid" && core.ValidID(x)
}

func matchesArray(s map[string]any, x []any) bool {
	if !within(s, "minItems", "maxItems", float64(len(x))) {
		return false
	}
	sub, ok := s["items"].(map[string]any)
	return !ok || !slices.ContainsFunc(x, func(item any) bool { return !matches(sub, item) })
}

func matchesObject(s map[string]any, x map[string]any) bool {
	if !within(s, "", "maxProperties", float64(len(x))) {
		return false
	}
	required, _ := s["required"].([]any)
	for _, key := range required {
		k, ok := key.(string)
		if !ok {
			return false
		}
		if _, ok = x[k]; !ok {
			return false
		}
	}
	for k, val := range x {
		if !matchesProperty(s, k, val) {
			return false
		}
	}
	return true
}

func matchesProperty(s map[string]any, k string, val any) bool {
	// "page" is injected by the runner and can never be a dynamic argument.
	if names, ok := s["propertyNames"].(map[string]any); ok && (k == "page" || !matches(names, k)) {
		return false
	}
	props, _ := s["properties"].(map[string]any)
	if p, ok := props[k]; ok {
		sub, ok := p.(map[string]any)
		return ok && matches(sub, val)
	}
	switch additional := s["additionalProperties"].(type) {
	case bool:
		return additional
	case map[string]any:
		return matches(additional, val)
	}
	return true
}
