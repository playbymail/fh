// Package main implements the Far Horizons CLI.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/maloquacious/dotenv"
	"github.com/peterbourgon/ff/v4"
	"github.com/peterbourgon/ff/v4/ffhelp"
	"github.com/playbymail/fh/internal/cerrs"
	"github.com/playbymail/fh/internal/data/store"
)

func main() {
	rootFlags := ff.NewFlagSet("fh")

	rootCmd := &ff.Command{
		Name:        "fh",
		Usage:       "fh <subcommand> [flags]",
		ShortHelp:   "Far Horizons CLI",
		LongHelp:    "Far Horizons is a play-by-mail game engine rewritten in Go.",
		Flags:       rootFlags,
		Subcommands: buildSubcommands(rootFlags),
	}

	if err := run(context.Background(), rootCmd, os.Args[1:]); err != nil {
		if errors.Is(err, ff.ErrHelp) || errors.Is(err, ff.ErrNoExec) {
			fmt.Fprintf(os.Stderr, "%s\n", ffhelp.Command(rootCmd))
			os.Exit(0)
		}
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

// run loads the .env files for the environment FH_ENV names (development when
// it is unset), then parses args and runs the command. Every flag can also be
// set from an environment variable named for it with the FH prefix, such as
// FH_PATH for --path or FH_STORE_TYPE for --store-type; a flag on the command
// line wins over the environment, and the process environment wins over the
// .env files.
func run(ctx context.Context, cmd *ff.Command, args []string) error {
	env := os.Getenv("FH_ENV")
	if env == "" {
		env = "development"
	}
	if err := dotenv.Load(env); err != nil && !errors.Is(err, dotenv.ErrClosedDirectory) {
		return fmt.Errorf("FH_ENV %s: %w", env, err)
	}
	return cmd.ParseAndRun(ctx, args, ff.WithEnvVarPrefix("FH"))
}

// requireFlags returns an error if any of the named flags were not set.
func requireFlags(fs *ff.FlagSet, names ...string) error {
	for _, name := range names {
		f, ok := fs.GetFlag(name)
		if !ok || !f.IsSet() {
			return fmt.Errorf("--%s is required", name)
		}
	}
	return nil
}

// buildSubcommands assembles the full command tree under the root flag set.
func buildSubcommands(rootFlags *ff.FlagSet) []*ff.Command {
	return []*ff.Command{
		newCreateCmd(rootFlags),
		newExportCmd(rootFlags),
		newImportCmd(rootFlags),
		newInspectCmd(rootFlags),
		newListCmd(rootFlags),
		newMockupCmd(rootFlags),
		newReplayCmd(rootFlags),
		newRunCmd(rootFlags),
		newScanCmd(rootFlags),
		newServeCmd(rootFlags),
		newScanNearCmd(rootFlags),
		newShowCmd(rootFlags),
		newStatsCmd(rootFlags),
		newTurnCmd(rootFlags),
		newUpdateCmd(rootFlags),
		newVersionCmd(rootFlags),
	}
}

// newCreateCmd builds the "create" command and its subcommands.
func newCreateCmd(rootFlags *ff.FlagSet) *ff.Command {
	createFlags := ff.NewFlagSet("create").SetParent(rootFlags)

	return &ff.Command{
		Name:      "create",
		Usage:     "fh create <subcommand>",
		ShortHelp: "Create new game elements",
		Flags:     createFlags,
		Subcommands: []*ff.Command{
			newCreateAccountCmd(createFlags),
			newCreateDatabaseCmd(createFlags),
			newCreateGameCmd(createFlags),
			newCreateGalaxyCmd(createFlags),
			newCreateTemplatesCmd(createFlags),
			newCreateLocationsCmd(createFlags),
			newCreateOrdersCmd(createFlags),
			newCreateReportsCmd(createFlags),
			newCreateSpeciesCmd(createFlags),
		},
	}
}

// newExportCmd builds the "export" command and its subcommands.
func newExportCmd(rootFlags *ff.FlagSet) *ff.Command {
	exportFlags := ff.NewFlagSet("export").SetParent(rootFlags)

	snapshotFlags := ff.NewFlagSet("snapshot").SetParent(exportFlags)
	path := snapshotFlags.StringLong("path", "", "Path to the game directory")
	_ = snapshotFlags.IntLong("turn", 0, "Turn number")
	_ = snapshotFlags.StringLong("output", "", "Output directory for JSON files")
	snapshotCmd := &ff.Command{
		Name:      "snapshot",
		Usage:     "fh export snapshot --path GAMEDIR --turn N --output DIR",
		ShortHelp: "Export a game snapshot to JSON",
		Flags:     snapshotFlags,
		Exec: func(ctx context.Context, args []string) error {
			if err := requireFlags(snapshotFlags, "path", "turn", "output"); err != nil {
				return err
			}

			st, err := store.Open(ctx, *path)
			if err != nil {
				return fmt.Errorf("open store: %w", err)
			}
			defer st.Close()

			return cerrs.ErrNotImplemented
		},
	}

	return &ff.Command{
		Name:        "export",
		Usage:       "fh export <subcommand>",
		ShortHelp:   "Export game data to JSON for testing",
		Flags:       exportFlags,
		Subcommands: []*ff.Command{snapshotCmd},
	}
}
