package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"time"
)

// LabHealthProbes uses the configured server trust roots and read-only Corgi
// credentials. Do not pass the node or Project Key as the provider reader.
func LabHealthProbes(db *sql.DB, checksum int32, reportRoot, gateway, reader, provider string, transport http.RoundTripper) map[string]HealthProbe {
	probes := map[string]HealthProbe{}
	if db != nil {
		probes["flyway"] = func(ctx context.Context) HealthObservation {
			var match bool
			err := db.QueryRowContext(ctx, `SELECT COUNT(*)=1 AND bool_and(version='1' AND success AND checksum=$1) FROM public.flyway_schema_history`, checksum).Scan(&match)
			if err != nil || !match {
				return HealthObservation{"unavailable", time.Now()}
			}
			return HealthObservation{"ok", time.Now()}
		}
	}
	if reportRoot != "" {
		probes["storage"] = func(context.Context) HealthObservation {
			f, err := os.Open(reportRoot)
			if err == nil {
				defer f.Close()
				_, err = f.Readdirnames(1)
			}
			if err != nil && err != io.EOF {
				return HealthObservation{"unavailable", time.Now()}
			}
			return HealthObservation{"ok", time.Now()}
		}
	}
	u, err := url.Parse(gateway)
	if err == nil && u.Scheme == "https" && u.Host != "" && u.User == nil && u.RawQuery == "" && u.Fragment == "" && reader != "" && provider != "" {
		client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		probes["provider"] = func(ctx context.Context) HealthObservation {
			req, err := http.NewRequestWithContext(ctx, "GET", u.JoinPath("v1/admin/providers").String(), nil)
			if err != nil {
				return HealthObservation{}
			}
			req.Header.Set("Authorization", "Bearer "+reader)
			resp, err := client.Do(req)
			if err != nil {
				return HealthObservation{}
			}
			defer resp.Body.Close()
			var catalog struct {
				Providers []struct {
					ID        string `json:"id"`
					Enabled   bool   `json:"enabled"`
					Available bool   `json:"available"`
					Mode      string `json:"connection_mode"`
					State     string `json:"connection_state"`
				} `json:"providers"`
			}
			if resp.StatusCode != 200 || json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&catalog) != nil {
				return HealthObservation{}
			}
			for _, p := range catalog.Providers {
				if p.ID != provider || p.Mode != "outbound" {
					continue
				}
				if p.State == "disconnected" {
					return HealthObservation{"offline", time.Now()}
				}
				if p.State != "connected" {
					return HealthObservation{}
				}
				if !p.Enabled || !p.Available {
					return HealthObservation{"unavailable", time.Now()}
				}
				return HealthObservation{"ok", time.Now()}
			}
			return HealthObservation{}
		}
	}
	return probes
}
