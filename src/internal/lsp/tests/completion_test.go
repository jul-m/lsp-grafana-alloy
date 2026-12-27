package lsp_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestCompletionPrefersTopLevelOnBlankLineWithStaleTree(t *testing.T) {
	ep := newEndpoint(t)
	uri := "file:///stale-tree.alloy"
	didOpenDoc(t, ep, uri, "\n", 1)

	items, _ := completionItemsAt(t, ep, uri, 0, 0)

	var hasLogging bool
	var hasLevel bool
	for _, item := range items {
		switch item.Label {
		case "logging":
			hasLogging = true
		case "level":
			hasLevel = true
		}
	}

	if !hasLogging {
		t.Fatalf("expected top-level component completion, got: %+v", items)
	}
	if hasLevel {
		t.Fatalf("did not expect stale nested value completions on a blank line, got: %+v", items)
	}
}

func TestCompletionUsesParserContext(t *testing.T) {
	ep := newEndpoint(t)
	uri := "file:///parser-context-wins.alloy"
	currentText := "`loki.process \"main\" {\n  \n}\n`"
	currentText = strings.Trim(currentText, "`")
	didOpenDoc(t, ep, uri, currentText, 1)

	items, _ := completionItemsAt(t, ep, uri, 1, 2)

	var hasStageCompletion bool
	for _, item := range items {
		if strings.HasPrefix(item.Label, "stage.") {
			hasStageCompletion = true
		}
		if item.Label == "level" {
			t.Fatalf("did not expect stale logging completion, got: %+v", items)
		}
	}

	if !hasStageCompletion {
		t.Fatalf("expected parser-based stage completions, got: %+v", items)
	}
}

func TestCompletionConstantDetailAndDocumentation(t *testing.T) {
	ep := newEndpoint(t)
	uri := "file:///constant-completion.alloy"
	text := "prometheus.scrape \"main\" {\n  targets = [{\"__address__\" = \"localhost:9090\"}]\n  forward_to = [constants.]\n}\n"
	didOpenDoc(t, ep, uri, text, 1)

	items, _ := completionItemsAt(t, ep, uri, 2, len("  forward_to = [constants."))

	var constantItem *completionItem
	for _, item := range items {
		if item.Label == "constants.hostname" {
			constantItem = &item
			break
		}
	}

	if constantItem == nil {
		t.Fatalf("expected constants.hostname completion, got: %+v", items)
	}

	expectedDetail := "Constant | The hostname of the machine Alloy is running on."
	if constantItem.Detail != expectedDetail {
		t.Fatalf("expected constant detail %q, got %q", expectedDetail, constantItem.Detail)
	}

	docText := completionDocumentationText(*constantItem)
	if !strings.Contains(docText, "[Constant] constants.hostname") {
		t.Fatalf("expected completion documentation to include constant hover title, got: %q", docText)
	}
	if !strings.Contains(docText, "The hostname of the machine Alloy is running on.") {
		t.Fatalf("expected completion documentation to include the constant description, got: %q", docText)
	}
}

// TestCompletionInfersContextDuringEdit ensures that when the parser context is
// temporarily incomplete while typing, completion still infers the open block
// stack from text and proposes attribute/value suggestions.
func TestCompletionInfersContextDuringEdit(t *testing.T) {
	ep := newEndpoint(t)
	uri := "file:///context-inference-during-edit.alloy"

	// Simulate an intermediate edit with an unclosed block.
	// Cursor is positioned after "forward_to = " (before any list/value is typed).
	editText := "prometheus.scrape \"main\" {\n  targets = [{\"__address__\" = \"localhost:9090\"}]\n  forward_to = "
	didOpenDoc(t, ep, uri, editText, 1)

	items, _ := completionItemsAt(t, ep, uri, 2, len("  forward_to = "))

	var hasListLiteral bool
	for _, item := range items {
		if item.Label == "[]" {
			hasListLiteral = true
		}
	}
	if !hasListLiteral {
		t.Fatalf("expected [] list-literal completion from inferred parser context, got: %+v", items)
	}
}

