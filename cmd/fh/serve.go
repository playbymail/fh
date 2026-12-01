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
	"github.com/playbymail/fh/internal/data/store"
	"github.com/playbymail/fh/internal/web"
)

// newServeCmd returns the "serve" command, which serves the web front end
// (#62) until interrupted.
func newServeCmd(parent *ff.FlagSet) *ff.Command {
	fs := ff.NewFlagSet("serve").SetParent(parent)
	addr := fs.StringLong("addr", "localhost:8080", "Address to listen on")
	db := fs.StringLong("db", "", "Path to the server's database, made by fh create database; or :memory: (or :memory:NAME) for one that is gone when the server stops")

	return &ff.Command{
		Name:      "serve",
		Usage:     "fh serve --db PATH|:memory: [--addr HOST:PORT]",
		LongHelp:  "Serves the web front end. A database file must already exist (fh create database); serve never creates one. Pending schema migrations are applied when it opens.",
		ShortHelp: "Serve the web front end",
		Flags:     fs,
		Exec: func(ctx context.Context, args []string) error {
			if err := requireFlags(fs, "db"); err != nil {
				return err
			}
			st, err := store.OpenServerStore(*db)
			if err != nil {
				return err
			}
			defer st.Close()
			if st.InMemory() {
				fmt.Println("fh: the database is in memory; everything in it is lost when the server stops")
			}
			h, err := web.New(st)
			if err != nil {
				return err
			}
			return serveHTTP(ctx, *addr, "web front end", h)
		},
	}
}

// serveHTTP serves h on addr until ctx is done or the process gets SIGINT or
// SIGTERM, then shuts the server down.
func serveHTTP(ctx context.Context, addr, what string, h http.Handler) error {
	ctx, stop := signal.NotifyContext(ctx, syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	srv := &http.Server{
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()

	fmt.Printf("serving %s on http://%s/ (Ctrl-C to stop)\n", what, ln.Addr())
	if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
