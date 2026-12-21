package manager

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// accepted -> running -> collecting -> complete. complete implies container
// removal and collection of the attempt's artifacts.
type record struct {
	BlankID              string          `json:"blankId,omitempty"`
	Gateway              bool            `json:"agentGateway,omitempty"`
	LoginVerification    json.RawMessage `json:"loginVerification,omitempty"`
	CustomReport         bool            `json:"customReport,omitempty"`
	CredentialsUsed      bool            `json:"credentialsUsed,omitempty"`
	CredentialsSanitized bool            `json:"credentialsSanitized,omitempty"`
	ScriptOrigin         string          `json:"scriptOrigin"`
	RunID                string          `json:"runId"`
	AttemptID            string          `json:"attemptId"`
	Phase                string          `json:"phase"`
	TimeoutMS            int64           `json:"timeoutMs"`
	Result               *Result         `json:"result,omitempty"`
	Artifacts            []string        `json:"artifacts,omitempty"`
	ResultMessageID      string          `json:"resultMessageId"`
	CancelRequested      bool            `json:"cancelRequested,omitempty"`
	Reclaimed            bool            `json:"reclaimed,omitempty"`
	Kind                 string          `json:"kind,omitempty"`
	Author               *AuthorTask     `json:"author,omitempty"` // Fixed nonsecret input, never provider/environment credentials.
	WorkspaceID          string          `json:"workspaceId,omitempty"`
	TestID               json.RawMessage `json:"testId,omitempty"`
	WorkspaceContext     json.RawMessage `json:"workspaceContext,omitempty"`
}

func (r record) holdsSlot() bool { return !r.Reclaimed }

// The slot indexes contain only journal entries still occupying worker capacity.
// The full records remain available for duplicate dispatches and result replay.
type slotIndex map[string]struct{}

func (s slotIndex) update(id string, occupied bool) {
	if occupied {
		s[id] = struct{}{}
	} else {
		delete(s, id)
	}
}

func (m *Manager) occupiedSlotsLocked() int {
	return len(m.attemptSlots) + len(m.sessionSlots)
}

func (m *Manager) freeSlotsLocked() int {
	return max(0, m.cfg.MaxWorkers-m.occupiedSlotsLocked())
}

func (m *Manager) saveRecordLocked(r record) error {
	if r.Phase == "complete" && !r.Reclaimed {
		return errors.New("terminal journal requires verified reclamation")
	}
	if err := atomicJSON(m.journalPath(r), r); err != nil {
		return err
	}
	m.records[r.AttemptID] = r
	m.attemptSlots.update(r.AttemptID, r.holdsSlot())
	return nil
}

func atomicJSON(path string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".write-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err := os.Rename(f.Name(), path); err != nil {
		return err
	}
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

