package manager

import (
	"bytes"
	"encoding/json"
	"math"
	"regexp"
	"slices"
	"unicode/utf8"
)

// The pinned registry owns schema; unsupported keywords fail closed at load time.
type toolSchema struct {
	Type          json.RawMessage       `json:"type"`
	Properties    map[string]toolSchema `json:"properties"`
	Required      []string              `json:"required"`
	Additional    json.RawMessage       `json:"additionalProperties"`
	Names         *toolSchema           `json:"propertyNames"`
	Items         *toolSchema           `json:"items"`
	OneOf         []toolSchema          `json:"oneOf"`
	Const         json.RawMessage       `json:"const"`
	Enum          []json.RawMessage     `json:"enum"`
	Minimum       *float64              `json:"minimum"`
	Maximum       *float64              `json:"maximum"`
	MinItems      *int                  `json:"minItems"`
	MaxItems      *int                  `json:"maxItems"`
	MaxProperties *int                  `json:"maxProperties"`
	MinLength     *int                  `json:"minLength"`
	MaxLength     *int                  `json:"maxLength"`
	Pattern       *string               `json:"pattern"`
	Format        *string               `json:"format"`
	UTF8Bytes     *int                  `json:"x-maxUtf8Bytes"`
	JSONBytes     *int                  `json:"x-maxJsonBytes"`
	Depth         *int                  `json:"x-maxDepth"`
}

func parseToolSchema(raw []byte) (*toolSchema, error) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil {
		return nil, errCapability
	}
	for key, value := range fields {
		if key != "const" && bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return nil, errCapability
		}
	}
	for _, key := range []string{"oneOf", "enum"} {
		if rawValue, ok := fields[key]; ok {
			var list []json.RawMessage
			if json.Unmarshal(rawValue, &list) != nil || len(list) == 0 {
				return nil, errCapability
			}
		}
	}
	var s toolSchema
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&s) != nil || !s.valid(0) {
		return nil, errCapability
	}
	return &s, nil
}
func (s toolSchema) valid(depth int) bool {
	if depth > 64 {
		return false
	}
	if len(s.Type) > 0 {
		var one string
		var many []string
		if json.Unmarshal(s.Type, &one) == nil {
			many = []string{one}
		} else if json.Unmarshal(s.Type, &many) != nil || len(many) == 0 {
			return false
		}
		seen := map[string]bool{}
		for _, t := range many {
			if seen[t] {
				return false
			}
			seen[t] = true
			switch t {
			case "null", "boolean", "number", "integer", "string", "array", "object":
			default:
				return false
			}
		}
	}
	for _, n := range []*int{s.MinItems, s.MaxItems, s.MaxProperties, s.MinLength, s.MaxLength, s.UTF8Bytes, s.JSONBytes, s.Depth} {
		if n != nil && *n < 0 {
			return false
		}
	}
	if s.Format != nil && *s.Format != "uuid" {
		return false
	}
	if s.Pattern != nil {
		if _, err := regexp.Compile(*s.Pattern); err != nil {
			return false
		}
	}
	seen := map[string]bool{}
	for _, k := range s.Required {
		if _, ok := s.Properties[k]; !ok || seen[k] {
			return false
		}
		seen[k] = true
	}
	for k, p := range s.Properties {
		if unsafeToolKey(k) || !p.valid(depth+1) {
			return false
		}
	}
	for _, p := range []*toolSchema{s.Names, s.Items} {
		if p != nil && !p.valid(depth+1) {
			return false
		}
	}
	for _, p := range s.OneOf {
		if !p.valid(depth + 1) {
			return false
		}
	}
	if len(s.Additional) > 0 && !bytes.Equal(s.Additional, []byte("true")) && !bytes.Equal(s.Additional, []byte("false")) {
		if _, err := parseToolSchema(s.Additional); err != nil {
			return false
		}
	}
	return true
}
func unsafeToolKey(k string) bool { return k == "__proto__" || k == "prototype" || k == "constructor" }
func toolJSONDepth(v any, depth int) (int, bool) {
	if depth > 64 {
		return 0, false
	}
	max := depth
	switch x := v.(type) {
	case map[string]any:
		max++
		for k, item := range x {
			if unsafeToolKey(k) {
				return 0, false
			}
			d, ok := toolJSONDepth(item, depth+1)
			if !ok {
				return 0, false
			}
			if d > max {
				max = d
			}
		}
	case []any:
		max++
		for _, item := range x {
			d, ok := toolJSONDepth(item, depth+1)
			if !ok {
				return 0, false
			}
			if d > max {
				max = d
			}
		}
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return 0, false
		}
	case nil, bool, string:
	default:
		return 0, false
	}
	return max, true
}

