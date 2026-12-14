package main

import (
	"context"
	"flag"
	"fmt"
	"os"

	featguardmcp "github.com/khoai-tay-lab/khoai-featguard-mcp/internal/mcp"
	"github.com/khoai-tay-lab/khoai-featguard-mcp/internal/ui"
)

func main() {
	repoRoot := flag.String("repo-root", ".", "repository root containing .featguard/graph.json")
	uiMode := flag.Bool("ui", false, "serve the local feature graph dashboard instead of MCP stdio")
	port := flag.Int("port", 8765, "dashboard port on 127.0.0.1 (requires --ui)")
	flag.Parse()
	if flag.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "unexpected positional arguments")
		os.Exit(2)
	}
	var err error
	if *uiMode {
		var server *ui.Server
		server, err = ui.NewServer(*repoRoot)
		if err == nil {
			err = server.Run(context.Background(), *port)
		}
	} else {
		var server *featguardmcp.Server
		server, err = featguardmcp.NewServer(*repoRoot)
		if err == nil {
			err = server.RunStdio(context.Background())
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "khoai-featguard:", err)
		os.Exit(1)
	}
}
