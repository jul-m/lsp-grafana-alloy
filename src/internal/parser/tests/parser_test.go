package parser_test

import (
	"strings"
	"testing"

	"github.com/jul-m/lsp-grafana-alloy/src/internal/parser"
)

const validAlloy = `
prometheus.scrape "main" {
  targets = [{"__address__" = "localhost:9090"}]
  forward_to = [prometheus.remote_write.default.receiver]
}

prometheus.remote_write "default" {
  endpoint {
    url = "http://localhost:9009/api/v1/write"
  }
}
`

const invalidAlloy = `
prometheus.scrape "broken" {
  targets = [{"__address__" = "localhost:9090"}]
  forward_to = [prometheus.remote_write.default.receiver]
`

const normalizeInput = `
prometheus.scrape "main" {
  targets = [{"__address__" = "localhost:9090"}]
}

prometheus.relabel {
  rule {}
}

logging {
  level = "info"
}
`

const inlineEmptyNestedBlock = `
otelcol.receiver.otlp "input" {
	grpc {}

	output {
		metrics = []
		logs    = []
		traces  = []
	}
}
`

func TestParseValid(t *testing.T) {
	f := parser.Parse("test.alloy", validAlloy)

	if len(f.Diagnostics) != 0 {
		t.Errorf("expected 0 diagnostics, got %d: %v", len(f.Diagnostics), f.Diagnostics)
	}
	if len(f.Blocks) < 2 {
		t.Errorf("expected at least 2 blocks, got %d", len(f.Blocks))
	}

	flat := parser.FlatBlocks(f.Blocks)
	if len(flat) < 2 {
		t.Errorf("expected at least 2 flat blocks, got %d", len(flat))
	}

	// Check first block
	found := false
	for _, b := range flat {
		if b.Name == "prometheus.scrape" && b.Label == "main" {
			found = true
			if b.NameRange.Start.Line != 1 {
				t.Errorf("expected prometheus.scrape on line 1, got %d", b.NameRange.Start.Line)
			}
		}
	}
	if !found {
		t.Error("expected to find prometheus.scrape block named 'main'")
	}
}

func TestParseInvalid(t *testing.T) {
	f := parser.Parse("test.alloy", invalidAlloy)

	if len(f.Diagnostics) == 0 {
		t.Error("expected at least 1 diagnostic for invalid syntax")
	}
	for _, d := range f.Diagnostics {
		if d.Severity != 1 {
			t.Errorf("expected severity=1 (error), got %d", d.Severity)
		}
	}
}

func TestTypesCompatibleAcceptsReceiverAliases(t *testing.T) {
	if !parser.TypesCompatible("receiver", "logsreceiver") {
		t.Fatal("expected receiver aliases to be treated as compatible")
	}
	if !parser.TypesCompatible("list(receiver)", "list(logsreceiver)") {
		t.Fatal("expected list(receiver) and list(logsreceiver) to be treated as compatible")
	}
}

func TestGeneratedSemanticSchemaMergesCustomNestedStageBlocks(t *testing.T) {
	schema := parser.NewGeneratedSemanticSchema()

	attrs := schema.ResolvedAttrsForScope("loki.process", "stage.match")
	if attrs == nil {
		t.Fatal("expected attrs for loki.process/stage.match")
	}

	selector, ok := attrs["selector"]
	if !ok || selector.IsBlock {
		t.Fatalf("expected stage.match selector attribute, got: %+v", attrs)
	}

	stageJSON, ok := attrs["stage.json"]
	if !ok || !stageJSON.IsBlock {
		t.Fatalf("expected stage.json nested block to be inherited into stage.match, got: %+v", attrs)
	}

	if !schema.IsAllowedNestedBlock("loki.process", "stage.match", "stage.json") {
		t.Fatal("expected stage.json to be allowed under loki.process/stage.match")
	}
}

