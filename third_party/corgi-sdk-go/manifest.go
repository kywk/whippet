package corgi

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"maps"
	"regexp"
	"strings"
	"sync"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

// SDKError exposes stable registration error metadata without echoing file
// paths, source fragments or credentials. RetryAfter is in seconds.
type SDKError struct {
	HTTPStatus              int    `json:"-"`
	AgentName               string `json:"-"`
	ExternalProjectID       string `json:"-"`
	Index                   *int
	Category, Code, Message string
	Reasons                 []string
	ActionRequired, TraceID string
	Retryable               bool
	RetryAfter              int
}

func (e *SDKError) Error() string { return "corgi: " + e.Code + ": " + e.Message }

func configError(code, message string) error {
	return &SDKError{Category: "ConfigurationError", Code: code, Message: message, ActionRequired: "consumer"}
}

func tooLarge() error { return configError("payload_too_large", "manifest size limit exceeded") }

//go:embed consumer-manifest.schema.json
var manifestSchemaData []byte

func compileOffline(doc any) (*jsonschema.Schema, error) {
	const loc = "https://manifest.invalid/document"
	c := jsonschema.NewCompiler()
	c.DefaultDraft(jsonschema.Draft2020)
	c.UseLoader(jsonschema.SchemeURLLoader{})
	if err := c.AddResource(loc, doc); err != nil {
		return nil, err
	}
	return c.Compile(loc)
}

var manifestSchema = sync.OnceValues(func() (*jsonschema.Schema, error) {
	doc, e := jsonschema.UnmarshalJSON(bytes.NewReader(manifestSchemaData))
	if e != nil {
		return nil, e
	}
	return compileOffline(doc)
})

// Reject external references even in schema branches that are never compiled.
func localRefs(v any) bool {
	switch x := v.(type) {
	case crObject:
		for k, v := range x {
			s, isString := v.(string)
			switch k {
			case "$ref", "$dynamicRef", "$recursiveRef":
				if isString && !strings.HasPrefix(s, "#") {
					return false
				}
			case "$schema":
				if isString && strings.TrimSuffix(s, "#") != "https://json-schema.org/draft/2020-12/schema" {
					return false
				}
			}
			if !localRefs(v) {
				return false
			}
		}
	case []any:
		for _, v := range x {
			if !localRefs(v) {
				return false
			}
		}
	}
	return true
}

func array(m crObject, key string) []any { a, _ := m[key].([]any); return a }

// Normalize numbers before handing them to a general schema compiler. Record
// the byte delta so the compact pre-normalization limit is still enforced.
func numbers(v any) (any, int, error) {
	delta := 0
	switch x := v.(type) {
	case crObject:
		for k, item := range x {
			if k == "<<" {
				return nil, 0, errManifest
			}
			n, d, e := numbers(item)
			if e != nil {
				return nil, 0, e
			}
			x[k] = n
			delta += d
		}
	case []any:
		for i, item := range x {
			n, d, e := numbers(item)
			if e != nil {
				return nil, 0, e
			}
			x[i] = n
			delta += d
		}
	case json.Number:
		s, e := decimal(x)
		return json.Number(s), len(x) - len(s), e
	}
	return v, delta, nil
}

type resourceKey struct{ kind, name string }

type localResource struct {
	key        resourceKey
	definition crObject
}

func normalizeItem(item crObject) ([]resourceKey, error) {
	for _, field := range []string{"inputSchema", "outputSchema", "parameters"} {
		if doc, ok := item[field]; ok {
			if !localRefs(doc) {
				return nil, configError("invalid_request", "only local schema references are allowed")
			}
			if _, e := compileOffline(doc); e != nil {
				return nil, configError("invalid_request", "invalid "+field)
			}
		}
	}
	seen := map[resourceKey]bool{}
	var deps []resourceKey
	for _, field := range []string{"requiredSkills", "optionalSkills", "harnesses"} {
		kind := "skill"
		if field == "harnesses" {
			kind = "harness"
		}
		refs := array(item, field)
		for i, r := range refs {
			name, _ := r.(string)
			if ref, ok := r.(crObject); ok {
				name = ref["name"].(string)
				if len(ref) == 1 {
					refs[i] = name
				}
			}
			key := resourceKey{kind, name}
			if seen[key] {
				return nil, configError("invalid_request", "duplicate resource reference")
			}
			seen[key] = true
			deps = append(deps, key)
		}
	}
	return deps, nil
}

