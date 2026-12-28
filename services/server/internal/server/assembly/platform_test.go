package assembly

import (
	"encoding/json"
	"testing"

	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/core"
	"github.com/whippet/whippet/services/server/internal/testcase"
)

func TestM10StageBindingAndPinnedVersion(t *testing.T) {
	module, version, other := core.NewID(), core.NewID(), core.NewID()
	stages := []testcase.Stage{{ID: "first", Title: "first", Kind: "module", ModuleTestID: module, ModuleVersionID: version}, {ID: "second", Title: "second", Kind: "module", ModuleTestID: module, ModuleVersionID: version, Args: map[string]testcase.StageArgument{"input": {Kind: "binding", StageID: "first", Path: []string{}}}}}
	if err := testcase.ValidateStages(stages); err != nil {
		t.Fatal(err)
	}
	stages[1].ModuleVersionID = other
	if testcase.ValidateStages(stages) == nil {
		t.Fatal("same module with different version accepted")
	}
	stages[1].ModuleVersionID = version
	stages[1].Args["page"] = testcase.StageArgument{Kind: "literal", Value: json.RawMessage(`null`)}
	if testcase.ValidateStages(stages) == nil {
		t.Fatal("page override accepted")
	}
	delete(stages[1].Args, "page")
	stages[1].Args["input"] = testcase.StageArgument{Kind: "binding", StageID: "later"}
	if testcase.ValidateStages(stages) == nil {
		t.Fatal("forward binding accepted")
	}
	stages[0] = testcase.Stage{ID: "first", Title: "inline", Kind: "inline", Script: "return 1"}
	stages[1].Args["input"] = testcase.StageArgument{Kind: "binding", StageID: "first"}
	if testcase.ValidateStages(stages) == nil {
		t.Fatal("inline result binding accepted")
	}
}
func TestM10ModuleIdentity(t *testing.T) {
	validateModule := func(m *testcase.Module, slug string) error {
		return testcase.ValidateModule(m, slug, author.ValidateModuleArguments)
	}
	module := &testcase.Module{Slug: "login", ModuleKind: "setup", ExportName: "login", Harness: "test('login', async ({page}) => {});"}
	if err := validateModule(module, "login"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"default", "await", "a-b", "x);evil()", ""} {
		module.ExportName = name
		if validateModule(module, "login") == nil {
			t.Fatalf("accepted export %q", name)
		}
	}
	module.ExportName = "login"
	if validateModule(module, "different") == nil {
		t.Fatal("slug rename accepted")
	}
}
