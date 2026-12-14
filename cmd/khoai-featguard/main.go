package main

import (
	"context"
	"flag"
	"fmt"
	"os"

	featguardmcp "github.com/khoai-tay-lab/khoai-featguard-mcp/internal/mcp"
)

func main() {
	repoRoot := flag.String("repo-root", ".", "repository root containing .featguard/graph.json")
	flag.Parse()
	if flag.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "unexpected positional arguments")
		os.Exit(2)
	}
	server, err := featguardmcp.NewServer(*repoRoot)
	if err == nil {
		err = server.RunStdio(context.Background())
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "khoai-featguard:", err)
		os.Exit(1)
	}
}
