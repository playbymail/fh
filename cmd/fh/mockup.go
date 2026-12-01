package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os/signal"
	"syscall"
	"time"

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
			ctx, stop := signal.NotifyContext(ctx, syscall.SIGINT, syscall.SIGTERM)
			defer stop()

			ln, err := net.Listen("tcp", *addr)
			if err != nil {
				return err
			}
			srv := &http.Server{
				Handler:           http.FileServerFS(mockups.FS),
				ReadHeaderTimeout: 10 * time.Second,
			}
			go func() {
				<-ctx.Done()
				shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				_ = srv.Shutdown(shutdownCtx)
			}()

			fmt.Printf("serving mockups on http://%s/ (Ctrl-C to stop)\n", ln.Addr())
			if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
				return err
			}
			return nil
		},
	}
}
