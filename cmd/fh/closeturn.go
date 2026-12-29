package main

import (
	"context"
	"fmt"
	"os"

	"github.com/peterbourgon/ff/v4"
	"github.com/playbymail/fh/internal/engine"
)

// newCloseCmd builds the "close" command and its subcommands.
func newCloseCmd(rootFlags *ff.FlagSet) *ff.Command {
	closeFlags := ff.NewFlagSet("close").SetParent(rootFlags)
	return &ff.Command{
		Name:        "close",
		Usage:       "fh close <subcommand>",
		ShortHelp:   "Close a turn",
		Flags:       closeFlags,
		Subcommands: []*ff.Command{newCloseTurnCmd(closeFlags)},
	}
}

// newCloseTurnCmd builds "close turn": the close-the-turn step (#78). It
// writes every species' report for the turn and then empties the event logs
// and the interspecies transactions, which belong to that turn. The C engine
// left this to the gamemaster's cleanup script (bash/fhclean).
func newCloseTurnCmd(parent *ff.FlagSet) *ff.Command {
	fs := ff.NewFlagSet("turn").SetParent(parent)
	path := fs.StringLong("path", ".", "Path to the game directory")
	out := fs.StringLong("out", ".", "Output directory for reports")
	return &ff.Command{
		Name:      "turn",
		Usage:     "fh close turn [--path GAMEDIR] [--out DIR]",
		ShortHelp: "Write the turn's reports, then empty the event logs and transactions for the next turn",
		LongHelp: "Close turn writes every species' report, as 'fh create reports' does, and then " +
			"empties the species' event logs and the interspecies transactions. Run it once after " +
			"setup and once after each turn's finish phase, before the next turn's 'fh create orders'. " +
			"The emptied logs are not kept anywhere else: the reports it writes are the record of the " +
			"turn. If a report cannot be written, the game is left as it was.",
		Flags: fs,
		Exec: func(ctx context.Context, args []string) error {
			eng, closeStore, err := openEngine(ctx, *path, engine.DefaultSeed)
			if err != nil {
				return err
			}
			defer closeStore()
			return closeTurn(ctx, eng, *out)
		},
	}
}

// closeTurn writes the turn's reports to out and then closes the turn in
// eng's game. The game changes only after every report is on disk.
func closeTurn(ctx context.Context, eng *engine.Engine, out string) error {
	w, err := eng.LoadWorld(ctx)
	if err != nil {
		return fmt.Errorf("load world: %w", err)
	}
	turn := w.Galaxy.TurnNumber
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	if err := writeReports(ctx, eng, out, 0, engine.ReportOptions{}); err != nil {
		return fmt.Errorf("close turn: %w", err)
	}
	if err := eng.CloseTurn(ctx); err != nil {
		return fmt.Errorf("close turn: %w", err)
	}
	fmt.Printf("fh: close turn: closed turn %d\n", turn)
	return nil
}
