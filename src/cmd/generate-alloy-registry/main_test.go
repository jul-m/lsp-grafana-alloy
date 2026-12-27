package main

import (
	"path/filepath"
	"testing"
)

func TestSlugifyAnchorRemovesDots(t *testing.T) {
	got := slugifyAnchor("stage.labels")
	if got != "stagelabels" {
		t.Fatalf("slugifyAnchor(stage.labels) = %q, want %q", got, "stagelabels")
	}
}

func TestParseComponentDocReadsBlocksTableWithNameHeader(t *testing.T) {
	componentRoot := filepath.Join("..", "..", "..", "submodules", "alloy", "docs", "sources", "reference", "components")
	path := filepath.Join(componentRoot, "loki", "loki.source.azure_event_hubs.md")

	component, ok, err := parseComponentDoc(path, componentRoot, map[string]map[string]generatedAttr{})
	if err != nil {
		t.Fatalf("parseComponentDoc failed: %v", err)
	}
	if !ok {
		t.Fatalf("expected component doc to be parsed")
	}

	rootAttrs := component.Scopes[""]
	authBlock, ok := rootAttrs["authentication"]
	if !ok || !authBlock.IsBlock {
		t.Fatalf("expected authentication nested block in root scope, got: %+v", rootAttrs)
	}

	authScope := component.Scopes["authentication"]
	if _, ok := authScope["mechanism"]; !ok {
		t.Fatalf("expected authentication scope arguments to be parsed, got: %+v", authScope)
	}
}

func TestParseComponentDocUsesSharedExportedFieldsLookup(t *testing.T) {
	componentRoot := filepath.Join("..", "..", "..", "submodules", "alloy", "docs", "sources", "reference", "components")
	sharedRoot := filepath.Join("..", "..", "..", "submodules", "alloy", "docs", "sources", "shared")
	sharedSchemas, err := parseSharedSchemas(sharedRoot)
	if err != nil {
		t.Fatalf("parseSharedSchemas failed: %v", err)
	}
	path := filepath.Join(componentRoot, "prometheus", "prometheus.exporter.unix.md")
	component, ok, err := parseComponentDoc(path, componentRoot, sharedSchemas)
	if err != nil {
		t.Fatalf("parseComponentDoc failed: %v", err)
	}
	if !ok {
		t.Fatalf("expected component doc to be parsed")
	}
	if _, ok := component.Exports["targets"]; !ok {
		t.Fatalf("expected exported field 'targets' from shared lookup to be present, got exports=%+v", component.Exports)
	}
}

func TestSchemaCompletesDocumentation(t *testing.T) {
	documented := map[string]generatedComponent{"loki.demo": {
		Name: "loki.demo",
		Scopes: map[string]map[string]generatedAttr{
			"": {
				"labels":    {Doc: "Labels.", Type: "`map(string)`", Required: true},
				"port":      {Doc: "Port.", Type: "`int`"},
				"misplaced": {Doc: "Belongs to another block."},
			},
			"rule": {"limit": {Doc: "Limit."}},
		},
	}}
	applyComponentSchemas(documented, map[string]blockSchema{
		"loki.demo": {Scopes: map[string]map[string]schemaField{
			"": {
				"labels": {Type: "map(string)"},
				"port":   {Type: "number"},
				"hidden": {Type: "bool", Required: true},
				"stage":  {Block: true},
			},
			"stage":      {"rule": {Block: true, Repeatable: true}},
			"stage/rule": {"limit": {Type: "string"}},
		}},
		"loki.undocumented": {Scopes: map[string]map[string]schemaField{"": {}}},
	})

	root := documented["loki.demo"].Scopes[""]
	if root["labels"].Required || root["labels"].Doc != "Labels." {
		t.Fatalf("the schema decides what is required and keeps the documentation, got %+v", root["labels"])
	}
	if root["port"].Type != "`int`" {
		t.Fatalf("a compatible documented type is more precise and must be kept, got %+v", root["port"])
	}
	if !root["hidden"].Required || root["hidden"].Type != "`bool`" {
		t.Fatalf("an undocumented argument must be added, got %+v", root["hidden"])
	}
	if _, ok := root["misplaced"]; ok {
		t.Fatal("an argument unknown to Alloy must be dropped")
	}
	if limit := documented["loki.demo"].Scopes["stage/rule"]["limit"]; limit.Doc != "Limit." || limit.Type != "`string`" {
		t.Fatalf("documentation must be found from the innermost block name, got %+v", limit)
	}
	if !documented["loki.demo"].Scopes["stage"]["rule"].Repeatable {
		t.Fatal("stage/rule must be repeatable")
	}
	if _, ok := documented["loki.undocumented"]; !ok {
		t.Fatal("an undocumented component must be added")
	}
}

func TestEmbeddedSchemaCoversAlloy(t *testing.T) {
	schema, err := loadSchema()
	if err != nil {
		t.Fatal(err)
	}
	if !schema.Components["loki.process"].Scopes[""]["stage.match"].Repeatable {
		t.Fatal("stage.match must be repeatable in loki.process")
	}
}