func lockWorkDir(cfg Config) (*os.File, error) {
	if err := os.MkdirAll(filepath.Join(cfg.WorkDir, "journal"), 0700); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Join(cfg.WorkDir, "runs"), 0700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(cfg.WorkDir, ".lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, fmt.Errorf("WORK_DIR is already owned by another Manager: %w", err)
	}
	ownerPath := filepath.Join(cfg.WorkDir, "manager-id")
	owner, err := os.ReadFile(ownerPath)
	if errors.Is(err, os.ErrNotExist) {
		err = os.WriteFile(ownerPath, []byte(cfg.ManagerID), 0600)
	} else if err == nil && string(owner) != cfg.ManagerID {
		err = errors.New("WORK_DIR belongs to a different MANAGER_ID")
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func loadRecords(workDir string) (map[string]record, error) {
	entries, err := os.ReadDir(filepath.Join(workDir, "journal"))
	if err != nil {
		return nil, err
	}
	records := make(map[string]record)
	for _, entry := range entries {
		if filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		data, err := os.ReadFile(filepath.Join(workDir, "journal", entry.Name()))
		if err != nil {
			return nil, err
		}
		var r record
		if err := json.Unmarshal(data, &r); err != nil {
			return nil, fmt.Errorf("corrupt journal %s: %w", entry.Name(), err)
		}
		cancelBeforeDispatch := r.CancelRequested && r.Kind == "" && r.ScriptOrigin == "" && r.TimeoutMS == 0
		if !cancelBeforeDispatch && !validScriptOrigin(r.ScriptOrigin) {
			return nil, errors.New("invalid journal scriptOrigin")
		}
		if r.BlankID != "" && (!uuidPattern.MatchString(r.BlankID) || r.Kind != "author" || !r.Gateway) {
			return nil, errors.New("invalid blank worker binding")
		}
		if !uuidPattern.MatchString(r.RunID) || !uuidPattern.MatchString(r.AttemptID) || entry.Name() != r.AttemptID+".json" || !uuidPattern.MatchString(r.ResultMessageID) {
			return nil, fmt.Errorf("invalid journal identity: %s", entry.Name())
		}
		if r.Phase != "accepted" && r.Phase != "running" && r.Phase != "collecting" && r.Phase != "complete" {
			return nil, fmt.Errorf("invalid journal phase: %s", r.Phase)
		}
		if r.Kind != "" && r.Kind != "run" && r.Kind != "author" && r.Kind != workspaceLoginVerificationKind {
			return nil, fmt.Errorf("invalid journal kind: %s", entry.Name())
		}
		if r.CustomReport && r.Kind != "run" {
			return nil, errCustomReport
		}
		if r.Phase == "complete" && !r.Reclaimed {
			return nil, fmt.Errorf("unreclaimed terminal journal: %s", entry.Name())
		}
		resultValid := r.Result != nil && r.Result.valid()
		if r.Kind == workspaceLoginVerificationKind {
			if !dispatchVerificationValid(Dispatch{WorkspaceID: r.WorkspaceID, TestID: r.TestID, WorkspaceContext: r.WorkspaceContext,
				ScriptOrigin: r.ScriptOrigin, Author: r.Author, LoginVerification: r.LoginVerification}) || r.TimeoutMS < 1 || r.TimeoutMS > 3600000 {
				return nil, errWorkspaceSnapshot
			}
			context, _ := parseWorkspaceContext(r.WorkspaceContext, r.WorkspaceID)
			binding, _ := parseVerificationBinding(r.LoginVerification, context)
			resultValid = r.Result != nil && validVerificationResult(*r.Result, binding) && (r.Result.Status != "succeeded" || r.CredentialsUsed)
		} else if len(r.LoginVerification) > 0 || validWorkspaceOwner(r.WorkspaceID, r.TestID, r.WorkspaceContext, r.Author) != nil {
			return nil, errors.New("invalid journal Workspace snapshot")
		}
		validationMode := executionAuthorValidation
		if r.Phase == "complete" && r.Reclaimed && resultValid {
			validationMode = terminalJournalAuthorValidation
		}
		if r.Author != nil && (r.Kind != "author" || r.Author.CompanyAgent != nil && !r.Gateway || validAuthorMetadataForMode(r.Author, nil, validationMode) != nil) {
			return nil, errors.New("invalid journal author snapshot")
		}
		if !resultValid && (r.Result != nil || r.Phase == "complete" || r.Phase == "collecting") {
			return nil, fmt.Errorf("invalid journal result: %s", entry.Name())
		}
		pngCount, evidenceCount := 0, 0
		for _, name := range r.Artifacts {
			if !artifactAllowed(r, name) {
				return nil, fmt.Errorf("invalid journal artifact: %s", name)
			}
			if screenshotPattern.MatchString(name) {
				pngCount++
			}
			if evidencePattern.MatchString(name) {
				evidenceCount++
			}
		}
		if pngCount > maxScreenshotCount {
			return nil, errors.New("journal screenshot count limit exceeded")
		}
		if evidenceCount > maxEvidenceCount {
			return nil, errors.New("journal evidence count limit exceeded")
		}
		records[r.AttemptID] = r
	}
	return records, nil
}
