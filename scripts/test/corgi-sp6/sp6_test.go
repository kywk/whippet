package sp6

import (
	"os"
	"strings"
	"testing"

	corgi "github.com/whippet/corgi/sdks/go"
)

func root(t *testing.T) string {
	t.Helper()
	r := os.Getenv("WHIPPET_ROOT")
	if r == "" {
		t.Skip("WHIPPET_ROOT unset; use run.sh")
	}
	return r
}

// 離線 Validate：真實八份技能與兩個需求（真實 SDK、無網路）。
func TestManifestValidateRealSkills(t *testing.T) {
	doc, err := Document(root(t), "whippet-sp6-parent")
	if err != nil {
		t.Fatal(err)
	}
	m, err := corgi.Validate(corgi.ManifestInput{Document: doc})
	if err != nil {
		t.Fatalf("validate: %v", err)
	}
	if !strings.HasPrefix(m.ManifestHash, "sha256:") {
		t.Fatal(m.ManifestHash)
	}
	again, _ := Document(root(t), "whippet-sp6-parent")
	m2, err := corgi.Validate(corgi.ManifestInput{Document: again})
	if err != nil || m2.ManifestHash != m.ManifestHash {
		t.Fatalf("hash not deterministic: %v", err)
	}
	for _, s := range doc.Skills {
		t.Logf("skill %s.%s bytes=%d", Namespace, s.Name, len(s.Content))
		if len(s.Content) > 32768 {
			t.Errorf("%s over 32768", s.Name)
		}
	}
	t.Logf("manifestHash=%s", m.ManifestHash)
}

// 反例：Validate 必須拒絕的輸入。
func TestManifestRejects(t *testing.T) {
	r := root(t)
	mut := func(f func(d *corgi.ManifestDocument)) error {
		d, err := Document(r, "whippet-sp6-parent")
		if err != nil {
			t.Fatal(err)
		}
		f(d)
		_, err = corgi.Validate(corgi.ManifestInput{Document: d})
		return err
	}
	cases := map[string]func(d *corgi.ManifestDocument){
		"no namespace":      func(d *corgi.ManifestDocument) { d.Namespace = "" },
		"body over 32KiB":   func(d *corgi.ManifestDocument) { d.Skills[0].Content = strings.Repeat("a", 32769) },
		"duplicate skill":   func(d *corgi.ManifestDocument) { d.Skills = append(d.Skills, d.Skills[0]) },
		"unknown reference": func(d *corgi.ManifestDocument) { d.Agents[0].RequiredSkills = []any{"whippet.nope"} },
		"reserved ns":       func(d *corgi.ManifestDocument) { d.Namespace = "corgi" },
		"file escape": func(d *corgi.ManifestDocument) {
			d.Skills[0].Content, d.Skills[0].File = "", "../../etc/passwd"
		},
	}
	for name, f := range cases {
		err := mut(f)
		t.Logf("%-18s -> %v", name, err)
		if name == "unknown reference" {
			// 離線 Validate 不查核准範圍：缺件在 Plan／Register 由 Gateway 列為阻擋項（本機未驗）。
			if err != nil {
				t.Errorf("offline Validate unexpectedly resolved references: %v", err)
			}
			continue
		}
		if err == nil {
			t.Errorf("%s: expected rejection", name)
		}
	}
}
