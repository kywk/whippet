package interactive

import (
	"encoding/json"
	"regexp"
	"strings"

	domain "github.com/whippet/whippet/services/server/internal/workspace"
)

// Omit whole values rather than returning partially masked secrets. No URLs,
// arbitrary punctuation, long identifiers, instructions or contact details.
var label = regexp.MustCompile(`^[\p{L}\p{N} _().,，。-]{1,100}$`)
var sensitive = regexp.MustCompile(`(?i)password|passwd|secret|token|bearer|cookie|credential|api.?key|private|ignore|instruction|prompt|system|override|execute|reveal|密碼|金鑰|個資|帳號|身分證|姓名|電話|忽略|指令|提示詞|洩漏|執行命令|[0-9]([ .()-]*[0-9]){6}|[a-z0-9_-]{24}|[a-z0-9]\.[a-z]{2}`)

// Accept the platform's destructured argument list without allowing
// arbitrary object literals, default values or executable expressions.
var signaturePattern = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*\( *\{ *page( *, *[a-zA-Z_][a-zA-Z0-9_]*)* *\} *\)$`)

func safeSignature(value string) string {
	if len(value) <= 200 && signaturePattern.MatchString(value) && !sensitive.MatchString(value) {
		return value
	}
	return safeName(value)
}

func safeName(value string) string {
	if !label.MatchString(value) || sensitive.MatchString(value) {
		return "[redacted]"
	}
	return value
}

func labels(values []string, limit int) []string {
	out := []string{}
	for _, value := range values {
		if safeName(value) == value {
			out = append(out, value)
		}
		if len(out) == limit {
			break
		}
	}
	return out
}

// State annotations commonly contain simple key=value pairs.
func safeState(value string) string {
	if safeName(strings.NewReplacer("=", " ", ";", " ", ":", " ").Replace(value)) == "[redacted]" {
		return "[redacted]"
	}
	return value
}

func contextRead(r *request, w workspace) (any, []resource, string) {
	ws, _, err := domain.ReadCore(r.ctx, r.tx, w.ID, false)
	if err != nil {
		return nil, nil, "temporarily_unavailable"
	}
	data := fields{"name": safeName(w.Name), "settingsRevision": ws.Revision}
	if domain.ConfirmedCanonical(ws) && ws.ScopeStatus == "confirmed" {
		cfg := ws.Settings
		data["purpose"] = safeName(cfg.Purpose)
		roles := []fields{}
		for _, role := range cfg.LoginRoles {
			if len(roles) < 10 {
				roles = append(roles, fields{"role": safeName(role.Name)})
			}
		}
		for _, account := range cfg.TestAccounts {
			if len(roles) >= 10 {
				break
			}
			roles = append(roles, fields{"role": safeName(account.Role), "purpose": safeName(account.Purpose)})
		}
		data["roles"] = roles
		var purposes []string
		for _, target := range cfg.Targets {
			purposes = append(purposes, target.Purpose)
		}
		data["approvedScope"] = fields{"targetCount": len(cfg.Targets), "purposes": labels(purposes, 10)}
	}
	return w.project(data), []resource{w.resource}, ""
}

func (p *pagination) tests(r *request, w workspace, a arguments) (any, []resource, string) {
	catalog := strings.HasPrefix(r.tool, "catalog_")
	search := strings.HasSuffix(r.tool, "_search")
	query := strings.ToLower(strings.TrimSpace(a.Query))
	if search && query == "" {
		return nil, nil, "invalid_input"
	}
	// Filter again after projection so neither hidden fields nor redacted names
	// can be probed through search. Only catalog_get may select an older version.
	rows, err := r.tx.QueryContext(r.ctx, `SELECT t.id,v.id,v.version,
 COALESCE(v.published_name,t.name),v.description,COALESCE(t.tags,v.suggested_tags),
 COALESCE(v.module->>'moduleKind',''),COALESCE(v.module->>'signature',''),
 COALESCE(v.module->>'preconditions',''),COALESCE(v.module->>'postconditions','')
 FROM tests t JOIN test_versions v ON v.test_id=t.id
 AND v.id=COALESCE(NULLIF($2,'')::uuid,t.published_version_id)
 WHERE t.workspace_id=$1 AND t.deleted_at IS NULL AND t.published_version_id IS NOT NULL
 AND (t.kind='module')=$3 AND (t.kind<>'module' OR v.module IS NOT NULL) AND ($4='' OR t.id=NULLIF($4,'')::uuid)
 AND ($5='' OR t.id>NULLIF($5,'')::uuid)
 AND ($6='' OR strpos(lower(COALESCE(v.published_name,t.name)),$6)>0 OR strpos(lower(v.description),$6)>0)
 ORDER BY t.id`, w.ID, a.ModuleVersionID, catalog, a.TestID, p.after, query)
	if err != nil {
		return nil, nil, "temporarily_unavailable"
	}
	defer rows.Close()
	for rows.Next() {
		var id, versionID, name, description, kind, signature, pre, post string
		var version int
		var tags []string
		var raw []byte
		if rows.Scan(&id, &versionID, &version, &name, &description, &raw, &kind, &signature, &pre, &post) != nil {
			return nil, nil, "temporarily_unavailable"
		}
		data := fields{"name": safeName(name), "version": version, "description": safeName(description)}
		if catalog {
			data["moduleTestId"], data["moduleVersionId"] = id, versionID
			data["moduleKind"], data["signature"] = safeName(kind), safeSignature(signature)
			data["preconditions"], data["postconditions"] = safeState(pre), safeState(post)
		} else {
			data["testId"], data["versionId"] = id, versionID
			if json.Unmarshal(raw, &tags) == nil {
				data["tags"] = labels(tags, 10)
			}
		}
		out := w.project(data)
		ref := w.resource
		ref.ObjectID, ref.VersionID = id, versionID
		if !search {
			return out, []resource{ref}, ""
		}
		if matches(out["name"], query) || matches(out["description"], query) {
			if !p.add(id, out, ref) {
				break
			}
		}
	}
	return p.finish(rows.Err(), search)
}

func matches(value any, query string) bool {
	text, ok := value.(string)
	return ok && text != "[redacted]" && strings.Contains(strings.ToLower(text), query)
}

func (p *pagination) finish(err error, search bool) (any, []resource, string) {
	if err != nil {
		return nil, nil, "temporarily_unavailable"
	}
	if !search {
		return nil, nil, "not_found"
	}
	return p.page, p.refs, ""
}
