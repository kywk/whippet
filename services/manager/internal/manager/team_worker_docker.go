package manager

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

func (d dockerCLI) teamWorkerName(id teamWorkerIdentity) string {
	owner := sha256.Sum256([]byte(d.cfg.ManagerID))
	return fmt.Sprintf("whippet-%x-team-worker-%s", owner[:6], id.LaunchID)
}

func (d dockerCLI) StartTeamWorker(ctx context.Context, r teamWorkerLaunch) error {
	name := d.teamWorkerName(r.teamWorkerIdentity)
	args := []string{"create", "--pull=never", "--name", name, "--init", "--network", "none", "--read-only",
		"--cap-drop", "ALL", "--security-opt", "no-new-privileges=true", "--memory", "96m", "--cpus", "0.1", "--pids-limit", "32",
		"--label", "whippet.manager.id=" + d.cfg.ManagerID,
		"--label", "whippet.team.worker.id=" + r.WorkerID, "--label", "whippet.team.launch.id=" + r.LaunchID,
		"--label", "whippet.team.workspace.id=" + r.WorkspaceID, "--label", "whippet.team.worker.role=parent",
		d.cfg.WorkerImage, "node", "-e", "setInterval(() => {}, 3600000)"}
	if dockerCommand(ctx, args...).Run() != nil || dockerCommand(ctx, "start", name).Run() != nil {
		return errors.New("team Worker container did not start")
	}
	worker, err := d.inspectTeamWorker(ctx, r.teamWorkerIdentity, r.WorkspaceID)
	if err != nil || worker == nil || !worker.running || worker.image != d.cfg.WorkerImage {
		return errors.New("team Worker container not ready")
	}
	return nil
}

type teamWorkerContainer struct {
	id      string
	image   string
	running bool
}

func (d dockerCLI) TeamWorkerRunning(ctx context.Context, r teamWorkerLaunch) (bool, error) {
	worker, err := d.inspectTeamWorker(ctx, r.teamWorkerIdentity, r.WorkspaceID)
	return worker != nil && worker.running, err
}

func (d dockerCLI) inspectTeamWorker(ctx context.Context, id teamWorkerIdentity, workspaceID string) (*teamWorkerContainer, error) {
	out, err := dockerCommand(ctx, "container", "inspect", "--format", `{{.Id}} {{.Image}} {{.State.Running}} {{json .Config.Labels}}`, d.teamWorkerName(id)).CombinedOutput()
	if err != nil {
		if strings.Contains(string(out), "No such object") || strings.Contains(string(out), "No such container") {
			return nil, nil
		}
		return nil, errors.New("team Worker container inspection failed")
	}
	fields := strings.SplitN(strings.TrimSpace(string(out)), " ", 4)
	var labels map[string]string
	if len(fields) != 4 || !workerContentID.MatchString(fields[0]) || !strings.HasPrefix(fields[1], "sha256:") || !workerContentID.MatchString(strings.TrimPrefix(fields[1], "sha256:")) ||
		(fields[2] != "true" && fields[2] != "false") || json.Unmarshal([]byte(fields[3]), &labels) != nil ||
		labels["whippet.manager.id"] != d.cfg.ManagerID || labels["whippet.team.worker.id"] != id.WorkerID || labels["whippet.team.launch.id"] != id.LaunchID ||
		!uuidPattern.MatchString(labels["whippet.team.workspace.id"]) || (workspaceID != "" && labels["whippet.team.workspace.id"] != workspaceID) ||
		labels["whippet.team.worker.role"] != "parent" {
		return nil, errors.New("team Worker container ownership mismatch")
	}
	return &teamWorkerContainer{id: fields[0], image: fields[1], running: fields[2] == "true"}, nil
}

func (d dockerCLI) RemoveTeamWorker(ctx context.Context, r teamWorkerLaunch) error {
	children, err := dockerCommand(ctx, "container", "ls", "--all", "--quiet", "--filter", "label=whippet.manager.id="+d.cfg.ManagerID,
		"--filter", "label=whippet.team.worker.id="+r.WorkerID, "--filter", "label=whippet.team.launch.id="+r.LaunchID,
		"--filter", "label=whippet.team.worker.role=attempt").Output()
	if err != nil || len(strings.TrimSpace(string(children))) != 0 {
		return errors.New("team Worker attempts still need reclamation")
	}
	worker, err := d.inspectTeamWorker(ctx, r.teamWorkerIdentity, r.WorkspaceID)
	if err != nil || worker == nil {
		return err
	}
	out, err := dockerCommand(ctx, "rm", "--force", worker.id).CombinedOutput()
	if err != nil && !strings.Contains(string(out), "No such container") {
		return errors.New("team Worker container cleanup failed")
	}
	return nil
}
