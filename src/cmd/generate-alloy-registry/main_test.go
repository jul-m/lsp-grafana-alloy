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

	component, ok, err := parseComponentDoc(path, componentRoot, map[string]map[string]generatedAttr{}, repeatabilityCatalog{})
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

func TestParseComponentDocDetectsRepeatableStageBlocks(t *testing.T) {
	componentRoot := filepath.Join("..", "..", "..", "submodules", "alloy", "docs", "sources", "reference", "components")
	path := filepath.Join(componentRoot, "loki", "loki.process.md")
	repeatability := repeatabilityCatalog{Components: map[string]map[string]bool{
		"loki.process": {
			"stage.match": true,
		},
	}}

	component, ok, err := parseComponentDoc(path, componentRoot, map[string]map[string]generatedAttr{}, repeatability)
	if err != nil {
		t.Fatalf("parseComponentDoc failed: %v", err)
	}
	if !ok {
		t.Fatalf("expected component doc to be parsed")
	}

	rootAttrs := component.Scopes[""]
	stageMatch, ok := rootAttrs["stage.match"]
	if !ok || !stageMatch.IsBlock {
		t.Fatalf("expected stage.match nested block in root scope, got: %+v", rootAttrs)
	}
	if !stageMatch.Repeatable {
		t.Fatalf("expected stage.match to be marked repeatable")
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
	component, ok, err := parseComponentDoc(path, componentRoot, sharedSchemas, repeatabilityCatalog{})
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

func TestLoadRepeatabilityCatalogFromAlloyLibrary(t *testing.T) {
	repoRoot := filepath.Join("..", "..", "..", "submodules", "alloy")
	catalog, err := loadRepeatabilityCatalog(repoRoot)
	if err != nil {
		t.Fatalf("loadRepeatabilityCatalog failed: %v", err)
	}

	componentPaths, ok := catalog.Components["loki.process"]
	if !ok {
		t.Fatalf("expected loki.process repeatability metadata to be present")
	}
	if !componentPaths["stage.match"] {
		t.Fatalf("expected stage.match to be repeatable in loki.process metadata")
	}
}
