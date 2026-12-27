package registry

import types "github.com/jul-m/lsp-grafana-alloy/src/internal/types"

// CustomComponentAttrs keeps manual overrides for metadata that is missing or
// incomplete in upstream docs. It is merged with generated attrs at runtime.
var CustomComponentAttrs = map[string]map[string]map[string]types.AttrInfo{
	"logging": {
		"": {
			"level":    {Doc: "Log level", EnumValues: []string{"\"error\"", "\"warn\"", "\"info\"", "\"debug\""}},
			"format":   {Doc: "Log format", EnumValues: []string{"\"logfmt\"", "\"json\""}},
			"write_to": {Doc: "Forward logs to loki.* components"},
		},
	},
	"tracing": {
		"": {
			"sampling_fraction": {Doc: "Fraction of traces to sample (0.0-1.0)"},
			"write_to":          {Doc: "Forward traces to otelcol.* components"},
		},
	},
	"loki.process": {
		"stage.truncate": {
			"rule": {Doc: "Defines a truncation rule.", DocURL: "https://grafana.com/docs/alloy/latest/reference/components/loki/loki.process/#rule", IsBlock: true, Repeatable: true, Required: true},
		},
		"stage.truncate/rule": {
			"limit":       {Doc: "Maximum length before truncating.", TypeName: "`string`", DefaultVal: "`\"\"`", Required: true},
			"source_type": {Doc: "Source location of the data to truncate.", TypeName: "`string`", DefaultVal: "`\"line\"`", EnumValues: []string{"\"line\"", "\"label\"", "\"structured_metadata\"", "\"extracted\""}},
			"sources":     {Doc: "Sources of the data to truncate. If empty, will truncate all.", TypeName: "`list(string)`"},
			"suffix":      {Doc: "Suffix to append to truncated values.", TypeName: "`string`"},
		},
	},
	"loki.relabel": {
		"": {
			"rule": {Doc: "Relabeling rules to apply to received log entries.", IsBlock: true, Repeatable: true},
		},
		"rule": {
			"action":        {Doc: "The relabeling action to perform.", TypeName: "`string`", DefaultVal: "`replace`"},
			"modulus":       {Doc: "A positive integer used to calculate the modulus of the hashed source label values.", TypeName: "`uint`"},
			"regex":         {Doc: "A valid RE2 expression used for matching.", TypeName: "`string`", DefaultVal: "`(.*)`"},
			"replacement":   {Doc: "Replacement value used when regex matches.", TypeName: "`string`", DefaultVal: "`$1`"},
			"separator":     {Doc: "Separator used to concatenate source label values.", TypeName: "`string`", DefaultVal: "`;`"},
			"source_labels": {Doc: "Labels whose values are selected and concatenated before matching.", TypeName: "`list(string)`"},
			"target_label":  {Doc: "Destination label for the resulting value.", TypeName: "`string`"},
		},
	},
	"declare": {
		"": {
			"argument": {Doc: "Module argument block", IsBlock: true},
			"export":   {Doc: "Module export block", IsBlock: true},
		},
	},
	"argument": {
		"": {
			"optional": {Doc: "Whether the argument is optional", EnumValues: []string{"true", "false"}},
			"default":  {Doc: "Default value when argument is not supplied"},
			"comment":  {Doc: "Documentation comment"},
		},
	},
	"export": {
		"": {
			"value": {Doc: "Value to export"},
		},
	},
}

// CustomMapArgumentKeys declares component+argument scoped map key presets used
// by completion and semantic validation.
var CustomMapArgumentKeys = map[string]map[string][]types.MapArgumentKeyInfo{
	"local.file_match": {
		"path_targets": {
			{
				Key:          "__path__",
				DefaultValue: "\"/var/**/*.log\"",
				Description:  "Glob pattern selecting files to tail.",
				Required:     true,
			},
			{
				Key:          "__path_exclude__",
				DefaultValue: "\"/var/excluded/*.log\"",
				Description:  "Glob pattern excluding files from __path__.",
			},
		},
	},
}

// CustomRemovedAttrs lists attributes wrongly attributed to a scope by the docs generator
// (nested `####` sections folded into their parent). They are dropped after merging.
var CustomRemovedAttrs = map[string]map[string][]string{
	"loki.process": {
		"stage.truncate": {"limit", "source_type", "sources", "suffix"},
	},
}
