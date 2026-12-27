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
		fmt.Println("lsp-grafana-alloy 0.1.0")
		return
	}

	handler := lsp.NewHandler()
	server := glspServer.NewServer(handler.GlspHandler(), "lsp-grafana-alloy", false)
	handler.AttachServer(server)

	var err error
	if len(os.Args) > 1 && os.Args[1] == "--stdio" {
		err = server.RunStdio()
	} else {
		err = server.RunStdio()
	}

	if err != nil {
		fmt.Fprintf(os.Stderr, "lsp-grafana-alloy error: %v\n", err)
		os.Exit(1)
	}
}
