package main

import (
	"regexp"
	"strings"
)

// Alloy's Go types decide which arguments and blocks exist; the documentation only describes them.

func applyComponentSchemas(components map[string]generatedComponent, schemas map[string]blockSchema) {
	for name, schema := range schemas {
		component, documented := components[name]
		if !documented {
			component = generatedComponent{Name: name, Detail: name, Doc: "This component is not in the Alloy documentation."}
		}
		component.Scopes = mergeScopes(component.Scopes, schema.Scopes)
		if schema.Exports != nil {
			component.Exports = mergeFields(schema.Exports, func(field string) generatedAttr { return component.Exports[field] })
		}
		components[name] = component
	}
}

func applyConfigBlockSchemas(blocks map[string]generatedComponent, schemas map[string]blockSchema) {
	for name, block := range blocks {
		if schema, ok := schemas[name]; ok {
			block.Scopes = mergeScopes(block.Scopes, schema.Scopes)
			blocks[name] = block
		}
	}
}

func mergeScopes(documented map[string]map[string]generatedAttr, schema map[string]map[string]schemaField) map[string]map[string]generatedAttr {
	merged := make(map[string]map[string]generatedAttr, len(schema))
	for scope, fields := range schema {
		merged[scope] = mergeFields(fields, func(field string) generatedAttr {
			// Blocks used in several places are often documented once, under their own name.
			for path := scope; ; {
				if attr, ok := documented[path][field]; ok {
					return attr
				}
				_, inner, nested := strings.Cut(path, "/")
				if !nested {
					if fields[field].Block {
						return documented[""][field] // recursive blocks, such as those of stage.match
					}
					return generatedAttr{}
				}
				path = inner
			}
		})
	}
	return merged
}

func mergeFields(fields map[string]schemaField, documentation func(field string) generatedAttr) map[string]generatedAttr {
	merged := make(map[string]generatedAttr, len(fields))
	for name, field := range fields {
		attr := documentation(name)
		attr.IsBlock = field.Block
		attr.Repeatable = field.Repeatable
		attr.AllowsLabel = field.Label
		attr.Required = field.Required
		if field.Block {
			attr.Type, attr.EnumValues, attr.RequiresRef = "", nil, false
		} else if !documentedTypeMatches(attr.Type, field.Type) {
			attr.Type = ""
			if field.Type != "" {
				attr.Type = "`" + strings.ReplaceAll(field.Type, "object", "any") + "`"
			}
		}
		merged[name] = attr
	}
	return merged
}

var numericTypes = regexp.MustCompile(`\b(u?int(8|16|32|64)?|integer|float(32|64)?|double)\b`)

// documentedTypeMatches reports whether a documented type can be kept: it is often more precise than the
// Go type, for example `int` instead of number or `list(LogsReceiver)` instead of list(object).
func documentedTypeMatches(documented, schema string) bool {
	if schema == "" {
		return documented != ""
	}
	documented = strings.ToLower(strings.ReplaceAll(strings.Trim(documented, "`"), " ", ""))
	documented = strings.ReplaceAll(numericTypes.ReplaceAllString(documented, "number"), "boolean", "bool")
	if container, _, ok := strings.Cut(schema, "(object)"); ok {
		return strings.HasPrefix(documented, container+"(")
	}
	return documented == schema || (schema == "string|secret" && documented == "secret|string")
}
