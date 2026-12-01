package main

import (
	"context"
	"net/http"

	"github.com/peterbourgon/ff/v4"
	"github.com/playbymail/fh/docs/mockups"
)

// newMockupCmd returns the "mockup" command, which serves the web front-end
// prototype in docs/mockups until interrupted.
func newMockupCmd(parent *ff.FlagSet) *ff.Command {
	fs := ff.NewFlagSet("mockup").SetParent(parent)
	addr := fs.StringLong("addr", "localhost:8080", "Address to listen on")

	return &ff.Command{
		Name:      "mockup",
		Usage:     "fh mockup [--addr HOST:PORT]",
		ShortHelp: "Serve the web front-end mockups",
		Flags:     fs,
		Exec: func(ctx context.Context, args []string) error {
			return serveHTTP(ctx, *addr, "mockups", http.FileServerFS(mockups.FS))
		},
	}
}