func TestCompletionAppliesVirtualCloseBeforeLabeledTopLevelDeclaration(t *testing.T) {
	ep := newEndpoint(t)
	uri := "file:///virtual-close-labeled-top-level.alloy"

	text := "prometheus.scrape \"main\" {\n  targets = [{\"__address__\" = \"localhost:9090\"}]\n  forward_to = []\nprometheus.remote_write \"sink\" {\n  \n}\n"
	didOpenDoc(t, ep, uri, text, 1)

	items, _ := completionItemsAt(t, ep, uri, 4, 2)

	var hasEndpoint bool
	var hasTargets bool
	for _, item := range items {
		switch item.Label {
		case "endpoint":
			hasEndpoint = true
		case "targets":
			hasTargets = true
		}
	}

	if !hasEndpoint {
		t.Fatalf("expected prometheus.remote_write context after virtual close, got: %+v", items)
	}
	if hasTargets {
		t.Fatalf("did not expect prometheus.scrape arguments to leak into second top-level block, got: %+v", items)
	}
}

func TestCompletionAppliesVirtualCloseBeforeKnownUnlabeledTopLevelDeclaration(t *testing.T) {
	ep := newEndpoint(t)
	uri := "file:///virtual-close-unlabeled-top-level.alloy"

	text := "prometheus.scrape \"main\" {\n  targets = [{\"__address__\" = \"localhost:9090\"}]\n  forward_to = []\nlogging {\n  \n}\n"
	didOpenDoc(t, ep, uri, text, 1)

	items, _ := completionItemsAt(t, ep, uri, 4, 2)

	var hasLevel bool
	var hasTargets bool
	for _, item := range items {
		switch item.Label {
		case "level":
			hasLevel = true
		case "targets":
			hasTargets = true
		}
	}

	if !hasLevel {
		t.Fatalf("expected logging context after virtual close on known unlabeled top-level block, got: %+v", items)
	}
	if hasTargets {
		t.Fatalf("did not expect prometheus.scrape arguments to leak into logging block, got: %+v", items)
	}
}

func TestCompletionSuggestsStageBlocksInsideStageMatch(t *testing.T) {
	ep := newEndpoint(t)
	uri := "file:///stage-match-blocks.alloy"

	text := "loki.process \"main\" {\n  stage.match {\n    \n  }\n}\n"
	didOpenDoc(t, ep, uri, text, 1)

	items, _ := completionItemsAt(t, ep, uri, 2, 4)

	var hasSelector bool
	var hasStageJSON bool
	for _, item := range items {
		if item.Label == "selector" {
			hasSelector = true
		}
		if item.Label == "stage.json" {
			hasStageJSON = true
		}
	}

	if !hasSelector {
		t.Fatalf("expected stage.match attributes to be suggested, got: %+v", items)
	}
	if !hasStageJSON {
		t.Fatalf("expected stage.* block suggestion inside stage.match, got: %+v", items)
	}
}

func TestCompletionSkipsDuplicateSingletonTopLevelBlock(t *testing.T) {
	ep := newEndpoint(t)
	uri := "file:///duplicate-singleton-top-level.alloy"

	text := "logging {\n  level = \"info\"\n}\n\n"
	didOpenDoc(t, ep, uri, text, 1)

	items, _ := completionItemsAt(t, ep, uri, 3, 0)

	for _, item := range items {
		if item.Label == "logging" {
			t.Fatalf("did not expect duplicate singleton top-level suggestion, got: %+v", items)
		}
	}
}

func TestCompletionSkipsDuplicateAttributeAndSingletonNestedBlockSuggestions(t *testing.T) {
	ep := newEndpoint(t)
	uri := "file:///duplicate-attr-and-block-suggestions.alloy"

	text := "loki.write \"logs\" {\n  endpoint {\n    url = \"http://localhost:3100/loki/api/v1/push\"\n\n  }\n\n  wal {\n\n  }\n\n}\n"
	didOpenDoc(t, ep, uri, text, 1)

	endpointItems, _ := completionItemsAt(t, ep, uri, 3, 4)
	for _, item := range endpointItems {
		if item.Label == "url" {
			t.Fatalf("did not expect duplicate attribute suggestion in endpoint, got: %+v", endpointItems)
		}
	}

	parentItems, _ := completionItemsAt(t, ep, uri, 9, 2)
	hasEndpoint := false
	for _, item := range parentItems {
		if item.Label == "endpoint" {
			hasEndpoint = true
		}
		if item.Label == "wal" {
			t.Fatalf("did not expect duplicate singleton nested block suggestion, got: %+v", parentItems)
		}
	}

	if !hasEndpoint {
		t.Fatalf("expected repeatable nested block suggestion for endpoint, got: %+v", parentItems)
	}
}

