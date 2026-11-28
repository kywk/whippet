package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/whippet/agent-gateway"
)

func main() {
	stateDir := flag.String("state", "embedded-state", "host-owned state directory")
	fixture := flag.Bool("demo", false, "use a local Chat Completions fixture")
	input := flag.String("input", "Read the welcome note and summarize it.", "task input")
	flag.Parse()
	if flag.NArg() != 2 || flag.Arg(0) != "run" && flag.Arg(0) != "status" {
		log.Fatal("usage: embedded [flags] run <idempotency-key> | embedded [flags] status <task-id>")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, *stateDir, flag.Arg(0), flag.Arg(1), *input, *fixture); err != nil {
		log.Fatal(err)
	}
}

type state struct {
	EncryptionKey []byte `json:"encryption_key"`
	NodeID        string `json:"node_id,omitempty"`
	NodeToken     string `json:"node_token,omitempty"`
	ProjectToken  string `json:"project_token,omitempty"`
}

func run(ctx context.Context, dir, command, id, input string, fixture bool) error {
	if command == "run" {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return err
		}
		lock, err := os.OpenFile(filepath.Join(dir, "runtime.lock"), os.O_CREATE|os.O_RDWR, 0600)
		if err != nil {
			return err
		}
		defer lock.Close()
		if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
			return fmt.Errorf("lock embedded host state: %w", err)
		}
	}
	dsn := os.Getenv("GATEWAY_DATABASE_URL")
	if dsn == "" {
		return errors.New("GATEWAY_DATABASE_URL is required")
	}
	local, err := loadState(dir, command == "run")
	if err != nil {
		return err
	}
	app, err := gateway.Open(ctx, gateway.Config{
		DatabaseURL: dsn, EncryptionKey: local.EncryptionKey, Identity: hostIdentity,
		HeartbeatInterval: time.Second, LeaseTTL: 5 * time.Second,
	})
	if err != nil {
		return err
	}
	defer app.Close()
	h := host{dir: dir, local: local, client: &http.Client{Transport: localTransport{app.Handler()}}}
	if command == "status" {
		view, err := h.getTask(ctx, id)
		if err != nil {
			return err
		}
		return h.print(view)
	}

	model := modelConfig{
		Name: "Notes assistant", Endpoint: os.Getenv("GATEWAY_MODEL_ENDPOINT"),
		Model: os.Getenv("GATEWAY_MODEL_NAME"), Credential: os.Getenv("GATEWAY_MODEL_API_KEY"), Enabled: true,
	}
	if fixture {
		var closeModel func()
		model, closeModel, err = startFixture()
		if err != nil {
			return err
		}
		defer closeModel()
	}
	if model.Endpoint == "" || model.Model == "" || model.Credential == "" {
		return errors.New("set GATEWAY_MODEL_ENDPOINT, GATEWAY_MODEL_NAME and GATEWAY_MODEL_API_KEY")
	}
	if err := h.bootstrap(ctx, model); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	return h.execute(ctx, id, input)
}

func loadState(dir string, initialize bool) (state, error) {
	data, err := os.ReadFile(filepath.Join(dir, "state.json"))
	if err == nil {
		var local state
		if json.Unmarshal(data, &local) != nil || len(local.EncryptionKey) != 32 {
			return state{}, errors.New("invalid embedded host state")
		}
		return local, nil
	}
	if !initialize || !errors.Is(err, os.ErrNotExist) {
		return state{}, err
	}
	local := state{EncryptionKey: make([]byte, 32)}
	if _, err := rand.Read(local.EncryptionKey); err != nil {
		return state{}, err
	}
	return local, saveState(dir, local)
}

func saveState(dir string, local state) error {
	body, err := json.Marshal(local)
	if err != nil {
		return err
	}
	return writePrivateFile(dir, "state.json", body)
}

func writePrivateFile(dir, name string, body []byte) error {
	file, err := os.CreateTemp(dir, ".tmp-")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if _, err := file.Write(body); err != nil {
		file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), filepath.Join(dir, name))
}

func randomSuffix() (string, error) {
	var random [16]byte
	_, err := rand.Read(random[:])
	return hex.EncodeToString(random[:]), err
}