func TestParseBlockPositions(t *testing.T) {
	f := parser.Parse("test.alloy", validAlloy)
	for _, b := range parser.FlatBlocks(f.Blocks) {
		if b.NameRange.Start.Line < 0 {
			t.Errorf("block %s: negative line %d", b.Name, b.NameRange.Start.Line)
		}
		if b.NameRange.End.Character <= b.NameRange.Start.Character {
			t.Errorf("block %s: nameEnd (%d) <= nameStart (%d)", b.Name,
				b.NameRange.End.Character, b.NameRange.Start.Character)
		}
	}
}

func TestFlatBlocks(t *testing.T) {
	f := parser.Parse("test.alloy", validAlloy)
	flat := parser.FlatBlocks(f.Blocks)
	// Should include top-level blocks and nested `endpoint` block
	if len(flat) < 3 {
		t.Errorf("expected at least 3 flat blocks (prometheus.scrape, prometheus.remote_write, endpoint), got %d", len(flat))
	}
}

func TestParseAttributesAndNestedBlocks(t *testing.T) {
	f := parser.Parse("test.alloy", validAlloy)
	if len(f.Blocks) < 2 {
		t.Fatalf("expected at least 2 top-level blocks, got %d", len(f.Blocks))
	}

	var scrape *parser.Block
	var remoteWrite *parser.Block
	for i := range f.Blocks {
		b := &f.Blocks[i]
		switch b.Name {
		case "prometheus.scrape":
			scrape = b
		case "prometheus.remote_write":
			remoteWrite = b
		}
	}

	if scrape == nil {
		t.Fatal("missing prometheus.scrape block")
	}
	if len(scrape.Attributes) == 0 {
		t.Fatal("expected prometheus.scrape to have attributes")
	}

	if remoteWrite == nil {
		t.Fatal("missing prometheus.remote_write block")
	}
	if len(remoteWrite.Children) == 0 || remoteWrite.Children[0].Name != "endpoint" {
		t.Fatalf("expected nested endpoint block under prometheus.remote_write, got %+v", remoteWrite.Children)
	}
	endpoint := remoteWrite.Children[0]
	foundURL := false
	for _, attr := range endpoint.Attributes {
		if attr.Name == "url" {
			foundURL = true
		}
	}
	if !foundURL {
		t.Fatal("expected endpoint block to include url attribute")
	}
}

func TestParseSingleLineEmptyNestedBlock(t *testing.T) {
	f := parser.Parse("test.alloy", inlineEmptyNestedBlock)
	if len(f.Diagnostics) != 0 {
		t.Fatalf("expected no diagnostics, got %v", f.Diagnostics)
	}
	if len(f.Blocks) != 1 {
		t.Fatalf("expected 1 top-level block, got %d", len(f.Blocks))
	}

	parent := f.Blocks[0]
	if parent.Name != "otelcol.receiver.otlp" {
		t.Fatalf("unexpected parent block: %q", parent.Name)
	}
	if len(parent.Children) != 2 {
		t.Fatalf("expected grpc and output as sibling child blocks, got %+v", parent.Children)
	}
	if parent.Children[0].Name != "grpc" {
		t.Fatalf("expected first child to be grpc, got %q", parent.Children[0].Name)
	}
	if len(parent.Children[0].Children) != 0 || len(parent.Children[0].Attributes) != 0 {
		t.Fatalf("expected grpc block to be empty, got %+v", parent.Children[0])
	}
	if parent.Children[1].Name != "output" {
		t.Fatalf("expected second child to be output, got %q", parent.Children[1].Name)
	}
	if len(parent.Children[1].Attributes) != 3 {
		t.Fatalf("expected output block attributes to stay under output, got %+v", parent.Children[1].Attributes)
	}
}

func TestParseEmpty(t *testing.T) {
	f := parser.Parse("empty.alloy", "")
	if f == nil {
		t.Fatal("Parse returned nil")
	}
	if len(f.Blocks) != 0 {
		t.Errorf("expected 0 blocks for empty input, got %d", len(f.Blocks))
	}
	if len(f.Diagnostics) != 0 {
		t.Errorf("expected 0 diagnostics for empty input, got %d", len(f.Diagnostics))
	}
}