func TestCompletionInIncompleteSiblingBlockDoesNotBorrowDeclarationsFromFirstSibling(t *testing.T) {
	ep := newEndpoint(t)
	uri := "file:///incomplete-sibling-context.alloy"

	baseText := "loki.source.file \"condor\" {\n	targets = local.file_match.condor.targets\n	tail_from_end = true\n	forward_to    = [loki.process.condor.receiver]\n}\n"
	didOpenDoc(t, ep, uri, baseText, 1)

	incompleteText := baseText + "\nloki.source.file \"bitvize\" {\n\t\n"
	didChangeDoc(t, ep, uri, incompleteText, 2)

	items, _ := completionItemsAt(t, ep, uri, 7, 1)

	labels := map[string]bool{}
	for _, item := range items {
		labels[item.Label] = true
	}

	if !labels["targets"] || !labels["tail_from_end"] || !labels["forward_to"] {
		t.Fatalf("expected loki.source.file arguments in incomplete sibling block, got: %+v", items)
	}
}

func TestCompletionInEmptyConfigurationBlockSuggestsArguments(t *testing.T) {
	ep := newEndpoint(t)
	uri := "file:///empty-config-block.alloy"

	text := "http {\n  auth {\n    \n  }\n}\n"
	didOpenDoc(t, ep, uri, text, 1)

	items, _ := completionItemsAt(t, ep, uri, 2, 4)

	labels := map[string]bool{}
	for _, item := range items {
		labels[item.Label] = true
	}

	if !labels["basic"] || !labels["filter"] {
		t.Fatalf("expected auth block arguments (basic, filter), got: %+v", items)
	}
}

func TestCompletionInSecondStageRegexBlockSuggestsArguments(t *testing.T) {
	ep := newEndpoint(t)
	uri := "file:///double-stage-regex.alloy"

	text := "loki.process \"main_pipeline\" {\n  stage.regex {\n    source     = \"filename\"\n    expression = \"^/var/log/(?P<test>[^/]+)\"\n  }\n  stage.regex {\n    \n  }\n}\n"
	didOpenDoc(t, ep, uri, text, 1)

	items, _ := completionItemsAt(t, ep, uri, 6, 4)

	labels := map[string]bool{}
	for _, item := range items {
		labels[item.Label] = true
	}

	if !labels["source"] || !labels["expression"] {
		t.Fatalf("expected stage.regex arguments (source, expression) in second block, got: %+v", items)
	}
}

func TestCompletionOnWhitespaceLineDoesNotLeakEnumValueContext(t *testing.T) {
	ep := newEndpoint(t)
	uri := "file:///logging-whitespace-line.alloy"

	text := "logging {\n\tformat = \"logfmt\"\n\t\n\tlevel  = \"info\"\n}\n"
	didOpenDoc(t, ep, uri, text, 1)

	items, _ := completionItemsAt(t, ep, uri, 2, 1)

	labels := map[string]bool{}
	for _, item := range items {
		labels[item.Label] = true
	}

	if labels[`"logfmt"`] || labels[`"json"`] {
		t.Fatalf("expected argument context on whitespace line, got stale enum values: %+v", items)
	}
	if !labels["write_to"] {
		t.Fatalf("expected argument completion on whitespace line, got: %+v", items)
	}
}

