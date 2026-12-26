// Package assembly wires the server's stores and transports for the executable.
package assembly

import (
	"context"
	"crypto/tls"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/lib/pq"
	serverdb "github.com/whippet/whippet/services/server/db"
	"github.com/whippet/whippet/services/server/internal/access"
	"github.com/whippet/whippet/services/server/internal/access/audit"
	"github.com/whippet/whippet/services/server/internal/agentaccess"
	"github.com/whippet/whippet/services/server/internal/gateway"
	"github.com/whippet/whippet/services/server/internal/node"
	"github.com/whippet/whippet/services/server/internal/run"
	"github.com/whippet/whippet/services/server/internal/workspace"
)

type Config struct {
	HealthWorkspace       string
	HealthManager         string
	DatabaseURL           string
	ManagerToken          string
	AdminToken            string
	PublicOrigin          string
	BindHost              string
	Port                  string
	TLSConfig             *tls.Config
	ArtifactDir           string
	WebRoot               string
	WebPort               string
	WorkspaceLoginEnabled bool
	InspectionConfig      *run.InspectionConfig
	ICEServers            []run.ICEServer
	LoadSecretVault       func() (*workspace.SecretVault, error)
}

func Run(cfg Config, log *slog.Logger) error {
	db, err := sql.Open("postgres", cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(10)
	db.SetMaxIdleConns(5)
	db.SetConnMaxLifetime(30 * time.Minute)
	store := (&services{DB: db}).WithRun(nil).WithTestcase()
	roles := access.RoleStore{}
	audits := audit.Store{}
	store.WithAccess(access.NewService(db, accessWorkspace{}, accessRevocations{&store.BrowserService, &store.AuthorService}, audits), roles, access.TokenStateStore{}, audits)
	store.Nodes = node.NewService(db, roles, audits, workspace.LockActiveManagementWorkspace)
	vault, err := cfg.LoadSecretVault()
	if err != nil {
		log.Warn("Workspace credential storage unavailable", "reason", err)
	}
	store.WithWorkspace(workspace.Config{
		Secrets: vault, CredentialTLS: cfg.TLSConfig != nil, WorkspaceLoginEnabled: cfg.WorkspaceLoginEnabled,
		AgentDefaults: agentaccess.NewService(db),
	})
	store.WithManagedModel(agentaccess.NewService(db), vault)
	store.WithPlan().WithAuthor()
	store.WithBrowser()
	startupCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := db.PingContext(startupCtx); err != nil {
		return fmt.Errorf("database connection: %w", err)
	}
	if err := serverdb.CheckSchemaVersion(startupCtx, db); err != nil {
		return fmt.Errorf("database schema: %w", err)
	}
	if err := store.BrowserService.RecoverBrowserLeases(startupCtx); err != nil {
		return fmt.Errorf("browser lease recovery: %w", err)
	}
	artifacts, err := run.NewLocalArtifacts(cfg.ArtifactDir)
	if err != nil {
		return fmt.Errorf("artifact directory: %w", err)
	}
	store.WithRun(artifacts)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	engine := store.engine(log)
	store.AuthorIntent, store.NewTestReview = engine.ManagerAuthorIntentGates()
	defer engine.Close()
	liveHub := run.NewLiveHub(store.RunService, engine, cfg.ICEServers)
	engine.SetLiveHub(liveHub)
	defer liveHub.Close()
	api := store.httpAPI(artifacts, engine, cfg.ManagerToken, log)
	if err := configureInteractive(api, db, os.Getenv("WHIPPET_INTERACTIVE_PROFILES"), nil); err != nil {
		return fmt.Errorf("interactive configuration: %w", err)
	}
	api.WithAdminAccess(cfg.AdminToken, cfg.PublicOrigin).WithInspectionConfig(cfg.InspectionConfig)
	api.Health = store.health(cfg)
	stopProgress := listenProgress(ctx, cfg.DatabaseURL, log, api.NotifyProgress)
	defer stopProgress()
	ws := &gateway.Gateway{Engine: engine, Log: log}
	live := &gateway.LiveGateway{Hub: liveHub}
	api.WithLiveHandlers(http.HandlerFunc(live.Viewer), http.HandlerFunc(live.Media))
	api.WithSessionLiveHandlers(http.HandlerFunc(live.SessionViewer), http.HandlerFunc(live.SessionMedia))
	httpServer := &http.Server{
		TLSConfig: cfg.TLSConfig,
		Addr:      net.JoinHostPort(cfg.BindHost, cfg.Port), Handler: api.Handler(ws),
		ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 90 * time.Second,
		WriteTimeout: 90 * time.Second, IdleTimeout: 90 * time.Second, MaxHeaderBytes: 32 << 10,
	}
	go engine.Run(ctx)
	if store.Subprojects != nil {
		go store.Subprojects.Run(ctx, 30*time.Second)
		go store.runCorgiDispatch(ctx, log, cfg.DatabaseURL)
	}
	for i := 0; i < 4; i++ {
		go func() {
			for ctx.Err() == nil {
				worked, err := store.AuthorService.ProcessMessage(ctx)
				if err != nil && ctx.Err() == nil {
					log.Error("message worker failed", "error", err)
				}
				if worked && err == nil {
					engine.Wake()
					continue
				}
				select {
				case <-ctx.Done():
					return
				case <-time.After(500 * time.Millisecond):
				}
			}
		}()
	}
	defer stop()
	go liveHub.Run(ctx)
	serveErr := make(chan error, 2)
	if cfg.WebRoot != "" {
		web, err := webServer(cfg.WebRoot, net.JoinHostPort(cfg.BindHost, cfg.WebPort))
		if err != nil {
			return err
		}
		defer web.Close()
		go func() { serveErr <- web.ListenAndServe() }()
	}
	go func() {
		log.Info("server listening", "port", cfg.Port)
		if cfg.TLSConfig != nil {
			err := httpServer.ListenAndServeTLS("", "")
			if err != nil && !errors.Is(err, http.ErrServerClosed) {
				err = errors.New("TLS listener failed")
			}
			serveErr <- err
		} else {
			serveErr <- httpServer.ListenAndServe()
		}
	}()
	select {
	case err := <-serveErr:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case <-ctx.Done():
	}
	engine.Close()
	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancelShutdown()
	return httpServer.Shutdown(shutdownCtx)
}

func listenProgress(ctx context.Context, dsn string, log *slog.Logger, notify func(string)) func() {
	listener := pq.NewListener(dsn, time.Second, 10*time.Second, nil)

	go func() {
		if err := listener.Listen("whippet_progress"); err != nil {
			log.Error("progress listener unavailable", "error", err)
			return
		}
		notify("")
		for {
			select {
			case <-ctx.Done():
				return
			case n, ok := <-listener.Notify:
				if !ok {
					return
				}
				if n == nil {
					notify("")
				} else {
					notify(n.Extra)
				}
			}
		}
	}()
	return func() { listener.Close() }
}