func TestAnalyzeReportsMissingRequiredCustomMapKey(t *testing.T) {
	text := `local.file_match "logs" {
  path_targets = [{"job" = "app"}]
}
`

	analysis := parser.Analyze("missing-map-key.alloy", text, parser.NewGeneratedSemanticSchema())
	if analysis == nil {
		t.Fatal("expected analysis result")
	}

	found := false
	for _, diag := range analysis.SemanticDiagnostics {
		if strings.Contains(diag.Message, "missing required map key '__path__' for argument 'path_targets' in component 'local.file_match'") {
			found = true
			break
		}
	}

	if !found {
		t.Fatalf("expected missing required map key diagnostic, got: %+v", analysis.SemanticDiagnostics)
	}
}

func TestAnalyzeDoesNotReportRequiredCustomMapKeyWhenPresent(t *testing.T) {
	text := `local.file_match "logs" {
  path_targets = [{"__path__" = "/var/log/*.log", "job" = "app"}]
}
`

	analysis := parser.Analyze("required-map-key-present.alloy", text, parser.NewGeneratedSemanticSchema())
	if analysis == nil {
		t.Fatal("expected analysis result")
	}

	for _, diag := range analysis.SemanticDiagnostics {
		if strings.Contains(diag.Message, "missing required map key '__path__'") {
			t.Fatalf("did not expect missing required map key diagnostic, got: %+v", analysis.SemanticDiagnostics)
		}
	}
}

func TestAnalyzeDoesNotReportRequiredCustomMapKeyWhenCommentPrecedesIt(t *testing.T) {
	text := `local.file_match "application_logs" {
  path_targets = [
    {
      // test
      "__path__" = "/var/log/service-a/*.log",
      "app"      = "collector_a",
    },
  ]
}
`

	analysis := parser.Analyze("required-map-key-comment-before-key.alloy", text, parser.NewGeneratedSemanticSchema())
	if analysis == nil {
		t.Fatal("expected analysis result")
	}

	for _, diag := range analysis.SemanticDiagnostics {
		if strings.Contains(diag.Message, "missing required map key '__path__'") {
			t.Fatalf("did not expect missing required map key diagnostic when key is present after comment, got: %+v", analysis.SemanticDiagnostics)
		}
	}
}

func TestAnalyzeReportsDuplicateMapKey(t *testing.T) {
	text := `local.file_match "application_logs" {
  path_targets = [
    {
      "__path__" = "/var/log/service-a/*.log",
      "job" = "service_a",
      "__path__" = "/var/log/service-b/*.log",
    },
  ]
}
`

	analysis := parser.Analyze("duplicate-map-key.alloy", text, parser.NewGeneratedSemanticSchema())
	if analysis == nil {
		t.Fatal("expected analysis result")
	}

	found := false
	for _, diag := range analysis.SemanticDiagnostics {
		if strings.Contains(diag.Message, "duplicate map key '__path__' for argument 'path_targets' in component 'local.file_match'") {
			found = true
			break
		}
	}

	if !found {
		t.Fatalf("expected duplicate map key diagnostic, got: %+v", analysis.SemanticDiagnostics)
	}
}

func TestSchemaSeparatesExportedFieldsFromArguments(t *testing.T) {
	schema := parser.NewGeneratedSemanticSchema()
	attrs := schema.ResolvedAttrsForScope("local.file", "")
	if attrs == nil {
		t.Fatal("expected local.file root attrs")
	}
	if _, ok := attrs["content"]; ok {
		t.Fatalf("expected exported field 'content' to be excluded from arguments scope, got: %+v", attrs["content"])
	}

	if info, ok := parser.ReferenceAttrInfoForComponent("local.file", "content"); !ok || info.TypeName == "" {
		t.Fatalf("expected exported field 'content' to be resolvable, got: %+v ok=%v", info, ok)
	}
}

