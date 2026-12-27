package main

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

// schemaField describes an argument or a block, as declared by Alloy's Go types.
type schemaField struct {
	Type       string `json:"type,omitempty"`
	Required   bool   `json:"required,omitempty"`
	Block      bool   `json:"block,omitempty"`
	Repeatable bool   `json:"repeatable,omitempty"`
	Label      bool   `json:"label,omitempty"`
}

type blockSchema struct {
	Scopes  map[string]map[string]schemaField `json:"scopes"`
	Exports map[string]schemaField            `json:"exports,omitempty"`
}

type alloySchema struct {
	Components   map[string]blockSchema `json:"components"`
	ConfigBlocks map[string]blockSchema `json:"config_blocks"`
}

//go:embed alloy_schema.json
var embeddedSchema []byte

//go:embed alloyschema/main.go.txt
var schemaProgram []byte

func loadSchema() (alloySchema, error) {
	var schema alloySchema
	if err := json.Unmarshal(embeddedSchema, &schema); err != nil {
		return schema, fmt.Errorf("decode alloy_schema.json: %w", err)
	}
	return schema, nil
}

// refreshSchema runs the schema program inside the Alloy module, which compiles Alloy, and writes its
// output to path. The program is added with a build overlay, so the Alloy checkout is left untouched.
func refreshSchema(repoRoot, path string) error {
	repo, err := filepath.Abs(repoRoot)
	if err != nil {
		return err
	}
	dir, err := os.MkdirTemp("", "alloy-schema-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)

	program := filepath.Join(dir, "main.go")
	if err := os.WriteFile(program, schemaProgram, 0o600); err != nil {
		return err
	}
	overlay, err := json.Marshal(map[string]map[string]string{
		"Replace": {filepath.Join(repo, "internal", "cmd", "lspschema", "main.go"): program},
	})
	if err != nil {
		return err
	}
	overlayPath := filepath.Join(dir, "overlay.json")
	if err := os.WriteFile(overlayPath, overlay, 0o600); err != nil {
		return err
	}

	var stdout bytes.Buffer
	cmd := exec.Command("go", "run", "-overlay", overlayPath, "./internal/cmd/lspschema")
	cmd.Dir = repo
	cmd.Stdout = &stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("extract the schema from Alloy: %w", err)
	}
	var schema alloySchema
	if err := json.Unmarshal(stdout.Bytes(), &schema); err != nil {
		return fmt.Errorf("decode the extracted schema: %w", err)
	}
	return os.WriteFile(path, stdout.Bytes(), 0o644)
}
