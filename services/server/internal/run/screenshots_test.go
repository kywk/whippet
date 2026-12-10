package run

import (
	"errors"
	"strings"
	"testing"

	"github.com/whippet/whippet/services/server/internal/core"
)

func TestScreenshotAllowlistAndQuotas(t *testing.T) {
	valid := "data/" + strings.Repeat("a", 40) + ".png"
	if !ValidArtifact(valid) || !ArtifactAllowed("run", valid) || !ArtifactAllowed("validation", valid) || ArtifactAllowed("author", valid) {
		t.Fatal("PNG kind allowlist mismatch")
	}
	for _, invalid := range []string{
		"data/" + strings.Repeat("A", 40) + ".png",
		"data/" + strings.Repeat("a", 64) + ".png",
		"data/" + strings.Repeat("a", 39) + ".png",
		valid + ".html", "data/../report.html", "../" + valid,
		"data/extra/" + strings.Repeat("a", 40) + ".png", "data/escape.svg",
	} {
		if ValidArtifact(invalid) {
			t.Fatalf("unsafe screenshot name accepted: %q", invalid)
		}
	}
	if ArtifactLimit(valid) != 10<<20 {
		t.Fatal("PNG limit must be 10 MiB")
	}
	if err := checkScreenshotQuota(31, MaxScreenshotTotalBytes-MaxScreenshotBytes, MaxScreenshotBytes); err != nil {
		t.Fatalf("32nd screenshot at exact limits rejected: %v", err)
	}
	for _, limits := range [][3]int64{{32, 0, 1}, {0, MaxScreenshotTotalBytes, 1}, {0, 0, MaxScreenshotBytes + 1}} {
		if err := checkScreenshotQuota(limits[0], limits[1], limits[2]); !errors.Is(err, core.ErrInvalid) {
			t.Fatalf("PNG quota exceeded: %v", limits)
		}
	}
}