func TestCompletionAfterDotTriggerInIncompleteReferenceValue(t *testing.T) {
	ep := newEndpoint(t)
	uri := "file:///dot-trigger-reference.alloy"

	text := "loki.write \"logs\" {\n  endpoint {\n    url = \"http://localhost:3100/loki/api/v1/push\"\n  }\n}\n\nloki.source.file \"application_logs\" {\n  forward_to = [loki.write.logs."
	didOpenDoc(t, ep, uri, text, 1)

	line := 7
	char := len("  forward_to = [loki.write.logs.")
	request := fmt.Sprintf(
		`{"jsonrpc":"2.0","id":2,"method":"textDocument/completion","params":{"textDocument":{"uri":%s},"position":{"line":%d,"character":%d},"context":{"triggerKind":2,"triggerCharacter":"."}}}`,
		quoteJSON(uri),
		line,
		char,
	)

	resp, err := ep.HandleMessage(request)
	if err != nil {
		t.Fatalf("completion failed: %v", err)
	}

	var decoded completionResponse
	if err := json.Unmarshal([]byte(resp), &decoded); err != nil {
		t.Fatalf("invalid completion response JSON: %v", err)
	}

	items := decoded.Items()
	if len(items) == 0 {
		t.Fatalf("expected non-empty completion list after '.' trigger, got: %s", resp)
	}

	foundReceiverRef := false
	for _, item := range items {
		if strings.HasSuffix(item.Label, ".receiver") {
			foundReceiverRef = true
			break
		}
	}
	if !foundReceiverRef {
		t.Fatalf("expected receiver reference completion after '.' trigger, got: %s", resp)
	}
}

func TestCompletionTopLevelDotPrefixBetweenBlocksKeepsLokiSuggestions(t *testing.T) {
	ep := newEndpoint(t)
	uri := "file:///top-level-dot-between-blocks.alloy"

	text := strings.Join([]string{
		"logging {",
		"  level = \"info\"",
		"}",
		"",
		"loki.",
		"",
		"prometheus.scrape \"main\" {",
		"  targets = [{\"__address__\" = \"localhost:9090\"}]",
		"  forward_to = [prometheus.remote_write.default.receiver]",
		"}",
	}, "\n")
	didOpenDoc(t, ep, uri, text, 1)

	line := 4
	char := len("loki.")
	request := fmt.Sprintf(
		`{"jsonrpc":"2.0","id":2,"method":"textDocument/completion","params":{"textDocument":{"uri":%s},"position":{"line":%d,"character":%d},"context":{"triggerKind":2,"triggerCharacter":"."}}}`,
		quoteJSON(uri),
		line,
		char,
	)

	resp, err := ep.HandleMessage(request)
	if err != nil {
		t.Fatalf("completion failed: %v", err)
	}

	var decoded completionResponse
	if err := json.Unmarshal([]byte(resp), &decoded); err != nil {
		t.Fatalf("invalid completion response JSON: %v", err)
	}

	items := decoded.Items()
	if len(items) == 0 {
		t.Fatalf("expected non-empty completion list after top-level '.' trigger between blocks, got: %s", resp)
	}

	foundLokiComponent := false
	for _, item := range items {
		if strings.HasPrefix(item.Label, "loki.") {
			foundLokiComponent = true
			break
		}
	}
	if !foundLokiComponent {
		t.Fatalf("expected loki.* component suggestions after top-level '.' trigger between blocks, got: %s", resp)
	}
}

func TestCompletionDotTriggerInsideLokiProcessKeepsStageSuggestions(t *testing.T) {
	ep := newEndpoint(t)
	uri := "file:///nested-dot-trigger-stage-match.alloy"

	text := strings.Join([]string{
		"loki.process \"main\" {",
		"  stage.",
		"",
		"  stage.json {",
		"    expressions = { msg = \"message\" }",
		"  }",
		"}",
	}, "\n")
	didOpenDoc(t, ep, uri, text, 1)

	line := 1
	char := len("  stage.")
	request := fmt.Sprintf(
		`{"jsonrpc":"2.0","id":2,"method":"textDocument/completion","params":{"textDocument":{"uri":%s},"position":{"line":%d,"character":%d},"context":{"triggerKind":2,"triggerCharacter":"."}}}`,
		quoteJSON(uri),
		line,
		char,
	)

	resp, err := ep.HandleMessage(request)
	if err != nil {
		t.Fatalf("completion failed: %v", err)
	}

	var decoded completionResponse
	if err := json.Unmarshal([]byte(resp), &decoded); err != nil {
		t.Fatalf("invalid completion response JSON: %v", err)
	}

	items := decoded.Items()
	if len(items) == 0 {
		t.Fatalf("expected non-empty completion list for nested 'stage.' prefix, got: %s", resp)
	}

	foundStageMatch := false
	for _, item := range items {
		if item.Label == "stage.match" {
			foundStageMatch = true
			break
		}
	}
	if !foundStageMatch {
		t.Fatalf("expected stage.match suggestion after nested '.' trigger, got: %s", resp)
	}
}

