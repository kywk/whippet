package main

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/whippet/whippet/services/server/internal/corgi"
	rundomain "github.com/whippet/whippet/services/server/internal/run"
	"github.com/whippet/whippet/services/server/internal/server/assembly"
	workspacedomain "github.com/whippet/whippet/services/server/internal/workspace"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	var err error
	if len(os.Args) == 2 && os.Args[1] == "healthcheck" {
		err = healthcheck()
	} else {
		err = run(log)
	}
	if err != nil {
		log.Error("server stopped", "error", err)
		os.Exit(1)
	}
}

// The distroless image has no shell or curl; Compose probes readiness via this binary.
func healthcheck() error {
	cert, _, err := tlsFiles(os.Getenv)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := probeReadiness(ctx, env("PORT", "8080"), cert); err != nil {
		return err
	}
	if os.Getenv("WHIPPET_WEB_ROOT") != "" {
		addr := net.JoinHostPort("127.0.0.1", env("WHIPPET_WEB_PORT", "80"))
		req, err := http.NewRequestWithContext(ctx, http.MethodHead, "http://"+addr+"/", nil)
		if err != nil {
			return err
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("web readiness returned %s", resp.Status)
		}
	}
	return nil
}

func probeReadiness(ctx context.Context, port, cert string) error {
	scheme := "http"
	transport := &http.Transport{}
	if cert != "" {
		scheme = "https"
		config, err := readinessTLS(cert)
		if err != nil {
			return err
		}
		transport.TLSClientConfig = config
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, scheme+"://"+net.JoinHostPort("127.0.0.1", port)+"/readyz", nil)
	if err != nil {
		return err
	}
	client := &http.Client{Transport: transport}
	defer client.CloseIdleConnections()
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("readiness returned %s", response.Status)
	}
	return nil
}

func run(log *slog.Logger) error {
	certFile, keyFile, tlsErr := tlsFiles(os.Getenv)
	if tlsErr != nil {
		return tlsErr
	}
	tlsConfig, err := listenerTLS(certFile, keyFile)
	if err != nil {
		return err
	}
	databaseURL, token := os.Getenv("DATABASE_URL"), os.Getenv("MANAGER_TOKEN")
	if databaseURL == "" || token == "" {
		return errors.New("DATABASE_URL and MANAGER_TOKEN are required")
	}
	adminToken, publicOrigin := os.Getenv("WHIPPET_ADMIN_TOKEN"), os.Getenv("WHIPPET_PUBLIC_ORIGIN")
	if adminToken != "" && subtle.ConstantTimeCompare([]byte(adminToken), []byte(token)) == 1 {
		return errors.New("admin and Manager authentication must be distinct")
	}
	if publicOrigin != "" && !validPublicOrigin(publicOrigin) {
		return errors.New("WHIPPET_PUBLIC_ORIGIN must be an exact HTTP(S) origin")
	}
	inspectionConfig, err := rundomain.LoadInspectionConfig(os.Getenv("WHIPPET_INSPECTION_CONFIG"))
	if err != nil {
		return fmt.Errorf("inspection configuration: %w", err)
	}
	iceServers, err := rundomain.ParseICEServers(os.Getenv("WHIPPET_LIVE_ICE_SERVERS"))
	if err != nil {
		return err
	}
	port := env("PORT", "8080")
	bindHost := os.Getenv("WHIPPET_BIND_HOST")
	if bindHost != "" && net.ParseIP(bindHost) == nil {
		return errors.New("WHIPPET_BIND_HOST must be an IP address")
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return errors.New("PORT must be 1..65535")
	}
	var gatewayModels []string
	if raw := os.Getenv("WHIPPET_AGENT_GATEWAY_MODEL_IDS"); raw != "" {
		for _, id := range strings.Split(raw, ",") {
			gatewayModels = append(gatewayModels, strings.TrimSpace(id))
		}
	}
	return assembly.Run(assembly.Config{
		DatabaseURL:           databaseURL,
		HealthWorkspace:       os.Getenv("WHIPPET_HEALTH_WORKSPACE_ID"),
		HealthProvider:        os.Getenv("WHIPPET_HEALTH_PROVIDER_ID"),
		HealthReader:          os.Getenv("WHIPPET_HEALTH_PROVIDER_TOKEN"),
		ManagerToken:          token,
		AdminToken:            adminToken,
		PublicOrigin:          publicOrigin,
		BindHost:              bindHost,
		Port:                  port,
		TLSConfig:             tlsConfig,
		ArtifactDir:           env("ARTIFACT_DIR", "./data/artifacts"),
		WebRoot:               os.Getenv("WHIPPET_WEB_ROOT"),
		WebPort:               env("WHIPPET_WEB_PORT", "80"),
		WorkspaceLoginEnabled: os.Getenv("WHIPPET_WORKSPACE_LOGIN_ENABLED") == "true",
		InspectionConfig:      inspectionConfig,
		ICEServers:            iceServers,
		AgentGateway: corgi.AgentGatewayConfig{
			URL: os.Getenv("WHIPPET_AGENT_GATEWAY_URL"), NodeID: os.Getenv("WHIPPET_AGENT_GATEWAY_NODE_ID"),
			NodeToken: os.Getenv("WHIPPET_AGENT_GATEWAY_NODE_TOKEN"), ManagerID: os.Getenv("WHIPPET_AGENT_GATEWAY_MANAGER_ID"), ModelIDs: gatewayModels,
			ExternalNodeID: os.Getenv("WHIPPET_AGENT_GATEWAY_EXTERNAL_NODE_ID"), ExternalNodeToken: os.Getenv("WHIPPET_AGENT_GATEWAY_EXTERNAL_NODE_TOKEN"),
			ExternalProviderID: os.Getenv("WHIPPET_AGENT_GATEWAY_EXTERNAL_PROVIDER_ID"), ExternalModelID: os.Getenv("WHIPPET_AGENT_GATEWAY_EXTERNAL_MODEL_ID"),
		},
		LoadSecretVault: func() (*workspacedomain.SecretVault, error) {
			return loadSecretVault(os.Getenv("WHIPPET_SECRET_MASTER_KEY"), os.Getenv("WHIPPET_SECRET_MASTER_KEY_FILE"), defaultSecretMasterKeyFile)
		},
	}, log)
}

func validPublicOrigin(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" && u.User == nil && u.Path == "" && u.RawQuery == "" && u.Fragment == "" && u.String() == raw
}

func env(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}
