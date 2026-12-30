package httpapi

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// contracts/http-routes.md is the list a rebuild starts from.
func TestRouteIndexMatchesRegistrations(t *testing.T) {
	index, err := os.ReadFile("../../../../contracts/http-routes.md")
	if err != nil {
		t.Fatal(err)
	}
	documented := map[string]bool{}
	for _, m := range regexp.MustCompile("(?m)^\\| `([A-Z]+ /[^`]+)` \\|").FindAllStringSubmatch(string(index), -1) {
		documented[m[1]] = true
	}
	registration := regexp.MustCompile(`"((?:GET|POST|PUT|PATCH|DELETE) /[^"]*)"`)
	registered := map[string]bool{}
	for _, dir := range []string{".", "../bridge"} {
		files, _ := filepath.Glob(filepath.Join(dir, "*.go"))
		for _, name := range files {
			if strings.HasSuffix(name, "_test.go") {
				continue
			}
			source, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			text := strings.NewReplacer(`"+customReportRoute+"`, customReportRoute, `"+customReportRoute,`, customReportRoute+`",`).Replace(string(source))
			for _, m := range registration.FindAllStringSubmatch(text, -1) {
				registered[m[1]] = true
			}
		}
	}
	if len(registered) < 100 {
		t.Fatalf("found only %d registrations", len(registered))
	}
	for route := range registered {
		if !documented[route] {
			t.Errorf("not in contracts/http-routes.md: %s", route)
		}
	}
	for route := range documented {
		if !registered[route] {
			t.Errorf("no longer registered: %s", route)
		}
	}
}
