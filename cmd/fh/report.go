package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/peterbourgon/ff/v4"
	"github.com/playbymail/fh/internal/engine"
)

// newImportCmd builds the "import" command: it ingests a JSON state directory
// (galaxy.json, systems.json, species.NNN.json, the per-species logs and the
// locations index, as the JSON store writes them) into an existing game's store as that game's world state. The game directory must
// already have been created with "fh create game".
func newImportCmd(rootFlags *ff.FlagSet) *ff.Command {
	importFlags := ff.NewFlagSet("import").SetParent(rootFlags)

	jsonFlags := ff.NewFlagSet("json").SetParent(importFlags)
	path := jsonFlags.StringLong("path", "", "Path to the game directory")
	dir := jsonFlags.StringLong("dir", ".", "Source directory holding galaxy.json, systems.json, species.NNN.json, sp0X.log")
	jsonCmd := &ff.Command{
		Name:      "json",
		Usage:     "fh import json --path GAMEDIR --dir SRC",
		ShortHelp: "Ingest a JSON state directory into a game's store",
		Flags:     jsonFlags,
		Exec: func(ctx context.Context, args []string) error {
			if err := requireFlags(jsonFlags, "path", "dir"); err != nil {
				return err
			}
			st, gameID, err := openGame(ctx, *path)
			if err != nil {
				return err
			}
			defer st.Close()

			eng := engine.New(st, gameID)
			if err := eng.IngestDir(ctx, *dir); err != nil {
				return fmt.Errorf("import: %w", err)
			}
			fmt.Printf("fh: import: ingested %q into game %q\n", *dir, gameID)
			return nil
		},
	}

	return &ff.Command{
		Name:        "import",
		Usage:       "fh import <subcommand>",
		ShortHelp:   "Import game data",
		Flags:       importFlags,
		Subcommands: []*ff.Command{jsonCmd},
	}
}

// newCreateReportsCmd builds "create reports": render per-species turn reports
// from a game's store as sp%02d.rpt.t%d.
func newCreateReportsCmd(createFlags *ff.FlagSet) *ff.Command {
	fs := ff.NewFlagSet("reports").SetParent(createFlags)
	path := fs.StringLong("path", "", "Path to the game directory")
	out := fs.StringLong("out", ".", "Output directory for reports")
	species := fs.IntLong("species", 0, "Species number (0 = all)")
	skipLog := fs.BoolLong("skip-log", "Omit the prepended event log of the turn")

	return &ff.Command{
		Name:      "reports",
		Usage:     "fh create reports --path GAMEDIR [--out DIR] [--species N]",
		ShortHelp: "Create turn reports from a game's store",
		Flags:     fs,
		Exec: func(ctx context.Context, args []string) error {
			if err := requireFlags(fs, "path"); err != nil {
				return err
			}
			st, gameID, err := openGame(ctx, *path)
			if err != nil {
				return err
			}
			defer st.Close()

			return writeReports(ctx, engine.New(st, gameID), *out, *species, engine.ReportOptions{SkipLog: *skipLog})
		},
	}
}

// writeReports renders the turn report of every species in eng's game, or
// only of species when it is not 0, to sp%02d.rpt.t%d files in out. It
// renders every report before it writes the first file.
func writeReports(ctx context.Context, eng *engine.Engine, out string, species int, opts engine.ReportOptions) error {
	w, err := eng.LoadWorld(ctx)
	if err != nil {
		return fmt.Errorf("load world: %w", err)
	}
	turn := w.Galaxy.TurnNumber
	type report struct {
		name string
		body []byte
	}
	var reports []report
	for _, sp := range w.Species {
		if species != 0 && sp.ID != species {
			continue
		}
		body, err := eng.RenderReport(ctx, sp.ID, opts)
		if err != nil {
			return fmt.Errorf("render sp%02d: %w", sp.ID, err)
		}
		reports = append(reports, report{filepath.Join(out, fmt.Sprintf("sp%02d.rpt.t%d", sp.ID, turn)), body})
	}
	for _, r := range reports {
		if err := os.WriteFile(r.name, r.body, 0o644); err != nil {
			return fmt.Errorf("write %s: %w", r.name, err)
		}
		fmt.Printf("fh: wrote %s\n", r.name)
	}
	return nil
}
