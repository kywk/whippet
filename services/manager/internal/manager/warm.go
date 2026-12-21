package manager

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const blankPrefix = "blank-"

func (r record) workerKey() string {
	if r.BlankID != "" {
		return blankPrefix + r.BlankID
	}
	return r.AttemptID
}

// Unbuffered handoff transfers sole ownership. A claimed Worker never returns.
type blankWorker struct {
	id      string
	retired chan struct{}
}

func (m *Manager) claimBlank(r *record) *blankWorker {
	if r.Kind == "author" && r.Gateway {
		select {
		case b := <-m.blanks:
			r.BlankID = b.id
			return b
		default:
		}
	}
	return nil
}

// The private directory doubles as a crash recovery marker before the
// attempt journal takes ownership. Never adopt an existing container.
func (m *Manager) discardBlank(r record) error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := m.docker.Remove(ctx, r); err != nil {
		return err
	}
	return os.RemoveAll(m.taskDir(r))
}

func (m *Manager) sweepBlanks() error {
	owned := map[string]bool{}
	for _, r := range m.snapshot() {
		if r.Phase != "complete" {
			owned[r.BlankID] = true
		}
	}
	entries, err := os.ReadDir(filepath.Join(m.cfg.WorkDir, "runs"))
	if err != nil {
		return err
	}
	for _, e := range entries {
		id, ok := strings.CutPrefix(e.Name(), blankPrefix)
		if ok && uuidPattern.MatchString(id) && !owned[id] {
			if err := m.discardBlank(record{Kind: "author", BlankID: id}); err != nil {
				return err
			}
		}
	}
	return nil
}

func (m *Manager) maintainBlank(ctx context.Context, d dockerCLI) {
	defer m.wg.Done()
	for ctx.Err() == nil {
		b := &blankWorker{id: newID(), retired: make(chan struct{})}
		r := record{Kind: "author", BlankID: b.id}
		dir := m.taskDir(r)
		if os.Mkdir(dir, 0700) != nil {
			slog.Warn("blank worker directory unavailable")
			return
		}
		if err := d.preheat(ctx, r, dir); err == nil {
			select {
			case m.blanks <- b:
				select {
				case <-b.retired:
					continue
				case <-ctx.Done():
					return // attempt cleanup owns it
				}
			case <-ctx.Done():
			}
		}
		if m.discardBlank(r) != nil {
			slog.Error("blank worker cleanup failed; preheat disabled")
		} else if ctx.Err() == nil {
			slog.Warn("blank worker unavailable; using cold starts")
		}
		return
	}
}

func (d dockerCLI) preheat(parent context.Context, r record, dir string) error {
	ctx, cancel := context.WithTimeout(parent, 30*time.Second)
	defer cancel()
	if err := dockerCommand(ctx, d.createArgs(r, dir)...).Run(); err != nil {
		return err
	}
	if err := dockerCommand(ctx, "start", d.name(r)).Run(); err != nil {
		return err
	}
	for {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		if len(entries) > 0 {
			if len(entries) != 1 || entries[0].Name() != ".blank-ready" || !entries[0].Type().IsRegular() {
				return errors.New("unexpected blank worker state")
			}
			return os.Remove(filepath.Join(dir, ".blank-ready"))
		}
		if !pause(ctx, 50*time.Millisecond) {
			return ctx.Err()
		}
	}
}