func TestCompletionNewlineTriggerAfterClosingBraceReturnsNoSuggestions(t *testing.T) {
	ep := newEndpoint(t)
	uri := "file:///newline-after-closing-brace-no-autocomplete.alloy"

	text := strings.Join([]string{
		"logging {",
		"  level = \"info\"",
		"}",
		"",
	}, "\n")
	didOpenDoc(t, ep, uri, text, 1)

	line := 3
	char := 0
	request := fmt.Sprintf(
		`{"jsonrpc":"2.0","id":2,"method":"textDocument/completion","params":{"textDocument":{"uri":%s},"position":{"line":%d,"character":%d},"context":{"triggerKind":2,"triggerCharacter":"\n"}}}`,
		quoteJSON(uri),
		line,
		char,
	)

	resp, err := ep.HandleMessage(request)
	if err != nil {
		t.Fatalf("completion failed: %v", err)
	}

	var decoded completionResponse
	if err := json.Unmarshal([]byte(resp), &decoded); err != nil {
		t.Fatalf("invalid completion response JSON: %v", err)
	}

	if got := len(decoded.Items()); got != 0 {
		t.Fatalf("expected no completion suggestions after newline right after '}', got %d items: %s", got, resp)
	}
}

func TestCompletionReferencesExcludeSelfAndMutualCycleTargets(t *testing.T) {
	ep := newEndpoint(t)
	uri := "file:///reference-cycle-filter.alloy"

	text := "loki.process \"a\" {\n  forward_to = [loki.process.b.receiver]\n}\n\nloki.process \"b\" {\n  forward_to = [loki.process.\n}\n\nloki.process \"c\" {\n  forward_to = []\n}\n"
	didOpenDoc(t, ep, uri, text, 1)

	line := 5
	char := len("  forward_to = [loki.process.")
	request := fmt.Sprintf(
		`{"jsonrpc":"2.0","id":2,"method":"textDocument/completion","params":{"textDocument":{"uri":%s},"position":{"line":%d,"character":%d},"context":{"triggerKind":2,"triggerCharacter":"."}}}`,
		quoteJSON(uri),
		line,
		char,
	)

	resp, err := ep.HandleMessage(request)
	if err != nil {
		t.Fatalf("completion failed: %v", err)
	}

	var decoded completionResponse
	if err := json.Unmarshal([]byte(resp), &decoded); err != nil {
		t.Fatalf("invalid completion response JSON: %v", err)
	}

	items := decoded.Items()
	if len(items) == 0 {
		t.Fatalf("expected non-empty completion list, got: %s", resp)
	}

	labels := map[string]bool{}
	for _, item := range items {
		labels[item.Label] = true
	}

	if labels["loki.process.b.receiver"] {
		t.Fatalf("did not expect self reference completion candidate, got: %s", resp)
	}
	if labels["loki.process.a.receiver"] {
		t.Fatalf("did not expect mutual-cycle completion candidate, got: %s", resp)
	}
	if !labels["loki.process.c.receiver"] {
		t.Fatalf("expected non-cyclic candidate to remain available, got: %s", resp)
	}
}

