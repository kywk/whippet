package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"slices"
	"sort"
	"time"
)

type NodeCapabilities struct {
	Version        int      `json:"version"`
	Engines        []string `json:"engines"`
	Skills         []string `json:"skills"`
	WorkerRevision string   `json:"workerRevision"`
}

var nodeWorkerRevision = regexp.MustCompile(`^[a-f0-9]{64}$`)

func ParseNodeCapabilities(raw json.RawMessage) (*NodeCapabilities, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var caps NodeCapabilities
	if err := decodeManagementJSON(raw, &caps); err != nil || caps.Version != 1 || !nodeWorkerRevision.MatchString(caps.WorkerRevision) {
		return nil, ErrInvalid
	}
	if !validManagementEnumList(caps.Engines, []string{"builtin", "vercel", "pi"}) || !validManagementEnumList(caps.Skills, managementPrimarySkills) {
		return nil, ErrInvalid
	}
	return &caps, nil
}

func validManagementEnumList(values, allowed []string) bool {
	if len(values) == 0 || len(values) > len(allowed) {
		return false
	}
	seen := make(map[string]bool, len(values))
	for _, value := range values {
		if seen[value] || !slices.Contains(allowed, value) {
			return false
		}
		seen[value] = true
	}
	return true
}

type nodeHeartbeat struct {
	FreeSlots *int `json:"freeSlots"`
}

func parseNodeHeartbeat(raw json.RawMessage, capacity int) (nodeHeartbeat, error) {
	var update nodeHeartbeat
	if err := decodeManagementJSON(raw, &update); err != nil || update.FreeSlots == nil || *update.FreeSlots < 0 || *update.FreeSlots > capacity {
		return update, ErrInvalid
	}
	return update, nil
}

type nodeConnectionView struct {
	CustomReportSchemaVersion int
	GatewayAuthor             bool
	ManagerID                 string
	Epoch                     string
	Nonce                     string
	Capabilities              *NodeCapabilities
	LastHeartbeat             time.Time
	FreeSlots                 *int
	ReportedOccupancy         int
	TeamProbe                 bool
	TeamReconciled            bool
	Legacy                    bool
	TeamOperations            []string
	TeamWorkers               map[string]teamWorkerInventory
}

func (v nodeConnectionView) supportsCustomReport() bool {
	return v.CustomReportSchemaVersion == customReportSchemaVersion
}

func (p *Postgres) nodeConnection(id string) nodeConnectionView {
	if value, ok := p.nodeConnections.Load(id); ok {
		return value.(nodeConnectionView)
	}
	return nodeConnectionView{}
}

func (p *Postgres) activeNodeConnections() []nodeConnectionView {
	connections := []nodeConnectionView{}
	p.nodeConnections.Range(func(_, value any) bool {
		connections = append(connections, value.(nodeConnectionView))
		return true
	})
	sort.Slice(connections, func(i, j int) bool { return connections[i].ManagerID < connections[j].ManagerID })
	return connections
}

func (p *Postgres) defaultNodeConnection() nodeConnectionView {
	connections := p.activeNodeConnections()
	for _, conn := range connections {
		if conn.Legacy {
			return conn
		}
	}
	if len(connections) != 0 {
		return connections[0]
	}
	return nodeConnectionView{}
}

func (p *Postgres) connectionForRequest(ctx context.Context) nodeConnectionView {
	return p.nodeConnection(nodeFromContext(ctx).ID)
}

func newNodeConnection(manager string, caps *NodeCapabilities, secure bool) (nodeConnectionView, error) {
	view := nodeConnectionView{ManagerID: manager, Epoch: NewID(), Capabilities: caps}
	if caps != nil && secure {
		var nonce [16]byte
		if _, err := rand.Read(nonce[:]); err != nil {
			return nodeConnectionView{}, err
		}
		view.Nonce = hex.EncodeToString(nonce[:])
	}
	return view, nil
}

func (v nodeConnectionView) acknowledgement() any {
	if v.Nonce == "" {
		return struct{}{}
	}
	ack := map[string]any{"admin": map[string]string{"connectionNonce": v.Nonce}}
	if len(v.TeamOperations) != 0 {
		ack["team"] = map[string]any{"version": 1, "connectionId": v.Epoch, "reconciled": v.TeamReconciled}
	}
	return ack
}

func (v nodeConnectionView) online(now time.Time) bool {
	return v.ManagerID != "" && !v.LastHeartbeat.IsZero() && now.Sub(v.LastHeartbeat) <= time.Minute
}

func (v nodeConnectionView) supports(engine string) bool {
	return v.Nonce != "" && v.Capabilities != nil && slices.Contains(v.Capabilities.Engines, engine)
}

func (v nodeConnectionView) acceptsTeamProbe(engine string, now time.Time) bool {
	return v.TeamProbe && v.TeamReconciled && v.FreeSlots != nil && v.online(now) && v.supports(engine)
}

func (v nodeConnectionView) available(capacity, occupied int) int {
	available := max(0, capacity-occupied)
	if v.FreeSlots != nil {
		// PostgreSQL also counts reservations made after the Manager's heartbeat.
		available = min(available, max(0, *v.FreeSlots-max(0, occupied-v.ReportedOccupancy)))
	}
	return available
}
