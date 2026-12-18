package node

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"slices"
	"time"

	"github.com/whippet/whippet/services/server/internal/core"
)

type Capabilities struct {
	Version        int      `json:"version"`
	Engines        []string `json:"engines"`
	Skills         []string `json:"skills"`
	WorkerRevision string   `json:"workerRevision"`
}

var nodeWorkerRevision = regexp.MustCompile(`^[a-f0-9]{64}$`)

func ParseCapabilities(raw json.RawMessage) (*Capabilities, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var caps Capabilities
	if err := core.DecodeManagementJSON(raw, &caps); err != nil || caps.Version != 1 || !nodeWorkerRevision.MatchString(caps.WorkerRevision) {
		return nil, core.ErrInvalid
	}
	if !validManagementEnumList(caps.Engines, []string{"builtin", "vercel", "pi"}) || !validManagementEnumList(caps.Skills, managementPrimarySkills) {
		return nil, core.ErrInvalid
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
	if err := core.DecodeManagementJSON(raw, &update); err != nil || update.FreeSlots == nil || *update.FreeSlots < 0 || *update.FreeSlots > capacity {
		return update, core.ErrInvalid
	}
	return update, nil
}

type Connection struct {
	CustomReportSchemaVersion int
	ManagedBrowser            bool
	ManagedAuthor             bool
	ManagerID                 string
	Epoch                     string
	Nonce                     string
	Capabilities              *Capabilities
	LastHeartbeat             time.Time
	FreeSlots                 *int
	ReportedOccupancy         int
	DeploymentToken           bool
}

func (v Connection) SupportsCustomReport() bool {
	return v.CustomReportSchemaVersion == core.CustomReportSchemaVersion
}

func (s *Service) Connection(id string) Connection {
	if value, ok := s.connections.Load(id); ok {
		return value.(Connection)
	}
	return Connection{}
}

// Connections lists the Managers currently published, online or not.
func (s *Service) Connections() []Connection {
	var out []Connection
	s.connections.Range(func(_, v any) bool {
		out = append(out, v.(Connection))
		return true
	})
	return out
}

func (s *Service) PublishHeartbeat(conn Connection) {
	s.connections.Store(conn.ManagerID, conn)
}

func newNodeConnection(manager string, caps *Capabilities, secure bool) (Connection, error) {
	view := Connection{ManagerID: manager, Epoch: core.NewID(), Capabilities: caps}
	if caps != nil && secure {
		var nonce [16]byte
		if _, err := rand.Read(nonce[:]); err != nil {
			return Connection{}, err
		}
		view.Nonce = hex.EncodeToString(nonce[:])
	}
	return view, nil
}

func (v Connection) acknowledgement() any {
	if v.Nonce == "" {
		return struct{}{}
	}
	ack := map[string]any{"admin": map[string]string{"connectionNonce": v.Nonce}}
	return ack
}

func (v Connection) Online(now time.Time) bool {
	return v.ManagerID != "" && !v.LastHeartbeat.IsZero() && now.Sub(v.LastHeartbeat) <= time.Minute
}

func (v Connection) Available(capacity, occupied int) int {
	available := max(0, capacity-occupied)
	if v.FreeSlots != nil {
		// PostgreSQL also counts reservations made after the Manager's heartbeat.
		available = min(available, max(0, *v.FreeSlots-max(0, occupied-v.ReportedOccupancy)))
	}
	return available
}

var managementPrimarySkills = []string{"acceptance-summary", "module-authoring", "test-author", "usecase-planner", "workspace-author"}
