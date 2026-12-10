package agentgateway

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"
)

const MaxInlineResourceTextBytes = 32 * 1024

type ResourceCapabilities struct {
	ManifestVersions     []int    `json:"manifest_versions"`
	ContentFormats       []string `json:"content_formats"`
	MaxResolvedTextBytes int      `json:"max_resolved_text_bytes"`
	RuntimeCapabilities  []string `json:"runtime_capabilities"`
}

type ResourceLoadEvent struct {
	EventID              string `json:"event_id"`
	ManifestSHA256       string `json:"manifest_sha256"`
	PolicySnapshotDigest string `json:"policy_snapshot_digest"`
	Status               string `json:"status"`
	ErrorCode            string `json:"error_code,omitempty"`
}

type resourceManifest struct {
	ManifestVersion      int               `json:"manifest_version"`
	ResolverVersion      int               `json:"resolver_version"`
	ManifestSHA256       string            `json:"manifest_sha256"`
	PolicySnapshotDigest string            `json:"policy_snapshot_digest"`
	ResolvedTextBytes    int               `json:"resolved_text_size_bytes"`
	AttachmentsBytes     int               `json:"attachments_size_bytes"`
	RequiredCapabilities []string          `json:"required_host_capabilities"`
	RequiredSteps        []json.RawMessage `json:"required_steps"`
	ResultMode           string            `json:"result_mode"`
	Layers               []struct {
		Layer   string `json:"layer"`
		Entries []struct {
			Source   string          `json:"source"`
			Required bool            `json:"required"`
			Format   string          `json:"content_format"`
			Size     int             `json:"text_size_bytes"`
			SHA256   string          `json:"text_sha256"`
			Text     string          `json:"text_body"`
			Package  json.RawMessage `json:"package"`
		} `json:"entries"`
	} `json:"instruction_layers"`
}

func resourceDigest(text []byte) string {
	sum := sha256.Sum256(text)
	return hex.EncodeToString(sum[:])
}

func validResourceDigest(value string) bool {
	digest, err := hex.DecodeString(value)
	return err == nil && len(digest) == sha256.Size && strings.ToLower(value) == value
}

// InlineResources verifies the Corgi v2 manifest and returns its instruction
// layers in delivery order. This host advertises inline text and layered_load.
func (a Assignment) InlineResources() (harness, domain []string, event ResourceLoadEvent) {
	if len(a.AgentResources) == 0 || bytes.Equal(a.AgentResources, []byte("null")) {
		return nil, nil, event
	}
	event.EventID = resourceDigest([]byte("whippet-resource-load:" + a.AttemptID))
	event.Status, event.ErrorCode = "failed", "digest_mismatch"
	var m resourceManifest
	if json.Unmarshal(a.AgentResources, &m) != nil {
		return nil, nil, event
	}
	event.ManifestSHA256, event.PolicySnapshotDigest = m.ManifestSHA256, m.PolicySnapshotDigest
	if !validResourceDigest(m.ManifestSHA256) || !validResourceDigest(m.PolicySnapshotDigest) {
		return nil, nil, event
	}
	if m.ManifestVersion != 2 || m.ResolverVersion != 2 || m.ResultMode != "host_reference" || m.AttachmentsBytes != 0 ||
		len(m.RequiredSteps) != 0 || !slices.Equal(m.RequiredCapabilities, []string{"layered_load"}) ||
		len(m.Layers) != 2 || m.Layers[0].Layer != "platform_required" || m.Layers[1].Layer != "standard" {
		event.ErrorCode = "unsupported_format"
		return nil, nil, event
	}
	var size, count int
	var projectLayer bool
	for i, layer := range m.Layers {
		for _, entry := range layer.Entries {
			if entry.Format != "text/plain" || entry.Package != nil {
				event.ErrorCode = "unsupported_format"
				return nil, nil, event
			}
			if entry.Required != (i == 0) || entry.Size != len(entry.Text) || entry.Size < 1 ||
				!utf8.ValidString(entry.Text) || strings.ContainsRune(entry.Text, 0) || entry.SHA256 != resourceDigest([]byte(entry.Text)) {
				return nil, nil, event
			}
			size += entry.Size
			count++
			// Keep the full layer order and preserve the legacy company
			// Harness / domain split when those fields are delivered in v2.
			projectLayer = projectLayer || i == 1 && (entry.Source == "assignment_domain_instructions" || entry.Source == "assignment_harness")
			if projectLayer {
				domain = append(domain, entry.Text)
			} else {
				harness = append(harness, entry.Text)
			}
		}
	}
	if count > 128 || size > MaxInlineResourceTextBytes || size != m.ResolvedTextBytes ||
		inlineManifestDigest(a.AgentResources) != m.ManifestSHA256 {
		return nil, nil, event
	}
	event.Status, event.ErrorCode = "loaded", ""
	return harness, domain, event
}

func inlineManifestDigest(raw json.RawMessage) string {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var manifest map[string]any
	if decoder.Decode(&manifest) != nil {
		return ""
	}
	delete(manifest, "manifest_sha256")
	layers, ok := manifest["instruction_layers"].([]any)
	if !ok {
		return ""
	}
	for _, rawLayer := range layers {
		layer, ok := rawLayer.(map[string]any)
		if !ok {
			return ""
		}
		entries, ok := layer["entries"].([]any)
		if !ok && layer["entries"] != nil {
			return ""
		}
		if entries == nil {
			layer["entries"] = []any{}
		}
		for _, rawEntry := range entries {
			entry, ok := rawEntry.(map[string]any)
			if !ok {
				return ""
			}
			delete(entry, "name")
			delete(entry, "text_body")
		}
	}
	var data bytes.Buffer
	data.WriteString("corgi-agent-resource-policy-manifest-v2\n")
	encoder := json.NewEncoder(&data)
	encoder.SetEscapeHTML(false)
	if encoder.Encode(manifest) != nil {
		return ""
	}
	return resourceDigest(bytes.TrimSuffix(data.Bytes(), []byte("\n")))
}

// ReportResourcesLoaded is safe to replay for the same attempt and event.
func (n *Node) ReportResourcesLoaded(ctx context.Context, lease Lease, event ResourceLoadEvent) error {
	if !validResourceDigest(event.ManifestSHA256) || !validResourceDigest(event.PolicySnapshotDigest) {
		return errors.New("invalid agent gateway resource digests")
	}
	var receipt struct {
		AttemptID string `json:"attempt_id"`
		ResourceLoadEvent
	}
	_, err := n.client.request(ctx, "", http.MethodPost, n.attemptPath(lease, "agent-resources/loaded"), struct {
		LeaseVersion int64 `json:"lease_version"`
		ResourceLoadEvent
	}{lease.Version, event}, &receipt)
	if err == nil && (receipt.AttemptID != lease.AttemptID || receipt.ResourceLoadEvent != event) {
		err = errors.New("invalid agent gateway resource load receipt")
	}
	return err
}
