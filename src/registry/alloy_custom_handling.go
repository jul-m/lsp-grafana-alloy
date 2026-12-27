package registry

// CustomNestedBlockScopePrefixes declares extra nested-block families that
// should be merged into a specific component scope on top of the base scope
// tree. The parser consumes these prefixes when it needs to allow additional
// blocks inside an already nested block.
var CustomNestedBlockScopePrefixes = map[string]map[string][]string{
	"loki.process": {
		"stage.match": {
			"stage.",
		},
	},
}
