package registry

import types "github.com/jul-m/lsp-grafana-alloy/src/internal/types"

// CustomBuiltinConstants lists identifiers that exist at runtime but are absent from the stdlib docs.
var CustomBuiltinConstants = []types.BuiltinConstant{
	{
		Name:     "module_path",
		Detail:   "Directory of the file that contains the expression.",
		Doc:      "`module_path` is the directory of the Alloy file being evaluated. It is typically combined with `file.path_join` to locate a module relative to the importing file.",
		DocURL:   "https://grafana.com/docs/alloy/latest/reference/config-blocks/import.file/",
		TypeName: "string",
	},
}