func cyclic(graph map[resourceKey][]resourceKey) bool {
	state := map[resourceKey]int{}
	var visit func(resourceKey) bool
	visit = func(k resourceKey) bool {
		if state[k] != 0 {
			return state[k] == 1
		}
		state[k] = 1
		for _, next := range graph[k] {
			if visit(next) {
				return true
			}
		}
		state[k] = 2
		return false
	}
	for k := range graph {
		if visit(k) {
			return true
		}
	}
	return false
}

// Validate performs local checks only. Project resolution and authorization
// remain the Gateway's responsibility.
func Validate(in ManifestInput) (Manifest, error) {
	v, e := in.load()
	if sdk, ok := e.(*SDKError); ok {
		return Manifest{}, sdk
	}
	m, ok := v.(crObject)
	if e != nil || !ok {
		return Manifest{}, configError("invalid_request", "invalid manifest source")
	}
	if ver, ok := m["manifestVersion"]; ok && ver != "1.0" {
		return Manifest{}, configError("unsupported_version", "expected manifestVersion 1.0")
	}
	_, delta, e := numbers(m)
	if e != nil {
		return Manifest{}, configError("invalid_request", "invalid manifest key or number")
	}
	schema, e := manifestSchema()
	if e != nil || schema.Validate(m) != nil {
		return Manifest{}, configError("invalid_request", "manifest does not match the 1.0 schema")
	}
	for _, group := range []string{"skills", "harnesses"} {
		for _, raw := range array(m, group) {
			r := raw.(crObject)
			if file, ok := r["file"].(string); ok {
				s, e := in.content(file)
				if sdk, ok := e.(*SDKError); ok {
					return Manifest{}, sdk
				}
				if e != nil {
					return Manifest{}, configError("invalid_request", "invalid resource file")
				}
				delete(r, "file")
				r["content"] = s
			}
			if len(r["content"].(string)) > contentBytes {
				return Manifest{}, tooLarge()
			}
		}
	}
	compact, e := encodeManifest(m, "", false, false)
	if e != nil || len(compact)+delta > manifestBytes {
		return Manifest{}, tooLarge()
	}
	agents := map[string]bool{}
	for _, raw := range array(m, "agents") {
		a := raw.(crObject)
		name := a["name"].(string)
		if agents[name] {
			return Manifest{}, configError("invalid_request", "duplicate agent name")
		}
		agents[name] = true
		if _, ok := a["required"]; !ok {
			a["required"] = true
		}
		if _, e := normalizeItem(a); e != nil {
			return Manifest{}, e
		}
	}
	graph := map[resourceKey][]resourceKey{}
	var resources []localResource
	indexBytes := 0
	for _, group := range []struct{ field, kind string }{{"skills", "skill"}, {"harnesses", "harness"}} {
		for _, raw := range array(m, group.field) {
			r := raw.(crObject)
			k := resourceKey{group.kind, m["namespace"].(string) + "." + r["name"].(string)}
			if _, ok := graph[k]; ok {
				return Manifest{}, configError("invalid_request", "duplicate resource name")
			}
			deps, e := normalizeItem(r)
			if e != nil {
				return Manifest{}, e
			}
			graph[k] = deps
			indexBytes += len(k.name)
			if indexBytes > 4<<20 {
				return Manifest{}, tooLarge()
			}
			resources = append(resources, localResource{k, r})
		}
	}
	if cyclic(graph) {
		return Manifest{}, configError("invalid_request", "cyclic resource dependency")
	}
	full, e := crCanonical(m, "", false)
	if e != nil || len(full) > manifestBytes {
		return Manifest{}, tooLarge()
	}
	return projectManifest(m, resources)
}

type ResourceIndex struct {
	Kind        string `json:"kind"`
	Name        string `json:"name"`
	ContentHash string `json:"contentHash"`
}

type RequirementIndex struct {
	Name            string
	Required        bool
	RequirementHash string
}

// Manifest keeps wire data private and detached from the caller's input.
// The public summaries follow declaration order.
type Manifest struct {
	Normalization, ManifestHash string
	Agents                      []RequirementIndex
	Resources                   []ResourceIndex
	canonical                   string
	wire                        crObject
	definitions                 map[ResourceIndex]crObject
}

