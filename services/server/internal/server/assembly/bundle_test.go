package assembly

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/core"
	rundomain "github.com/whippet/whippet/services/server/internal/run"
	"github.com/whippet/whippet/services/server/internal/server"
	"github.com/whippet/whippet/services/server/internal/testcase"
)

const m10BundleSpec = "import {test,expect} from '@playwright/test'; import {prepare} from '@lib/setup'; test('case',async({page})=>{const result=await test.step('Stage 1: prepare',()=>prepare({page}));await test.step('Stage 2: verify',async()=>{await expect(page.getByRole('heading')).toHaveText('alpha');expect(result.name).toBe('alpha');});});"
const m10BundleModule = "export async function prepare({page}){await page.setContent('<h1>alpha</h1>');return {name:'alpha'};}"

func TestM10BundleHashAndDispatch(t *testing.T) {
	b := rundomain.RunBundle{SchemaVersion: 1, Files: []rundomain.RunFile{{Path: "tests/test.spec.ts", Content: m10BundleSpec, Origin: "manual"}, {Path: "lib/setup.ts", Content: m10BundleModule, Origin: "manual"}}}
	hash, err := b.Hash()
	if err != nil {
		t.Fatal(err)
	}
	reverse := rundomain.RunBundle{SchemaVersion: 1, Files: []rundomain.RunFile{b.Files[1], b.Files[0]}}
	same, err := reverse.Hash()
	if err != nil || hash != same {
		t.Fatal("file order changed hash", err)
	}
	b.Files[0].Origin = "ai"
	changed, err := b.Hash()
	if err != nil || changed == hash || b.Origin() != "ai" {
		t.Fatal("origin missing from bundle identity", err)
	}
	if _, err := decodeRunBundle([]byte(core.JSONText(b.Files)), []byte(b.MetadataJSON()), &changed, b.Entry(), "manual"); err == nil {
		t.Fatal("manual aggregate overrode AI file")
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	engine := newFixtureEngine(newFlowStore(), log)
	defer engine.Close()
	peer := &recordPeer{}
	session := attachDispatchTest(t, engine, "m10", peer)
	a := rundomain.Assignment{Run: rundomain.Run{ID: core.NewID(), Kind: "validation", ScriptOrigin: "ai"}, AttemptID: core.NewID(), Script: b.Entry(), Files: b.Files, TimeoutMS: 20000}
	if err := engine.SendDispatch(session, server.DispatchFor(a), "dispatch"); err != nil {
		t.Fatal(err)
	}
	var wire struct {
		Script       string              `json:"script"`
		Files        []rundomain.RunFile `json:"files"`
		ScriptOrigin string              `json:"scriptOrigin"`
	}
	if err = json.Unmarshal(peer.messages[0].Payload, &wire); err != nil || wire.Script != b.Entry() || len(wire.Files) != 2 || wire.ScriptOrigin != "ai" {
		t.Fatal("dispatch bundle lost", err)
	}
	if strings.Contains(string(peer.messages[0].Payload), `"moduleAbi"`) {
		t.Fatal("Use Case dispatch exposed Module ABI")
	}
	modulePeer := &recordPeer{}
	moduleSession := attachDispatchTest(t, engine, "m10", modulePeer)
	a.ModuleABI = &core.ModuleABI{Slug: "setup", ExportName: "prepare"}
	if err := engine.SendDispatch(moduleSession, server.DispatchFor(a), "dispatch"); err != nil {
		t.Fatal(err)
	}
	var moduleWire struct {
		ModuleABI *core.ModuleABI `json:"moduleAbi"`
	}
	if json.Unmarshal(modulePeer.messages[0].Payload, &moduleWire) != nil || moduleWire.ModuleABI == nil || *moduleWire.ModuleABI != *a.ModuleABI {
		t.Fatal("Module dispatch lost trusted ABI")
	}
}
func TestM10BundleInvalidInputsAndMetadataGate(t *testing.T) {
	for _, path := range []string{"../outside.ts", "lib/../outside.ts", "/tmp/x", "lib/x\\y.ts", "lib/a/b.ts"} {
		b := rundomain.RunBundle{SchemaVersion: 1, Files: []rundomain.RunFile{{Path: "tests/test.spec.ts", Content: "test", Origin: "manual"}, {Path: path, Content: "x", Origin: "manual"}}}
		if _, err := b.Hash(); err == nil {
			t.Fatal("invalid file accepted", path)
		}
	}
	b := rundomain.RunBundle{SchemaVersion: 1, Files: []rundomain.RunFile{{Path: "tests/test.spec.ts", Content: strings.Repeat("x", testcase.MaxScriptBytes+1), Origin: "manual"}}}
	if _, err := b.Hash(); err == nil {
		t.Fatal("oversize file accepted")
	}
	b.Files = []rundomain.RunFile{{Path: "tests/test.spec.ts", Content: "x", Origin: "manual"}, {Path: "tests/test.spec.ts", Content: "y", Origin: "manual"}}
	if _, err := b.Hash(); err == nil {
		t.Fatal("duplicate entry accepted")
	}
}

func bundleForDraft(ctx context.Context, q core.QueryDB, d testcase.DraftState) (*rundomain.RunBundle, error) {
	return rundomain.BuildBundle(ctx, q, d, author.ValidateModuleArguments)
}

func decodeRunBundle(files, metadata []byte, hash *string, script, origin string) (*rundomain.RunBundle, error) {
	return rundomain.DecodeBundle(files, metadata, hash, script, origin, author.ValidateModuleArguments)
}
