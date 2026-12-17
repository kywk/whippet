package httpapi

import (
	"context"
	"io"
	"os"
	"time"
)

// LabHealthProbes reports what only the Server can observe locally: the report storage.
func LabHealthProbes(reportRoot string) map[string]HealthProbe {
	probes := map[string]HealthProbe{}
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
	return probes
}
