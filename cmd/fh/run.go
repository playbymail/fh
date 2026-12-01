package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/peterbourgon/ff/v4"
	"github.com/playbymail/fh/internal/engine"
	"github.com/playbymail/fh/internal/model"
)

// newRunCmd builds the "run" command and one subcommand per turn phase. Each
// subcommand loads the game from its store, runs the phase with the species'
// sp0X.ord orders, and saves the result back to the store.
func newRunCmd(rootFlags *ff.FlagSet) *ff.Command {
	runFlags := ff.NewFlagSet("run").SetParent(rootFlags)
	path := runFlags.StringLong("path", ".", "Path to the game directory")
	ordersDir := runFlags.StringLong("orders", "", "Directory holding the sp0X.ord order files (default: the game directory)")
	seed := runFlags.Uint64Long("seed", engine.DefaultSeed, "Seed for the phase's random numbers (fhc's FH_SEED)")

	// phaseCmd builds the subcommand for one phase. phase picks the phase to
	// run from the subcommand's own flags.
	phaseCmd := func(name, help string, fs *ff.FlagSet, phase func() string) *ff.Command {
		if fs == nil {
			fs = ff.NewFlagSet(name).SetParent(runFlags)
		}
		return &ff.Command{
			Name:      name,
			Usage:     fmt.Sprintf("fh run %s [--path GAMEDIR] [--orders DIR] [--seed N]", name),
			ShortHelp: help,
			Flags:     fs,
			Exec: func(ctx context.Context, args []string) error {
				dir := *ordersDir
				if dir == "" {
					dir = *path
				}
				return runPhase(ctx, *path, dir, *seed, phase())
			},
		}
	}
	fixed := func(phase string) func() string { return func() string { return phase } }

	// combat runs the strike phase with --strike, as fhc's `combat --strike`
	// does. The strike part of a turn also rebuilds the locations index first,
	// which is `fh run locations` again.
	combatFlags := ff.NewFlagSet("combat").SetParent(runFlags)
	_ = combatFlags.BoolLong("combat", "Run normal combat (default)")
	strike := combatFlags.BoolLong("strike", "Run strike combat")
	combatPhase := func() string {
		if *strike {
			return engine.PhaseStrike
		}
		return engine.PhaseCombat
	}

	return &ff.Command{
		Name:      "run",
		Usage:     "fh run <subcommand> [--path GAMEDIR] [--orders DIR] [--seed N]",
		ShortHelp: "Run a game phase",
		Flags:     runFlags,
		Subcommands: []*ff.Command{
			phaseCmd("combat", "Run combat phase", combatFlags, combatPhase),
			phaseCmd("finish", "Run end of turn phase", nil, fixed(engine.PhaseFinish)),
			phaseCmd("jump", "Run jump phase", nil, fixed(engine.PhaseJump)),
			phaseCmd("locations", "Rebuild the locations index", nil, fixed(engine.PhaseLocations)),
			phaseCmd("post-arrival", "Run post-arrival phase", nil, fixed(engine.PhasePostArrival)),
			phaseCmd("pre-departure", "Run pre-departure phase", nil, fixed(engine.PhasePreDeparture)),
			phaseCmd("production", "Run production phase", nil, fixed(engine.PhaseProduction)),
		},
	}
}

// newCreateLocationsCmd builds "create locations", fhc's name for the
// locations phase: the same as `fh run locations`.
func newCreateLocationsCmd(parent *ff.FlagSet) *ff.Command {
	fs := ff.NewFlagSet("locations").SetParent(parent)
	path := fs.StringLong("path", ".", "Path to the game directory")
	return &ff.Command{
		Name:      "locations",
		Usage:     "fh create locations [--path GAMEDIR]",
		ShortHelp: "Rebuild the locations index and update economic efficiency (same as fh run locations)",
		Flags:     fs,
		Exec: func(ctx context.Context, args []string) error {
			return runPhase(ctx, *path, *path, engine.DefaultSeed, engine.PhaseLocations)
		},
	}
}

// runPhase runs one phase against the game in gameDir with the order files in
// ordersDir. A species without an order file runs with no orders.
func runPhase(ctx context.Context, gameDir, ordersDir string, seed uint64, phase string) error {
	st, gameID, err := openGame(ctx, gameDir)
	if err != nil {
		return err
	}
	defer st.Close()

	w, err := st.LoadWorld(ctx, gameID)
	if err != nil {
		return fmt.Errorf("load world: %w", err)
	}
	orders, err := readOrders(ordersDir, w)
	if err != nil {
		return err
	}

	if err := engine.New(st, gameID).WithSeed(seed).RunPhase(ctx, phase, orders); err != nil {
		return err
	}
	fmt.Printf("fh: run %s: game %q\n", phase, gameID)
	return nil
}

// readOrders reads each species' sp0X.ord file in dir. A species without an
// order file is left out, so it runs with no orders.
func readOrders(dir string, w *model.World) (engine.Orders, error) {
	orders := engine.Orders{}
	for _, sp := range w.Species {
		b, err := os.ReadFile(filepath.Join(dir, fmt.Sprintf("sp%02d.ord", sp.ID)))
		if os.IsNotExist(err) {
			continue
		} else if err != nil {
			return nil, fmt.Errorf("read orders: %w", err)
		}
		orders[sp.ID] = b
	}
	return orders, nil
}