func TestReferenceAttrInfoForInstanceRefinesStringSecretExport(t *testing.T) {
	text := `local.file "plain" {
  filename = "/tmp/plain.txt"
}

local.file "secret" {
  filename = "/tmp/secret.txt"
  is_secret = true
}
`

	parsed := parser.Parse("refine-export-type.alloy", text)
	if parsed == nil {
		t.Fatal("expected parsed file")
	}

	plain, ok := parser.ReferenceAttrInfoForInstance(parsed.Blocks, text, "local.file", "plain", "content")
	if !ok {
		t.Fatal("expected plain local.file content export")
	}
	if parser.NormalizeTypeName(plain.TypeName) != "string" {
		t.Fatalf("expected plain content to refine to string, got: %q", plain.TypeName)
	}

	secret, ok := parser.ReferenceAttrInfoForInstance(parsed.Blocks, text, "local.file", "secret", "content")
	if !ok {
		t.Fatal("expected secret local.file content export")
	}
	if parser.NormalizeTypeName(secret.TypeName) != "secret" {
		t.Fatalf("expected secret content to refine to secret, got: %q", secret.TypeName)
	}
}

func TestAnalyzeRefinedExportTypeForSecretArgument(t *testing.T) {
	plainText := `local.file "cfg" {
  filename = "/tmp/config.env"
}

remote.http "example" {
  url = "https://example.com/config"
  client {
    bearer_token = local.file.cfg.content
  }
}
`
	plain := parser.Analyze("refined-export-plain.alloy", plainText, parser.NewGeneratedSemanticSchema())
	if plain == nil {
		t.Fatal("expected analysis result for plain export")
	}
	for _, diag := range plain.SemanticDiagnostics {
		if strings.Contains(diag.Message, "type mismatch: expected string") {
			t.Fatalf("did not expect type mismatch when assigning string to secret argument, got: %+v", plain.SemanticDiagnostics)
		}
	}

	secretText := `local.file "cfg" {
  filename = "/tmp/config.env"
  is_secret = true
}

remote.http "example" {
  url = "https://example.com/config"
  client {
    bearer_token = local.file.cfg.content
  }
}
`
	secret := parser.Analyze("refined-export-secret.alloy", secretText, parser.NewGeneratedSemanticSchema())
	if secret == nil {
		t.Fatal("expected analysis result for secret export")
	}
	for _, diag := range secret.SemanticDiagnostics {
		if strings.Contains(diag.Message, "type mismatch") {
			t.Fatalf("did not expect bearer_token type mismatch when is_secret=true, got: %+v", secret.SemanticDiagnostics)
		}
	}
}

func TestAnalyzeAcceptsSecretStringConcatenation(t *testing.T) {
	text := `prometheus.exporter.mysql "mysql" {
  data_source_name = sys.env("MYSQL_USER") + ":" + sys.env("MYSQL_PASSWORD") + "@tcp(" + sys.env("MYSQL_HOST") + ":" + sys.env("MYSQL_PORT") + ")/"
  enable_collectors = ["heartbeat"]
}
`

	analysis := parser.Analyze("secret-concat.alloy", text, parser.NewGeneratedSemanticSchema())
	if analysis == nil {
		t.Fatal("expected analysis result")
	}
	for _, diag := range analysis.SemanticDiagnostics {
		if strings.Contains(diag.Message, "type mismatch") {
			t.Fatalf("expected secret concatenation to be accepted, got: %+v", analysis.SemanticDiagnostics)
		}
	}
}

