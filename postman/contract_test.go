package postman

import (
	"encoding/json"
	"go/parser"
	"go/token"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/routing"
	"projectpoutinev2/internal/workflow"
	"projectpoutinev2/internal/workflowauthor"
)

// API-1. Changes to fields behind an unchanged URL also need a contract
// check. Compare JSON field names including embedded structs, ignoring
// fields deliberately hidden by the owning service.
func TestWireProperties(t *testing.T) {
	var doc struct {
		Components struct {
			Schemas map[string]struct{ Properties map[string]json.RawMessage }
		}
	}
	readJSON(t, "openapi.json", &doc)
	for name, dto := range map[string]any{
		"Queue": routing.Queue{}, "Member": routing.MemberPriority{}, "Priority": routing.QueuePriority{},
		"Presence": routing.Presence{}, "Graph": workflow.Graph{}, "Node": workflow.Node{},
		"Workflow": workflowauthor.Summary{}, "Run": workflowauthor.RunRecord{}, "Preview": workflow.PreviewResult{},
		"Revision": workflowauthor.Revision{}, "RevisionInfo": workflowauthor.RevisionInfo{}, "Detail": workflowauthor.Detail{},
	} {
		got := slices.Sorted(maps.Keys(doc.Components.Schemas[name].Properties))
		var want []string
		for _, field := range reflect.VisibleFields(reflect.TypeOf(dto)) {
			if field.Anonymous || !field.IsExported() {
				continue
			}
			key, _, _ := strings.Cut(field.Tag.Get("json"), ",")
			if key == "-" {
				continue
			}
			if key == "" {
				key = field.Name
			}
			want = append(want, key)
		}
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("API-1 update %s: documented %v, Go exposes %v", name, got, want)
		}
	}
	// The workspace response wraps the identity with optional stream flags.
	for _, field := range reflect.VisibleFields(reflect.TypeOf(identity.Session{})) {
		key, _, _ := strings.Cut(field.Tag.Get("json"), ",")
		if key != "-" && doc.Components.Schemas["Session"].Properties[key] == nil {
			t.Errorf("missing session property %s", key)
		}
	}
}

func TestDocumentedPreview(t *testing.T) {
	var doc struct {
		Paths map[string]map[string]json.RawMessage
	}
	readJSON(t, "openapi.json", &doc)
	var operation struct {
		RequestBody struct {
			Content map[string]struct{ Example workflow.PreviewInput }
		}
		Responses map[string]struct {
			Content map[string]struct{ Example workflow.PreviewResult }
		}
	}
	if err := json.Unmarshal(doc.Paths["/api/admin/workflows/preview"]["post"], &operation); err != nil {
		t.Fatal(err)
	}
	input := operation.RequestBody.Content["application/json"].Example
	input.Graph.Revision = "draft"
	actual := workflow.Preview(t.Context(), input)
	want := operation.Responses["200"].Content["application/json"].Example
	if actual.Status != "completed" || actual.Status != want.Status || actual.Revision != want.Revision || !slices.Equal(actual.Trace, want.Trace) {
		t.Fatalf("API-1 documented preview does not reproduce: %+v", actual)
	}
}

func TestDiscovery(t *testing.T) {
	files := token.NewFileSet()
	tree, err := parser.ParseFile(files, "fixture.go", `package fixture
 func routes(){
 // mux.HandleFunc("GET /api/comment", ignored)
 const prefix="/api/cases/"
 mux.Handle("GET /api/cases", list)
 for _,action:=range []string{"assign","close"}{mux.HandleFunc("POST "+prefix+action,write)}
 bind("service","PUT /api/cases/{id}","admin",replace)
 }`, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	registrations(t, files, "fixture.go", tree, bindings{}, found)
	want := []string{"GET /api/cases", "POST /api/cases/assign", "POST /api/cases/close", "PUT /api/cases/{id}"}
	if !slices.Equal(slices.Sorted(maps.Keys(found)), want) {
		t.Fatal(found)
	}
}