func TestCompletionSuggestsCustomMapKeysForPathTargetsInsideListMap(t *testing.T) {
	ep := newEndpoint(t)
	uri := "file:///path-targets-map-completion.alloy"

	text := "local.file_match \"logs\" {\n  path_targets = [\n    {\n      \n    },\n  ]\n}\n"
	didOpenDoc(t, ep, uri, text, 1)

	items, raw := completionItemsAt(t, ep, uri, 3, 6)

	var mapEntryItem *completionItem
	var pathItem *completionItem
	var excludeItem *completionItem
	for i := range items {
		switch items[i].Label {
		case "\"key\" = value":
			mapEntryItem = &items[i]
		case "__path__":
			pathItem = &items[i]
		case "__path_exclude__":
			excludeItem = &items[i]
		}
	}

	if mapEntryItem == nil {
		t.Fatalf("expected generic map entry completion, got: %s", raw)
	}
	if !strings.HasSuffix(strings.TrimSpace(mapEntryItem.InsertText), ",") {
		t.Fatalf("expected multiline map entry snippet to end with a comma, got insertText=%q", mapEntryItem.InsertText)
	}

	if pathItem == nil {
		t.Fatalf("expected __path__ custom map key completion, got: %s", raw)
	}
	if !strings.Contains(strings.ToLower(pathItem.Detail), "required") {
		t.Fatalf("expected __path__ to be marked as required, got detail=%q", pathItem.Detail)
	}
	if !strings.Contains(pathItem.InsertText, "/var/**/*.log") {
		t.Fatalf("expected __path__ completion snippet default value, got insertText=%q", pathItem.InsertText)
	}
	if !strings.HasSuffix(strings.TrimSpace(pathItem.InsertText), ",") {
		t.Fatalf("expected multiline __path__ snippet to end with a comma, got insertText=%q", pathItem.InsertText)
	}
	if !strings.Contains(strings.ToLower(completionDocumentationText(*pathItem)), "glob") {
		t.Fatalf("expected __path__ completion documentation to mention glob pattern, got: %#v", pathItem.Documentation)
	}

	if excludeItem == nil {
		t.Fatalf("expected __path_exclude__ custom map key completion, got: %s", raw)
	}
	if !strings.Contains(excludeItem.InsertText, "/var/excluded/*.log") {
		t.Fatalf("expected __path_exclude__ completion snippet default value, got insertText=%q", excludeItem.InsertText)
	}
	if !strings.HasSuffix(strings.TrimSpace(excludeItem.InsertText), ",") {
		t.Fatalf("expected multiline __path_exclude__ snippet to end with a comma, got insertText=%q", excludeItem.InsertText)
	}
}

func TestCompletionSkipsAlreadyPresentCustomMapKey(t *testing.T) {
	ep := newEndpoint(t)
	uri := "file:///path-targets-map-duplicate-key.alloy"

	text := "local.file_match \"logs\" {\n  path_targets = [\n    {\n      \"__path__\" = \"/tmp/*.log\",\n      \n    },\n  ]\n}\n"
	didOpenDoc(t, ep, uri, text, 1)

	items, raw := completionItemsAt(t, ep, uri, 4, 6)
	labels := map[string]bool{}
	for _, item := range items {
		labels[item.Label] = true
	}

	if labels["__path__"] {
		t.Fatalf("did not expect duplicate __path__ map key completion, got: %s", raw)
	}
	if !labels["__path_exclude__"] {
		t.Fatalf("expected __path_exclude__ map key completion to remain available, got: %s", raw)
	}
}

func TestCompletionSkipsCustomMapKeyWhenCursorOnExistingKey(t *testing.T) {
	ep := newEndpoint(t)
	uri := "file:///path-targets-map-key-under-cursor.alloy"

	text := "local.file_match \"logs\" {\n  path_targets = [\n    {\n      \"__path__\" = \"/tmp/*.log\",\n    },\n  ]\n}\n"
	didOpenDoc(t, ep, uri, text, 1)

	items, raw := completionItemsAt(t, ep, uri, 3, len("      \"__path__\""))
	labels := map[string]bool{}
	for _, item := range items {
		labels[item.Label] = true
	}

	if labels["__path__"] {
		t.Fatalf("did not expect duplicate __path__ map key completion when cursor is on key line, got: %s", raw)
	}
	if !labels["__path_exclude__"] {
		t.Fatalf("expected __path_exclude__ map key completion to remain available, got: %s", raw)
	}
}

func TestCompletionSkipsCustomMapKeyAlreadyPresentAfterCursor(t *testing.T) {
	ep := newEndpoint(t)
	uri := "file:///path-targets-map-key-after-cursor.alloy"

	text := "local.file_match \"application_logs\" {\n  path_targets = [\n    {\n      // Autocomplete propose: \"__path__\" = \"/var/**/*.log\",\n      \n      \"__path__\" = \"/var/log/service-a/*.log\",\n      \"app\"      = collector_a,\n    },\n  ]\n}\n"
	didOpenDoc(t, ep, uri, text, 1)

	items, raw := completionItemsAt(t, ep, uri, 4, 6)
	labels := map[string]bool{}
	for _, item := range items {
		labels[item.Label] = true
	}

	if labels["__path__"] {
		t.Fatalf("did not expect __path__ map key completion when key already exists after cursor, got: %s", raw)
	}
	if !labels["__path_exclude__"] {
		t.Fatalf("expected __path_exclude__ map key completion to remain available, got: %s", raw)
	}
}

