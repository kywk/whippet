package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/identity"
)

type batch struct {
	Identities []mapping `json:"identities"`
	Policies   []policy  `json:"policies"`
}

type mapping struct {
	Issuer           string `json:"issuer"`
	Tenant           string `json:"tenant"`
	Subject          string `json:"subject"`
	UserID           string `json:"userId"`
	Enabled          bool   `json:"enabled"`
	ExpectedRevision int64  `json:"expectedRevision"`
}

func validText(s string) bool {
	return s != "" && strings.TrimSpace(s) == s && !strings.ContainsRune(s, 0)
}

func readBatch(input io.Reader) (batch, error) {
	var b batch
	var rows struct {
		Identities []json.RawMessage `json:"identities"`
		Policies   []json.RawMessage `json:"policies"`
	}
	raw, err := io.ReadAll(io.LimitReader(input, core.ManagementBodyLimit+1))
	if err != nil || core.DecodeManagementJSON(raw, &rows) != nil || !core.RequiredJSONFields(raw, "identities", "policies") || len(rows.Identities)+len(rows.Policies) == 0 {
		return b, errors.New("請提供非空的匯入批次，包含 identities 和 policies 陣列，最多 16 KiB")
	}
	identities := make(map[[3]string]bool)
	for i, row := range rows.Identities {
		var m mapping
		if !core.RequiredJSONFields(row, "issuer", "tenant", "subject", "userId", "enabled", "expectedRevision") || json.Unmarshal(row, &m) != nil ||
			!validText(m.Issuer) || !validText(m.Tenant) || !validText(m.Subject) || !validText(m.UserID) || m.ExpectedRevision < 0 {
			return batch{}, fmt.Errorf("identities[%d] 欄位錯誤", i)
		}
		key := [3]string{m.Issuer, m.Tenant, m.Subject}
		if identities[key] {
			return batch{}, fmt.Errorf("identities[%d] 重複映射", i)
		}
		identities[key] = true
		b.Identities = append(b.Identities, m)
	}
	policies := make(map[[2]string]bool)
	for i, row := range rows.Policies {
		var p policy
		if !validPolicy(row, &p) {
			return batch{}, fmt.Errorf("policies[%d] 欄位錯誤", i)
		}
		p.WorkspaceID = strings.ToLower(p.WorkspaceID)
		key := [2]string{p.WorkspaceID, p.ProfileID}
		if policies[key] {
			return batch{}, fmt.Errorf("policies[%d] 重複政策", i)
		}
		policies[key] = true
		b.Policies = append(b.Policies, p)
	}
	return b, nil
}

func (b batch) checkProfiles(profiles []identity.Profile) error {
	trusted := make(map[[2]string]bool)
	allowed := make(map[string]bool)
	for _, p := range profiles {
		trusted[[2]string{p.Issuer, p.Tenant}] = true
		for _, tool := range p.Tools {
			if tool == "workspace_list" {
				allowed[p.ID] = true
			}
		}
	}
	for i, m := range b.Identities {
		if !trusted[[2]string{m.Issuer, m.Tenant}] {
			return fmt.Errorf("identities[%d] 發行者與租戶未登錄", i)
		}
	}
	for i, p := range b.Policies {
		if !allowed[p.ProfileID] {
			return fmt.Errorf("policies[%d] 入口未授權 workspace_list", i)
		}
	}
	return nil
}

type policy struct {
	WorkspaceID      string                     `json:"workspaceId"`
	ProfileID        string                     `json:"profileId"`
	Enabled          bool                       `json:"enabled"`
	Tools            []string                   `json:"tools"`
	AllowedFields    []string                   `json:"allowedFields"`
	Budget           map[string]json.RawMessage `json:"budget"`
	ExpectedRevision int64                      `json:"expectedRevision"`
}

func validPolicy(raw []byte, p *policy) bool {
	if !core.RequiredJSONFields(raw, "workspaceId", "profileId", "enabled", "tools", "allowedFields", "budget", "expectedRevision") || json.Unmarshal(raw, p) != nil {
		return false
	}
	// XA-01 has one projection and no configurable budget overrides.
	f := p.AllowedFields
	return core.ValidID(p.WorkspaceID) && validText(p.ProfileID) && p.ExpectedRevision >= 0 &&
		len(p.Tools) == 1 && p.Tools[0] == "workspace_list" && len(p.Budget) == 0 &&
		len(f) == 2 && ((f[0] == "workspaceId" && f[1] == "name") || (f[1] == "workspaceId" && f[0] == "name"))
}
