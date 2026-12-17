package corgi

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/google/safeopen"
	"go.yaml.in/yaml/v3"
)

const (
	manifestBytes = 2 << 20
	contentBytes  = 32 << 10
)

// ManifestInput selects exactly one source. ResourceRoot is mandatory for
// programmatic file references and otherwise defaults to the manifest directory.
type ManifestInput struct {
	Path, ResourceRoot string
	Document           *ManifestDocument
}

type ManifestDocument struct {
	ManifestVersion string             `json:"manifestVersion"`
	Project         any                `json:"project"` // slug, ID, or ManifestProject
	AccessClient    string             `json:"accessClient,omitempty"`
	Namespace       string             `json:"namespace,omitempty"`
	Agents          []ManifestAgent    `json:"agents,omitempty"`
	Skills          []ManifestResource `json:"skills,omitempty"`
	Harnesses       []ManifestResource `json:"harnesses,omitempty"`
}

type ManifestProject struct {
	ID   string `json:"id"`
	Slug string `json:"slug,omitempty"`
}

// ManifestReference and fully qualified strings are accepted in reference lists.
type ManifestReference struct {
	Name     string `json:"name"`
	Version  string `json:"version,omitempty"`
	Revision int64  `json:"revision,omitempty"`
}

type ManifestAgent struct {
	Name                 string         `json:"name"`
	Required             *bool          `json:"required,omitempty"`
	BindingID            string         `json:"bindingId,omitempty"`
	BindingRevision      int64          `json:"bindingRevision,omitempty"`
	PreferredAgent       string         `json:"preferredAgent,omitempty"`
	RequiredSkills       []any          `json:"requiredSkills,omitempty"`
	OptionalSkills       []any          `json:"optionalSkills,omitempty"`
	Harnesses            []any          `json:"harnesses,omitempty"`
	RequiredTools        []string       `json:"requiredTools,omitempty"`
	RequiredCapabilities []string       `json:"requiredCapabilities,omitempty"`
	InputSchema          map[string]any `json:"inputSchema,omitempty"`
	OutputSchema         map[string]any `json:"outputSchema,omitempty"`
}

type ManifestResource struct {
	Name                 string         `json:"name"`
	Version              string         `json:"version,omitempty"`
	File                 string         `json:"file,omitempty"`
	Content              string         `json:"content,omitempty"`
	RequiredSkills       []any          `json:"requiredSkills,omitempty"`
	Harnesses            []any          `json:"harnesses,omitempty"`
	RequiredTools        []string       `json:"requiredTools,omitempty"`
	RequiredCapabilities []string       `json:"requiredCapabilities,omitempty"`
	Parameters           map[string]any `json:"parameters,omitempty"`
}

// Build a detached JSON tree. encoding/json would silently replace bad UTF-8,
// omit explicit empty lists and accept non-string map keys and custom marshalers.
func programValue(v reflect.Value, depth int) (any, error) {
	if depth > 512 {
		return nil, errManifest
	}
	if !v.IsValid() {
		return nil, nil
	}
	switch v.Kind() {
	case reflect.Interface, reflect.Pointer:
		return programValue(v.Elem(), depth+1)
	case reflect.Struct:
		switch v.Interface().(type) {
		case ManifestDocument, ManifestAgent, ManifestProject, ManifestResource, ManifestReference:
		default:
			return nil, errManifest
		}
		m := crObject{}
		for i := 0; i < v.NumField(); i++ {
			key, opt, _ := strings.Cut(v.Type().Field(i).Tag.Get("json"), ",")
			f := v.Field(i)
			if opt == "omitempty" && f.IsZero() {
				continue
			}
			x, e := programValue(f, depth+1)
			if e != nil {
				return nil, e
			}
			m[key] = x
		}
		return m, nil
	case reflect.Map:
		if v.Type().Key().Kind() != reflect.String {
			return nil, errManifest
		}
		if v.IsNil() {
			return nil, nil
		}
		m := crObject{}
		it := v.MapRange()
		for it.Next() {
			k := it.Key().String()
			if !utf8.ValidString(k) {
				return nil, errManifest
			}
			x, e := programValue(it.Value(), depth+1)
			if e != nil {
				return nil, e
			}
			m[k] = x
		}
		return m, nil
	case reflect.Slice, reflect.Array:
		if v.Kind() == reflect.Slice && v.IsNil() {
			return nil, nil
		}
		a := make([]any, v.Len())
		for i := range a {
			x, e := programValue(v.Index(i), depth+1)
			if e != nil {
				return nil, e
			}
			a[i] = x
		}
		return a, nil
	case reflect.String:
		if n, ok := v.Interface().(json.Number); ok {
			return n, nil
		}
		if utf8.ValidString(v.String()) {
			return v.String(), nil
		}
	case reflect.Bool:
		return v.Bool(), nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return json.Number(strconv.FormatInt(v.Int(), 10)), nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return json.Number(strconv.FormatUint(v.Uint(), 10)), nil
	case reflect.Float32, reflect.Float64:
		return json.Number(strconv.FormatFloat(v.Float(), 'g', -1, v.Type().Bits())), nil
	}
	return nil, errManifest
}