func TestCompletionSuggestsReferencesForStringLikeMapValuesInsideListMap(t *testing.T) {
	ep := newEndpoint(t)
	uri := "file:///path-targets-map-value-reference-completion.alloy"

	text := "local.file \"host_hostname\" {\n  filename = \"/run/host/hostname\"\n}\n\nlocal.file_match \"pandora_kapp_logs\" {\n  path_targets = [\n    {\n      \"__path__\" = \"/var/log/pandora/pandora_server.log\",\n      \"hostname\" = \n    },\n  ]\n}\n"
	didOpenDoc(t, ep, uri, text, 1)

	items, raw := completionItemsAt(t, ep, uri, 8, len("      \"hostname\" = "))

	foundRef := false
	for _, item := range items {
		if item.Label == "local.file.host_hostname.content" {
			foundRef = true
			break
		}
	}

	if !foundRef {
		t.Fatalf("expected reference completion for string-like map value, got: %s", raw)
	}
}

func TestCompletionSuggestsReferencesForTypedStringLikeMapValuesInsideListMap(t *testing.T) {
	ep := newEndpoint(t)
	uri := "file:///path-targets-map-value-typed-reference-completion.alloy"

	text := "local.file \"host_hostname\" {\n  filename = \"/run/host/hostname\"\n}\n\nlocal.file_match \"pandora_kapp_logs\" {\n  path_targets = [\n    {\n      \"__path__\" = \"/var/log/pandora/pandora_server.log\",\n      \"hostname\" = l\n    },\n  ]\n}\n"
	didOpenDoc(t, ep, uri, text, 1)

	items, raw := completionItemsAt(t, ep, uri, 8, len("      \"hostname\" = l"))

	foundRef := false
	for _, item := range items {
		if item.Label == "local.file.host_hostname.content" {
			foundRef = true
			break
		}
		if item.Label == `"key" = value` {
			t.Fatalf("did not expect generic map-entry snippet after typing a key prefix, got: %s", raw)
		}
	}

	if !foundRef {
		t.Fatalf("expected reference completion for typed string-like map value, got: %s", raw)
	}
}

func TestCompletionQuotedMapValueReplacesQuotesForReferenceAndFunction(t *testing.T) {
	ep := newEndpoint(t)
	uri := "file:///path-targets-map-value-quoted-replacement.alloy"

	text := "local.file \"host_hostname\" {\n  filename = \"/run/host/hostname\"\n}\n\nlocal.file_match \"pandora_kapp_logs\" {\n  path_targets = [\n    {\n      \"__path__\" = \"/var/log/pandora/pandora_server.log\",\n      \"hostname\" = \"\",\n    },\n  ]\n}\n"
	didOpenDoc(t, ep, uri, text, 1)

	cursorChar := len("      \"hostname\" = \"")
	items, raw := completionItemsAt(t, ep, uri, 8, cursorChar)

	refLabel := "local.file.host_hostname.content"
	var refItem *completionItem
	var functionItem *completionItem
	for i := range items {
		if items[i].Label == refLabel {
			refItem = &items[i]
		}
		if items[i].Label == "string.trim" {
			functionItem = &items[i]
		}
	}

	if refItem == nil {
		t.Fatalf("expected reference completion item, got: %s", raw)
	}
	if refItem.TextEdit == nil {
		t.Fatalf("expected reference completion to use textEdit for quoted map value replacement, got: %+v", refItem)
	}
	if refItem.TextEdit.NewText != refLabel {
		t.Fatalf("expected reference textEdit newText=%q, got=%q", refLabel, refItem.TextEdit.NewText)
	}
	if refItem.TextEdit.Range.Start.Line != 8 || refItem.TextEdit.Range.End.Line != 8 {
		t.Fatalf("expected single-line textEdit on line 8, got range=%+v", refItem.TextEdit.Range)
	}
	if refItem.TextEdit.Range.Start.Character != len("      \"hostname\" = ") {
		t.Fatalf("expected textEdit start at opening quote char, got range=%+v", refItem.TextEdit.Range)
	}
	if refItem.TextEdit.Range.End.Character != len("      \"hostname\" = \"\"") {
		t.Fatalf("expected textEdit end at closing quote char + 1, got range=%+v", refItem.TextEdit.Range)
	}

	if functionItem == nil {
		t.Fatalf("expected function completion item in quoted map value context, got: %s", raw)
	}
	if functionItem.TextEdit == nil {
		t.Fatalf("expected function completion to use textEdit for quoted map value replacement, got: %+v", functionItem)
	}
	if !strings.Contains(functionItem.TextEdit.NewText, "string.trim(") {
		t.Fatalf("expected function textEdit to insert function snippet, got newText=%q", functionItem.TextEdit.NewText)
	}
}