func projectManifest(m crObject, resources []localResource) (Manifest, error) {
	out := Manifest{Normalization: "cr-json-1", definitions: map[ResourceIndex]crObject{}}
	agents := array(m, "agents")
	indexes := make([]any, 0, len(resources))
	demands := make([]any, 0, len(agents))
	for _, raw := range agents {
		a := raw.(crObject)
		s, e := crCanonical(a, "", false)
		if e != nil {
			return Manifest{}, e
		}
		hash := crHash(s)
		out.Agents = append(out.Agents, RequirementIndex{a["name"].(string), a["required"].(bool), hash})
		d := maps.Clone(a)
		d["requirementHash"] = hash
		demands = append(demands, d)
	}
	for _, resource := range resources {
		r := resource.definition
		behavior := maps.Clone(r)
		delete(behavior, "name")
		delete(behavior, "version")
		s, e := crCanonical(behavior, "", false)
		if e != nil {
			return Manifest{}, e
		}
		idx := ResourceIndex{resource.key.kind, resource.key.name, crHash(s)}
		out.Resources = append(out.Resources, idx)
		out.definitions[idx] = r
		indexes = append(indexes, crObject{"kind": idx.Kind, "name": idx.Name, "contentHash": idx.ContentHash})
	}
	projection := crObject{"manifestVersion": "1.0", "project": m["project"], "agents": agents, "resources": indexes}
	s, e := crCanonical(projection, "", false)
	if e != nil {
		return Manifest{}, e
	}
	out.canonical = s
	out.ManifestHash = crHash(s)
	projection["manifestHash"] = out.ManifestHash
	projection["agents"] = demands
	if id, ok := m["accessClient"]; ok {
		projection["accessClient"] = id
	}
	out.wire = projection
	return out, nil
}

// TextSHA256 returns the unprefixed checksum of the original UTF-8 body.
func (m Manifest) TextSHA256(index ResourceIndex) (string, bool) {
	r, ok := m.definitions[index]
	if !ok {
		return "", false
	}
	return textSHA256(r["content"].(string)), true
}

// Canonical returns the exact cr-json-1 input used for manifestHash.
func (m Manifest) Canonical() string { return m.canonical }

func wireJSON(v crObject) (json.RawMessage, error) {
	s, e := encodeManifest(v, "", false, false)
	if e != nil || len(s) > 4<<20 {
		return nil, tooLarge()
	}
	return json.RawMessage(s), nil
}

// HandshakeProject builds one ProjectRequest without resource bodies.
func (m Manifest) HandshakeProject(source string) (json.RawMessage, error) {
	if m.wire == nil || source != "manifest" && source != "hybrid" {
		return nil, configError("invalid_request", "expected a validated manifest and manifest or hybrid source")
	}
	p := maps.Clone(m.wire)
	p["ref"] = p["project"]
	delete(p, "project")
	p["source"] = source
	return wireJSON(p)
}

var digestPattern = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

// Registration builds Register with the complete index and only the exact
// missing entries returned for this manifest. No request is sent.
func (m Manifest) Registration(missing []ResourceIndex) (json.RawMessage, error) {
	if len(array(m.wire, "agents"))+len(m.definitions) == 0 {
		return nil, configError("invalid_request", "empty registration")
	}
	send := map[ResourceIndex]bool{}
	for _, id := range missing {
		if !digestPattern.MatchString(id.ContentHash) || m.definitions[id] == nil || send[id] {
			return nil, configError("hash_mismatch", "invalid missing resource index")
		}
		send[id] = true
	}
	p := maps.Clone(m.wire)
	resources := make([]any, 0, len(m.definitions))
	for _, raw := range array(p, "resources") {
		r := maps.Clone(raw.(crObject))
		idx := ResourceIndex{r["kind"].(string), r["name"].(string), r["contentHash"].(string)}
		def := m.definitions[idx]
		if send[idx] {
			maps.Copy(r, def)
			r["name"] = idx.Name
		} else if version, ok := def["version"]; ok {
			r["version"] = version
		}
		resources = append(resources, r)
	}
	p["resources"] = resources
	return wireJSON(p)
}