func TestAnalyzeReportsTypeMismatchWhenAssigningSecretToStringArgument(t *testing.T) {
	text := `local.file "cfg" {
  filename  = "/tmp/config.env"
  is_secret = true
}

loki.write "logs" {
  endpoint {
    url = local.file.cfg.content
  }
}
`

	analysis := parser.Analyze("secret-to-string-mismatch.alloy", text, parser.NewGeneratedSemanticSchema())
	if analysis == nil {
		t.Fatal("expected analysis result")
	}

	foundMismatch := false
	for _, diag := range analysis.SemanticDiagnostics {
		if strings.Contains(diag.Message, "type mismatch: expected string") {
			foundMismatch = true
			break
		}
	}

	if !foundMismatch {
		t.Fatalf("expected type mismatch when assigning secret to string argument, got: %+v", analysis.SemanticDiagnostics)
	}
}

func TestAnalyzeReportsTypeMismatchWhenAssigningSecretToMapStringValue(t *testing.T) {
	text := `local.file "secret_mode" {
  filename  = "/tmp/secret.env"
  is_secret = true
}

local.file_match "pandora_kapp_logs" {
  path_targets = [
    {
			"__path__" = "/var/log/pandora/pandora_server.log",
      "hostname" = local.file.secret_mode.content,
    },
  ]
}
`

	analysis := parser.Analyze("secret-to-map-string-mismatch.alloy", text, parser.NewGeneratedSemanticSchema())
	if analysis == nil {
		t.Fatal("expected analysis result")
	}

	foundMismatch := false
	for _, diag := range analysis.SemanticDiagnostics {
		if strings.Contains(diag.Message, "type mismatch: expected string") {
			foundMismatch = true
			break
		}
	}

	if !foundMismatch {
		t.Fatalf("expected type mismatch when assigning secret to map(string) value, got: %+v", analysis.SemanticDiagnostics)
	}
}

func TestAnalyzeLocalFileReferenceInListMapDoesNotEmitOutOfScopeFalsePositive(t *testing.T) {
	text := `local.file "host_hostname" {
  filename       = "/run/host/hostname"
  poll_frequency = "24h"
  detector       = "poll"
}

local.file_match "pandora_kapp_logs" {
  path_targets = [
    {
      "__path__"     = "/var/log/pandora/pandora_server.log",
      "hostname"     = local.file.host_hostname.content,
    },
  ]
}
`

	analysis := parser.Analyze("path-targets-existing-ref.alloy", text, parser.NewGeneratedSemanticSchema())
	if analysis == nil {
		t.Fatal("expected analysis result")
	}

	for _, diag := range analysis.SemanticDiagnostics {
		if strings.Contains(diag.Message, `component "local.file.host_hostname.content" does not exist or is out of scope`) {
			t.Fatalf("did not expect out-of-scope false positive for existing reference, got: %+v", analysis.SemanticDiagnostics)
		}
		if strings.Contains(diag.Message, "reference does not exist: local.file.host_hostname.content") {
			t.Fatalf("did not expect missing-reference diagnostic for existing reference, got: %+v", analysis.SemanticDiagnostics)
		}
	}
}

func TestAnalyzeMissingReferenceInSecondListMapElementIsReported(t *testing.T) {
	text := `local.file "host_hostname" {
  filename       = "/run/host/hostname"
  poll_frequency = "24h"
  detector       = "poll"
}

local.file_match "pandora_kapp_logs" {
  path_targets = [
    {
      "__path__"     = "/var/log/pandora/pandora_server.log",
      "hostname"     = local.file.host_hostname.content,
    },
    {
      "__path__"     = "/var/log/pandora/pandora_server.error",
      "hostname"     = local.file.ghost_hostname.content,
    },
  ]
}
`

	analysis := parser.Analyze("path-targets-missing-second-ref.alloy", text, parser.NewGeneratedSemanticSchema())
	if analysis == nil {
		t.Fatal("expected analysis result")
	}

	foundMissing := false
	for _, diag := range analysis.SemanticDiagnostics {
		if strings.Contains(diag.Message, "reference does not exist: local.file.ghost_hostname.content") {
			foundMissing = true
			break
		}
	}

	if !foundMissing {
		t.Fatalf("expected missing-reference diagnostic for second list-map element, got: %+v", analysis.SemanticDiagnostics)
	}
}
