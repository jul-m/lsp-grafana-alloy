//go:build !js

package main

import (
	"fmt"
	"os"

	"github.com/jul-m/lsp-grafana-alloy/src/internal/lsp"
	glspServer "github.com/tliron/glsp/server"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "--version" {
		fmt.Println("lsp-grafana-alloy " + lsp.Version)
		return
	}

	// stdio is the only transport; the --stdio flag many clients pass is accepted and ignored.
	handler := lsp.NewHandler()
	server := glspServer.NewServer(handler.GlspHandler(), "lsp-grafana-alloy", false)
	handler.AttachServer(server)

	if err := server.RunStdio(); err != nil {
		fmt.Fprintf(os.Stderr, "lsp-grafana-alloy error: %v\n", err)
		os.Exit(1)
	}
}