func TestCompletionQuotedStringValueReplacesQuotesForReferenceAndFunctionOutsideMap(t *testing.T) {
	ep := newEndpoint(t)
	uri := "file:///quoted-string-value-replacement.alloy"

	text := "local.file \"cfg\" {\n  filename = \"/tmp/config.env\"\n}\n\nremote.http \"example\" {\n  url = \"https://example.com/config\"\n  client {\n    bearer_token = \"\"\n  }\n}\n"
	didOpenDoc(t, ep, uri, text, 1)

	cursorChar := len("    bearer_token = \"")
	items, raw := completionItemsAt(t, ep, uri, 7, cursorChar)

	refLabel := "local.file.cfg.content"
	var refItem *completionItem
	var fnItem *completionItem
	for i := range items {
		if items[i].Label == refLabel {
			refItem = &items[i]
		}
		if items[i].Label == "string.trim" {
			fnItem = &items[i]
		}
	}

	if refItem == nil {
		t.Fatalf("expected string reference completion item between quotes, got: %s", raw)
	}
	if refItem.TextEdit == nil {
		t.Fatalf("expected reference completion to use textEdit between quotes, got: %+v", refItem)
	}
	if refItem.TextEdit.NewText != refLabel {
		t.Fatalf("expected reference textEdit newText=%q, got=%q", refLabel, refItem.TextEdit.NewText)
	}
	if refItem.TextEdit.Range.Start.Character != len("    bearer_token = ") || refItem.TextEdit.Range.End.Character != len("    bearer_token = \"\"") {
		t.Fatalf("expected textEdit to replace only enclosing quotes, got range=%+v", refItem.TextEdit.Range)
	}

	if fnItem == nil {
		t.Fatalf("expected function completion item between quotes, got: %s", raw)
	}
	if fnItem.TextEdit == nil {
		t.Fatalf("expected function completion to use textEdit between quotes, got: %+v", fnItem)
	}
	if !strings.Contains(fnItem.TextEdit.NewText, "string.trim(") {
		t.Fatalf("expected function textEdit to insert function snippet, got newText=%q", fnItem.TextEdit.NewText)
	}
}

func TestCompletionSuggestsReferenceBetweenQuotesInGenericMapSnippetValue(t *testing.T) {
	ep := newEndpoint(t)
	uri := "file:///generic-map-snippet-quoted-value.alloy"

	text := "local.file \"host_hostname\" {\n  filename = \"/run/host/hostname\"\n}\n\nlocal.file_match \"pandora_kapp_logs\" {\n  path_targets = [\n    {\n      \"hostname\" = \"\",\n    },\n  ]\n}\n"
	didOpenDoc(t, ep, uri, text, 1)

	cursorChar := len("      \"hostname\" = \"")
	items, raw := completionItemsAt(t, ep, uri, 7, cursorChar)

	foundRef := false
	for _, item := range items {
		if item.Label == "local.file.host_hostname.content" {
			foundRef = true
			if item.TextEdit == nil {
				t.Fatalf("expected textEdit when selecting reference between quotes, got item=%+v raw=%s", item, raw)
			}
			break
		}
	}

	if !foundRef {
		t.Fatalf("expected reference proposal between quoted snippet value, got: %s", raw)
	}
}
