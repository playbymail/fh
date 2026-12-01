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
	"github.com/playbymail/fh/internal/data/serverdb"
	"github.com/playbymail/fh/internal/web"
)

// newServeCmd returns the "serve" command, which serves the web front end
// (#62) until interrupted.
func newServeCmd(parent *ff.FlagSet) *ff.Command {
	fs := ff.NewFlagSet("serve").SetParent(parent)
	addr := fs.StringLong("addr", "localhost:8080", "Address to listen on")
	path := fs.StringLong("db-path", "", "Directory holding the server's database (made by fh create database)")
	memory := fs.BoolLong("memory", "Use a new in-memory database, gone when the server stops, instead of --db-path")

	return &ff.Command{
		Name:      "serve",
		Usage:     "fh serve --db-path DIR | --memory [--addr HOST:PORT]",
		LongHelp:  "Serves the web front end. With --db-path, the database " + serverdb.DatabaseName + " must already exist in DIR (fh create database); serve never creates one. Pending schema migrations are applied when it opens.",
		ShortHelp: "Serve the web front end",
		Flags:     fs,
		Exec: func(ctx context.Context, args []string) error {
			var st *serverdb.DB
			var err error
			switch {
			case *memory && *path != "":
				return errors.New("use either --db-path or --memory, not both")
			case *memory:
				st, err = serverdb.OpenMemory("")
			case *path != "":
				st, err = serverdb.Open(*path)
			default:
				return errors.New("--db-path or --memory is required")
			}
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
