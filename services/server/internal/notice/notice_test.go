package notice

import (
	"encoding/json"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
)

const contracts = "../../../../contracts/"

// Set UPDATE_CONTRACTS=1 to rewrite the published list after adding a code.
func TestPublishedCodesMatchTheCatalog(t *testing.T) {
	want, err := json.MarshalIndent(PublishedCodes(), "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	path := contracts + "server-codes.json"
	if os.Getenv("UPDATE_CONTRACTS") == "1" {
		if err = os.WriteFile(path, append(want, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile(path)
	if err != nil || strings.TrimSpace(string(got)) != string(want) {
		t.Fatalf("%s is out of date, run with UPDATE_CONTRACTS=1 (%v)", path, err)
	}
}

// Every declared constant needs one sentence and a unique snake_case code.
func TestEveryCodeHasOneSentence(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "catalog.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	declared := []string{}
	for _, decl := range file.Decls {
		if group, ok := decl.(*ast.GenDecl); ok && group.Tok == token.CONST {
			for _, spec := range group.Specs {
				value := spec.(*ast.ValueSpec).Values[0].(*ast.BasicLit).Value
				declared = append(declared, strings.Trim(value, `"`))
			}
		}
	}
	slices.Sort(declared)
	if len(slices.Compact(slices.Clone(declared))) != len(declared) {
		t.Fatal("a code is declared twice")
	}
	codes := Codes()
	if len(codes) != len(declared) {
		t.Fatalf("%d codes declared, %d have a sentence", len(declared), len(codes))
	}
	for _, code := range declared {
		if !regexp.MustCompile(`^[a-z][a-z0-9_]*$`).MatchString(code) || strings.TrimSpace(codes[Code(code)]) == "" {
			t.Errorf("%s: malformed code or no sentence", code)
		}
	}
}

func TestTextFillsParametersOnce(t *testing.T) {
	got := CorgiMappingImpact.Text("workspaces", "a、b")
	if got.Message != "此變更會影響既有工作區映射，請先處理：a、b" || got.Params["workspaces"] != "a、b" || got.Code != CorgiMappingImpact {
		t.Fatalf("got %+v", got)
	}
	if text := PermissionDenied.Text(); text.Params != nil {
		t.Fatalf("unexpected parameters %+v", text)
	}
}

func TestWrapKeepsClassificationAndText(t *testing.T) {
	base := errors.New("state conflict")
	err := Wrap(base, TestArchived)
	var coded *Error
	if !errors.Is(err, base) || !errors.As(err, &coded) || coded.Code != TestArchived || err.Error() != "state conflict: 此測試資產已封存" {
		t.Fatalf("got %v", err)
	}
	if Wrap(nil, PermissionDenied).Error() != "權限不足" {
		t.Fatal("the bare sentence changed")
	}
}

func TestWorkerSentencesMatchTheWorker(t *testing.T) {
	raw, err := os.ReadFile(contracts + "testdata/worker-notices.json")
	if err != nil {
		t.Fatal(err)
	}
	var shared map[Code]string
	if err = json.Unmarshal(raw, &shared); err != nil || !reflect.DeepEqual(shared, workerTexts) {
		t.Fatalf("Worker sentences differ (%v)", err)
	}
	for code, text := range shared {
		text = strings.NewReplacer("{used}", "7", "{limit}", "20").Replace(text)
		found := FromWorker(text)
		if len(found) != 1 || found[0].Code != code || found[0].Message != text {
			t.Errorf("%s: got %+v", code, found)
		}
	}
}

func TestFromWorkerNamesOnlyWholeSentences(t *testing.T) {
	budget := "本輪模型請求 20/20。已達預算上限，尚無可保留的已驗證候選稿。請縮小剩餘工作後繼續。"
	found := FromWorker(budget)
	joined := ""
	for _, text := range found {
		joined += text.Message
	}
	if len(found) != 3 || joined != budget || found[0].Params["used"] != 20 || found[0].Params["limit"] != 20 {
		t.Fatalf("got %+v", found)
	}
	remaining := workerTexts[WorkerNextTruncated] + "\n剩餘工作：檢查結帳頁"
	if found = FromWorker(remaining); len(found) != 2 || found[1].Code != WorkerRemainingWork {
		t.Fatalf("got %+v", found)
	}
	for _, free := range []string{"", "已完成登入測試。", budget + "另外補充說明", "先檢查。" + budget} {
		if found = FromWorker(free); found != nil {
			t.Errorf("%q: got %+v", free, found)
		}
	}
}

func TestStoredNoticesRoundTrip(t *testing.T) {
	if Encode(nil) != nil {
		t.Fatal("no notices must store NULL")
	}
	var list List
	if err := list.Scan([]byte(Encode([]Text{ContextChanged.Text()}).(string))); err != nil || len(list) != 1 || list[0].Code != ContextChanged || list[0].Message != ContextChanged.Text().Message {
		t.Fatalf("got %+v, %v", list, err)
	}
	if err := list.Scan(nil); err != nil || list != nil {
		t.Fatalf("got %+v, %v", list, err)
	}
	if list.Scan(1) == nil {
		t.Fatal("an unknown type was accepted")
	}
}
