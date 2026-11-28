// Package gateway runs the Agent Gateway HTTP API with a host-owned database.
package gateway

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"database/sql"
	"embed"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	_ "github.com/lib/pq"
)

type Role string

const (
	RolePlatformAdmin Role = "platform_admin"
	RoleProjectAdmin  Role = "project_admin"
	RoleProject       Role = "project"
	roleNode          Role = "node"
)

// Identity is an assertion from a trusted host's authentication layer.
type Identity struct {
	Role         Role
	ProjectID    string
	WorkspaceIDs []string
	UserID       string
}

// IdentityProvider returns an empty identity to defer to Gateway credentials.
type IdentityProvider func(*http.Request) (Identity, error)

type Config struct {
	DatabaseURL       string
	AdminToken        string
	EncryptionKey     []byte
	AdminOrigin       string
	Identity          IdentityProvider
	HeartbeatInterval time.Duration
	LeaseTTL          time.Duration
}

type Gateway struct {
	db          *sql.DB
	mux         *http.ServeMux
	cipher      cipher.AEAD
	adminHash   [sha256.Size]byte
	adminBearer bool
	adminOrigin string
	identity    IdentityProvider
	heartbeat   time.Duration
	leaseTTL    time.Duration
	modelHTTP   *http.Client
	stop        context.CancelFunc
	background  sync.WaitGroup
}

//go:embed migrations/*.sql
var migrations embed.FS

// Open migrates the configured database and starts lease expiration.
func Open(ctx context.Context, cfg Config) (*Gateway, error) {
	if cfg.DatabaseURL == "" || len(cfg.EncryptionKey) != 32 {
		return nil, fmt.Errorf("configure a database URL and a 32 byte encryption key")
	}
	if cfg.AdminToken == "" && cfg.Identity == nil {
		return nil, fmt.Errorf("configure an admin token or a host identity provider")
	}
	if cfg.AdminOrigin != "" {
		origin, err := url.Parse(cfg.AdminOrigin)
		if err != nil || (origin.Scheme != "http" && origin.Scheme != "https") ||
			origin.Host == "" || origin.User != nil || origin.Path != "" ||
			origin.RawQuery != "" || origin.ForceQuery || origin.Fragment != "" {
			return nil, fmt.Errorf("configure an absolute admin origin without a path")
		}
	}
	if cfg.HeartbeatInterval == 0 {
		cfg.HeartbeatInterval = 10 * time.Second
	}
	if cfg.LeaseTTL == 0 {
		cfg.LeaseTTL = 3 * cfg.HeartbeatInterval
	}
	if cfg.HeartbeatInterval < time.Second || cfg.LeaseTTL <= cfg.HeartbeatInterval ||
		cfg.HeartbeatInterval%time.Second != 0 || cfg.LeaseTTL%time.Second != 0 {
		return nil, fmt.Errorf("configure whole-second intervals with a lease longer than the heartbeat")
	}

	block, err := aes.NewCipher(cfg.EncryptionKey)
	if err != nil {
		return nil, err
	}
	sealer, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	db, err := sql.Open("postgres", cfg.DatabaseURL)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(12)
	g := &Gateway{
		db: db, cipher: sealer, mux: http.NewServeMux(),
		adminHash: sha256.Sum256([]byte(cfg.AdminToken)), adminBearer: cfg.AdminToken != "",
		adminOrigin: cfg.AdminOrigin, identity: cfg.Identity,
		heartbeat: cfg.HeartbeatInterval, leaseTTL: cfg.LeaseTTL,
		modelHTTP: &http.Client{Timeout: 60 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}},
	}
	if err := g.migrate(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("initialize gateway database: %w", err)
	}
	g.routes()
	runCtx, stop := context.WithCancel(context.Background())
	g.stop = stop
	g.background.Add(1)
	go g.sweep(runCtx)
	return g, nil
}

func (g *Gateway) Handler() http.Handler { return g }

func (g *Gateway) Close() error {
	g.stop()
	g.background.Wait()
	return g.db.Close()
}

func (g *Gateway) transaction(ctx context.Context) (*sql.Tx, time.Time, error) {
	tx, err := g.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return nil, time.Time{}, err
	}
	// Serialize lease, quota, and authorization changes across Gateway processes.
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(741409, 1)`); err != nil {
		tx.Rollback()
		return nil, time.Time{}, err
	}
	var now time.Time
	if err := tx.QueryRowContext(ctx, `SELECT clock_timestamp()`).Scan(&now); err != nil {
		tx.Rollback()
		return nil, time.Time{}, err
	}
	return tx, now.UTC(), nil
}

func (g *Gateway) migrate(ctx context.Context) error {
	tx, _, err := g.transaction(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS gateway_schema_migrations (
		version integer PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
		return err
	}
	files, err := fs.ReadDir(migrations, "migrations")
	if err != nil {
		return err
	}
	for _, file := range files {
		version, err := strconv.Atoi(strings.TrimSuffix(file.Name(), ".sql"))
		if err != nil {
			return err
		}
		var applied bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (
			SELECT 1 FROM gateway_schema_migrations WHERE version=$1)`, version).Scan(&applied); err != nil {
			return err
		}
		if applied {
			continue
		}
		body, err := migrations.ReadFile("migrations/" + file.Name())
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, string(body)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO gateway_schema_migrations(version) VALUES ($1)`, version); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (g *Gateway) sweep(ctx context.Context) {
	defer g.background.Done()
	ticker := time.NewTicker(g.heartbeat)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			tx, now, err := g.transaction(ctx)
			if err == nil {
				op := operation{ctx: ctx, tx: tx, now: now, gateway: g}
				err = op.expire()
				if err == nil {
					err = tx.Commit()
				}
				tx.Rollback()
			}
			if err != nil && ctx.Err() == nil {
				log.Print("gateway: lease sweep could not commit")
			}
		}
	}
}