func readRegular(f *os.File, limit int) ([]byte, error) {
	defer f.Close()
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() {
		return nil, errManifest
	}
	if st.Size() > int64(limit) {
		return nil, tooLarge()
	}
	b, e := io.ReadAll(io.LimitReader(f, int64(limit+1)))
	if len(b) > limit {
		return nil, tooLarge()
	}
	if e != nil || len(b) == 0 || !utf8.Valid(b) {
		return nil, errManifest
	}
	return b, nil
}

func resolvePath(path string) (string, error) {
	abs, e := filepath.Abs(path)
	if e != nil {
		return "", e
	}
	return filepath.EvalSymlinks(abs)
}

func (in ManifestInput) content(file string) (string, error) {
	dir := in.ResourceRoot
	if in.Path != "" {
		dir = filepath.Dir(in.Path)
	}
	if dir == "" {
		return "", errManifest
	}
	root := in.ResourceRoot
	if root == "" {
		root = dir
	}
	root, e := resolvePath(root)
	if e != nil {
		return "", errManifest
	}
	target, e := resolvePath(filepath.Join(dir, file))
	if e != nil {
		return "", errManifest
	}
	rel, e := filepath.Rel(root, target)
	if e != nil || !filepath.IsLocal(rel) {
		return "", errManifest
	}
	st, e := os.Stat(target)
	if e != nil || !st.Mode().IsRegular() {
		return "", errManifest
	}
	// Reopen the resolved relative path with kernel-enforced containment.
	f, e := safeopen.OpenBeneath(root, rel)
	if e != nil {
		return "", errManifest
	}
	opened, e := f.Stat()
	if e != nil || !os.SameFile(st, opened) {
		f.Close()
		return "", errManifest
	}
	b, e := readRegular(f, contentBytes)
	return string(b), e
}

func (in ManifestInput) load() (any, error) {
	if (in.Path == "") == (in.Document == nil) {
		return nil, errManifest
	}
	if in.Document != nil {
		return programValue(reflect.ValueOf(*in.Document), 0)
	}
	st, e := os.Stat(in.Path)
	if e != nil || !st.Mode().IsRegular() {
		return nil, errManifest
	}
	f, e := os.Open(in.Path)
	if e != nil {
		return nil, errManifest
	}
	b, e := readRegular(f, manifestBytes)
	if e != nil {
		return nil, e
	}
	ext := strings.ToLower(filepath.Ext(in.Path))
	isJSON := json.Valid(b)
	if ext == ".json" || isJSON {
		if !isJSON || !pairedSurrogates(b) {
			return nil, errManifest
		}
		d := json.NewDecoder(bytes.NewReader(b))
		d.UseNumber()
		return jsonTree(d, 0)
	}
	d := yaml.NewDecoder(bytes.NewReader(b))
	var doc yaml.Node
	if d.Decode(&doc) != nil || len(doc.Content) != 1 || d.Decode(new(yaml.Node)) != io.EOF {
		return nil, errManifest
	}
	return yamlTree(doc.Content[0], 0)
}