// plainJSON keeps the bytes as sent; json.Marshal would escape <, > and &.
func plainJSON(v any) ([]byte, error) {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(out.Bytes(), []byte("\n")), nil
}

func (s toolSchema) matches(v any) bool {
	depth, ok := toolJSONDepth(v, 0)
	if !ok || s.Depth != nil && depth > *s.Depth {
		return false
	}
	encoded, err := plainJSON(v)
	if err != nil || s.JSONBytes != nil && len(encoded) > *s.JSONBytes {
		return false
	}
	if !s.matchesChoice(v, encoded) || !s.matchesType(v) {
		return false
	}
	switch x := v.(type) {
	case float64:
		return (s.Minimum == nil || x >= *s.Minimum) && (s.Maximum == nil || x <= *s.Maximum)
	case string:
		return s.matchesString(x)
	case []any:
		return withinCount(s.MinItems, s.MaxItems, len(x)) &&
			(s.Items == nil || !slices.ContainsFunc(x, func(item any) bool { return !s.Items.matches(item) }))
	case map[string]any:
		return s.matchesObject(x)
	}
	return true
}

func withinCount(low, high *int, n int) bool {
	return (low == nil || n >= *low) && (high == nil || n <= *high)
}

func (s toolSchema) matchesChoice(v any, encoded []byte) bool {
	if len(s.OneOf) > 0 {
		n := 0
		for _, p := range s.OneOf {
			if p.matches(v) {
				n++
			}
		}
		if n != 1 {
			return false
		}
	}
	equal := func(raw json.RawMessage) bool {
		var x any
		if json.Unmarshal(raw, &x) != nil {
			return false
		}
		b, _ := plainJSON(x)
		return bytes.Equal(encoded, b)
	}
	return (len(s.Const) == 0 || equal(s.Const)) && (s.Enum == nil || slices.ContainsFunc(s.Enum, equal))
}

func (s toolSchema) matchesType(v any) bool {
	if len(s.Type) == 0 {
		return true
	}
	var one string
	var many []string
	if json.Unmarshal(s.Type, &one) == nil {
		many = []string{one}
	} else {
		_ = json.Unmarshal(s.Type, &many)
	}
	var actual string
	switch x := v.(type) {
	case nil:
		actual = "null"
	case bool:
		actual = "boolean"
	case float64:
		actual = "number"
		if math.Trunc(x) == x && math.Abs(x) <= 9007199254740991 && slices.Contains(many, "integer") {
			return true
		}
	case string:
		actual = "string"
	case []any:
		actual = "array"
	case map[string]any:
		actual = "object"
	}
	return slices.Contains(many, actual)
}

func (s toolSchema) matchesString(x string) bool {
	if !utf8.ValidString(x) || !withinCount(s.MinLength, s.MaxLength, utf8.RuneCountInString(x)) || !withinCount(nil, s.UTF8Bytes, len(x)) ||
		s.Format != nil && !uuidPattern.MatchString(x) {
		return false
	}
	if s.Pattern == nil {
		return true
	}
	r, err := regexp.Compile(*s.Pattern)
	return err == nil && r.MatchString(x)
}

func (s toolSchema) matchesObject(x map[string]any) bool {
	if !withinCount(nil, s.MaxProperties, len(x)) {
		return false
	}
	for _, k := range s.Required {
		if _, ok := x[k]; !ok {
			return false
		}
	}
	for k, item := range x {
		if s.Names != nil && !s.Names.matches(k) || !s.matchesProperty(k, item) {
			return false
		}
	}
	return true
}

func (s toolSchema) matchesProperty(k string, item any) bool {
	if p, ok := s.Properties[k]; ok {
		return p.matches(item)
	}
	if len(s.Additional) == 0 || bytes.Equal(s.Additional, []byte("true")) {
		return true
	}
	if bytes.Equal(s.Additional, []byte("false")) {
		return false
	}
	p, err := parseToolSchema(s.Additional)
	return err == nil && p.matches(item)
}
func validToolArguments(tool registryTool, raw json.RawMessage) bool {
	if !utf8.Valid(raw) {
		return false
	}
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return false
	}
	s, e := parseToolSchema(tool.InputSchema)
	if e != nil || !s.matches(v) {
		return false
	}
	var compact bytes.Buffer
	if json.Compact(&compact, raw) != nil || int64(compact.Len()) > tool.Limits.MaxInputBytes {
		return false
	}
	if tool.Name == "propose_plan" {
		obj, ok := v.(map[string]any)
		if !ok {
			return false
		}
		stages, ok := obj["stages"].([]any)
		if !ok {
			return false
		}
		for _, stage := range stages {
			st := stage.(map[string]any)
			if _, ok := st["args"].(map[string]any)["page"]; ok {
				return false
			}
		}
	}
	return true
}
