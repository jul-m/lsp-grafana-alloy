package parser

import "strings"

func referenceResolutionDiagnostics(file *File, text string, schema SemanticSchema) []Diagnostic {
	if file == nil || schema == nil {
		return nil
	}

	contexts := attributeContexts(file, schema)
	edges := BuildReferenceEdgeMap(file, text, schema)
	out := make([]Diagnostic, 0, len(contexts))
	for _, ctx := range contexts {
		schema := SchemaAt(schema, ctx.attr.NameRange.Start)
		rhs, rhsRange, ok := AttributeValueAndRange(text, ctx.attr)
		if !ok || strings.TrimSpace(rhs) == "" {
			continue
		}

		owner, hasOwner := EnclosingTopLevelReferenceNode(file, ctx.attr.NameRange.Start.Line, ctx.attr.NameRange.Start.Character)

		seenMissing := map[string]bool{}
		addMissingRefs := func(refs []string) {
			for _, ref := range refs {
				if seenMissing[ref] {
					continue
				}
				seenMissing[ref] = true
				if !RefExists(file.Blocks, ref, schema) {
					out = append(out, Diagnostic{Severity: 1, Message: "reference does not exist: " + ref, Range: rhsRange})
				}
			}
		}

		if ctx.info.RequiresRef {
			refs := ExtractRefs(rhs)
			if len(refs) == 0 && strings.TrimSpace(rhs) != "[]" && strings.TrimSpace(rhs) != "{}" {
				out = append(out, Diagnostic{Severity: 1, Message: "expected at least one component reference", Range: rhsRange})
			} else {
				addMissingRefs(refs)
			}
		}

		addMissingRefs(ExtractRefs(rhs))

		if hasOwner {
			seenRefIssues := map[string]bool{}
			for _, ref := range ExtractRefs(rhs) {
				target, ok := BlockReferenceNodeFromReference(ref)
				if !ok || !RefExists(file.Blocks, ref, schema) {
					continue
				}

				if target == owner {
					message := "cannot reference self: " + ref
					if !seenRefIssues[message] {
						seenRefIssues[message] = true
						out = append(out, Diagnostic{Severity: 1, Message: message, Range: rhsRange})
					}
					continue
				}

				reverse := edges[target]
				if reverse != nil && reverse[owner] {
					message := "cannot create cyclic reference between " + owner.String() + " and " + target.String()
					if !seenRefIssues[message] {
						seenRefIssues[message] = true
						out = append(out, Diagnostic{Severity: 1, Message: message, Range: rhsRange})
					}
				}
			}
		}

		out = append(out, BareIdentifierReferenceDiagnostics(rhs, rhsRange, file.Blocks)...)
	}

	return out
}
