package parser

// AnalysisStage captures diagnostics produced by one semantic stage.
type AnalysisStage struct {
	Name        string
	Diagnostics []Diagnostic
}

// Analysis is the staged parser output used by LSP layers.
type Analysis struct {
	File                *File
	Stages              []AnalysisStage
	SemanticDiagnostics []Diagnostic
	Diagnostics         []Diagnostic
	// Schema is the schema used by the semantic stages, including custom components.
	Schema SemanticSchema
	// Recovered is File parsed again without the lines in error, to keep blocks known while typing.
	Recovered *File
	// Modules lists declares and imports visible from the analyzed file.
	Modules *ModuleContext
}

// Analyze runs the complete parser pipeline:
//  1. alloy parser
//  2. custom structure checks
//  3. type resolution
//  4. reference resolution
func Analyze(filename, content string, schema SemanticSchema) *Analysis {
	return AnalyzeWithResolver(filename, content, schema, nil)
}

// AnalyzeWithResolver is Analyze with imported modules loaded through resolver.
// Local declares are always known; a nil resolver leaves imports unresolved (lenient).
func AnalyzeWithResolver(filename, content string, schema SemanticSchema, resolver ModuleResolver) *Analysis {
	file := Parse(filename, content)
	analysis := &Analysis{File: file}

	if file == nil {
		return analysis
	}

	if schema != nil {
		analysis.Recovered = parseIgnoringErrorLines(file, filename, content)
		analysis.Modules = BuildModuleContext(analysis.Recovered, filename, content, resolver)
		schema = NewModuleSchema(schema, analysis.Modules)
		analysis.Schema = schema
	}

	analysis.addStage("alloy-parse", file.Diagnostics)

	if schema != nil {
		structure := structureDiagnostics(file, schema)
		types := typeResolutionDiagnostics(file, content, schema)
		references := referenceResolutionDiagnostics(file, content, schema)

		analysis.addStage("custom-parse", structure)
		analysis.addStage("type-resolution", types)
		analysis.addStage("reference-resolution", references)

		analysis.SemanticDiagnostics = append(analysis.SemanticDiagnostics, structure...)
		analysis.SemanticDiagnostics = append(analysis.SemanticDiagnostics, types...)
		analysis.SemanticDiagnostics = append(analysis.SemanticDiagnostics, references...)
	}

	analysis.Diagnostics = append(analysis.Diagnostics, file.Diagnostics...)
	analysis.Diagnostics = append(analysis.Diagnostics, analysis.SemanticDiagnostics...)
	return analysis
}

func (a *Analysis) addStage(name string, diags []Diagnostic) {
	if a == nil {
		return
	}
	stageCopy := make([]Diagnostic, len(diags))
	copy(stageCopy, diags)
	a.Stages = append(a.Stages, AnalysisStage{Name: name, Diagnostics: stageCopy})
}