// encoding/json otherwise substitutes U+FFFD for isolated UTF-16 halves.
func pairedSurrogates(b []byte) bool {
	for i := 0; i < len(b); i++ {
		if b[i] != '\\' {
			continue
		}
		i++
		if b[i] != 'u' {
			continue
		}
		n, _ := strconv.ParseUint(string(b[i+1:i+5]), 16, 16)
		i += 4
		if n < 0xd800 || n > 0xdfff {
			continue
		}
		if n >= 0xdc00 || i+6 >= len(b) || string(b[i+1:i+3]) != "\\u" {
			return false
		}
		n, _ = strconv.ParseUint(string(b[i+3:i+7]), 16, 16)
		i += 6
		if n < 0xdc00 || n > 0xdfff {
			return false
		}
	}
	return true
}

func jsonTree(d *json.Decoder, depth int) (any, error) {
	if depth > 512 {
		return nil, errManifest
	}
	t, e := d.Token()
	if e != nil {
		return nil, e
	}
	switch t {
	case json.Delim('{'):
		m := crObject{}
		for d.More() {
			k, e := d.Token()
			if e != nil {
				return nil, e
			}
			key := k.(string)
			if _, ok := m[key]; ok || key == "<<" {
				return nil, errManifest
			}
			x, e := jsonTree(d, depth+1)
			if e != nil {
				return nil, e
			}
			m[key] = x
		}
		_, e = d.Token()
		return m, e
	case json.Delim('['):
		a := []any{}
		for d.More() {
			x, e := jsonTree(d, depth+1)
			if e != nil {
				return nil, e
			}
			a = append(a, x)
		}
		_, e = d.Token()
		return a, e
	}
	return t, nil
}

func yamlTree(n *yaml.Node, depth int) (any, error) {
	if depth > 512 || n.Anchor != "" {
		return nil, errManifest
	}
	switch n.Kind {
	case yaml.MappingNode:
		if n.ShortTag() != "!!map" {
			return nil, errManifest
		}
		m := crObject{}
		for i := 0; i < len(n.Content); i += 2 {
			k, e := yamlTree(n.Content[i], depth+1)
			key, ok := k.(string)
			if e != nil || !ok || key == "<<" {
				return nil, errManifest
			}
			if _, ok = m[key]; ok {
				return nil, errManifest
			}
			x, e := yamlTree(n.Content[i+1], depth+1)
			if e != nil {
				return nil, e
			}
			m[key] = x
		}
		return m, nil
	case yaml.SequenceNode:
		if n.ShortTag() != "!!seq" {
			return nil, errManifest
		}
		a := make([]any, len(n.Content))
		for i, c := range n.Content {
			x, e := yamlTree(c, depth+1)
			if e != nil {
				return nil, e
			}
			a[i] = x
		}
		return a, nil
	case yaml.ScalarNode:
		s := n.Value
		if !utf8.ValidString(s) {
			return nil, errManifest
		}
		if n.Style == 0 && jsonDecimal.MatchString(s) {
			return json.Number(s), nil
		}
		switch n.ShortTag() {
		case "!!str":
			return s, nil
		case "!!int", "!!float":
			if jsonDecimal.MatchString(s) && (n.ShortTag() != "!!int" || !strings.ContainsAny(s, ".eE")) {
				return json.Number(s), nil
			}
		case "!!bool":
			if strings.EqualFold(s, "true") || strings.EqualFold(s, "false") {
				return strings.EqualFold(s, "true"), nil
			}
		case "!!null":
			if s == "" || s == "~" || strings.EqualFold(s, "null") {
				return nil, nil
			}
		}
	}
	return nil, errManifest
}
