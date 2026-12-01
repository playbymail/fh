package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/peterbourgon/ff/v4"
	"github.com/playbymail/fh/internal/config"
	"github.com/playbymail/fh/internal/engine"
	"github.com/playbymail/fh/internal/model"
)

// openEngine opens the game in dir and returns an engine on it with the
// given seed, and a function that closes the store.
func openEngine(ctx context.Context, dir string, seed uint64) (*engine.Engine, func(), error) {
	st, gameID, err := openGame(ctx, dir)
	if err != nil {
		return nil, nil, err
	}
	return engine.New(st, gameID).WithSeed(seed), func() { st.Close() }, nil
}

// newCreateGalaxyCmd builds "create galaxy": generate the stars and planets
// of a game created with "create game".
func newCreateGalaxyCmd(parent *ff.FlagSet) *ff.Command {
	fs := ff.NewFlagSet("galaxy").SetParent(parent)
	path := fs.StringLong("path", ".", "Path to the game directory")
	species := fs.IntLong("species", 0, "Number of species")
	stars := fs.IntLong("stars", 0, "Number of stars (default: suggested from --species)")
	radius := fs.IntLong("radius", 0, "Galactic radius in parsecs (default: suggested from --stars)")
	suggest := fs.BoolLong("suggest-values", "Print the suggested number of stars and radius, and create nothing")
	lessCrowded := fs.BoolLong("less-crowded", "Suggest 50% more stars")
	seed := fs.Uint64Long("seed", engine.DefaultSeed, "Seed for the random numbers (fhc's FH_SEED)")
	return &ff.Command{
		Name:      "galaxy",
		Usage:     "fh create galaxy --species N [--stars N] [--radius N] [--path GAMEDIR] [--seed N]",
		ShortHelp: "Create a new galaxy",
		Flags:     fs,
		Exec: func(ctx context.Context, args []string) error {
			if err := requireFlags(fs, "species"); err != nil {
				return err
			}
			o := engine.GalaxyOptions{Species: *species, Stars: *stars, Radius: *radius, LessCrowded: *lessCrowded}
			if *suggest {
				o, err := engine.SuggestGalaxy(o, true)
				if err != nil {
					return err
				}
				crowded := ""
				if o.LessCrowded {
					crowded = "less crowded "
				}
				fmt.Printf("fh: for %d species, a %sgalaxy needs about %d star systems.\n", o.Species, crowded, o.Stars)
				fmt.Printf("fh: for %d stars, the galaxy should have a radius of about %d parsecs.\n", o.Stars, o.Radius)
				return nil
			}
			eng, closeStore, err := openEngine(ctx, *path, *seed)
			if err != nil {
				return err
			}
			defer closeStore()
			w, err := eng.CreateGalaxy(ctx, o)
			if err != nil {
				return fmt.Errorf("create galaxy: %w", err)
			}
			planets, wormholes := 0, 0
			for _, s := range w.Systems {
				planets += len(s.Planets)
				if s.WormHere {
					wormholes++
				}
			}
			fmt.Printf("fh: create galaxy: radius %d, %d stars, %d planets, %d natural wormholes, room for %d species\n",
				w.Galaxy.Radius, len(w.Systems), planets, wormholes/2, w.Galaxy.DNumSpecies)
			return nil
		},
	}
}

// newCreateTemplatesCmd builds "create home-system-templates".
func newCreateTemplatesCmd(parent *ff.FlagSet) *ff.Command {
	fs := ff.NewFlagSet("home-system-templates").SetParent(parent)
	path := fs.StringLong("path", ".", "Path to the game directory")
	seed := fs.Uint64Long("seed", engine.DefaultSeed, "Seed for the random numbers (fhc's FH_SEED)")
	return &ff.Command{
		Name:      "home-system-templates",
		Usage:     "fh create home-system-templates [--path GAMEDIR] [--seed N]",
		ShortHelp: "Create home system templates",
		Flags:     fs,
		Exec: func(ctx context.Context, args []string) error {
			eng, closeStore, err := openEngine(ctx, *path, *seed)
			if err != nil {
				return err
			}
			defer closeStore()
			if err := eng.CreateHomeSystemTemplates(ctx); err != nil {
				return fmt.Errorf("create home-system-templates: %w", err)
			}
			fmt.Println("fh: create home-system-templates: created templates for 3 to 9 planets")
			return nil
		},
	}
}

// newCreateSpeciesCmd builds "create species".
func newCreateSpeciesCmd(parent *ff.FlagSet) *ff.Command {
	fs := ff.NewFlagSet("species").SetParent(parent)
	path := fs.StringLong("path", ".", "Path to the game directory")
	cfg := fs.StringLong("config", "", "Species configuration file (.cfg text, or .json)")
	radius := fs.IntLong("radius", 10, "Minimum distance in parsecs between home systems")
	seed := fs.Uint64Long("seed", engine.DefaultSeed, "Seed for the random numbers (fhc's FH_SEED)")
	return &ff.Command{
		Name:      "species",
		Usage:     "fh create species --config FILE [--radius N] [--path GAMEDIR] [--seed N]",
		ShortHelp: "Create species",
		Flags:     fs,
		Exec: func(ctx context.Context, args []string) error {
			if err := requireFlags(fs, "config"); err != nil {
				return err
			}
			cfgs, err := config.ReadSpecies(*cfg)
			if err != nil {
				return err
			}
			eng, closeStore, err := openEngine(ctx, *path, *seed)
			if err != nil {
				return err
			}
			defer closeStore()
			created, err := eng.CreateSpecies(ctx, cfgs, *radius)
			if err != nil {
				return fmt.Errorf("create species: %w", err)
			}
			for _, sp := range created {
				fmt.Printf("fh: create species: #%d %s, home planet %s at %d %d %d #%d\n",
					sp.ID, sp.Name, sp.Namplas[0].Name, sp.X, sp.Y, sp.Z, sp.PN)
			}
			return nil
		},
	}
}

// newCreateOrdersCmd builds "create orders": write default orders for every
// species that has no order file.
func newCreateOrdersCmd(parent *ff.FlagSet) *ff.Command {
	fs := ff.NewFlagSet("orders").SetParent(parent)
	path := fs.StringLong("path", ".", "Path to the game directory")
	ordersDir := fs.StringLong("orders", "", "Directory for the sp0X.ord order files (default: the game directory)")
	message := fs.StringLong("message", "", "Note added to the log of each species given default orders (default: noorders.txt in the game directory)")
	return &ff.Command{
		Name:      "orders",
		Usage:     "fh create orders [--path GAMEDIR] [--orders DIR] [--message FILE]",
		ShortHelp: "Create default orders for species that have not sent theirs",
		Flags:     fs,
		Exec: func(ctx context.Context, args []string) error {
			dir, msgPath := *ordersDir, *message
			if dir == "" {
				dir = *path
			}
			if msgPath == "" {
				msgPath = filepath.Join(*path, "noorders.txt")
			}
			msg, err := os.ReadFile(msgPath)
			if err != nil {
				return err
			}
			eng, closeStore, err := openEngine(ctx, *path, engine.DefaultSeed)
			if err != nil {
				return err
			}
			defer closeStore()
			ordersFile := func(n int) string { return filepath.Join(dir, fmt.Sprintf("sp%02d.ord", n)) }
			orders, err := eng.CreateOrders(ctx, msg, func(n int) bool {
				_, err := os.Stat(ordersFile(n))
				return os.IsNotExist(err)
			})
			if err != nil {
				return fmt.Errorf("create orders: %w", err)
			}
			for n := 1; n <= model.MaxSpecies; n++ {
				if o, ok := orders[n]; ok {
					if err := os.WriteFile(ordersFile(n), o, 0o644); err != nil {
						return err
					}
					fmt.Printf("fh: create orders: wrote %s\n", ordersFile(n))
				}
			}
			return nil
		},
	}
}

// newStatsCmd builds "stats".
func newStatsCmd(rootFlags *ff.FlagSet) *ff.Command {
	fs := ff.NewFlagSet("stats").SetParent(rootFlags)
	path := fs.StringLong("path", ".", "Path to the game directory")
	return &ff.Command{
		Name:      "stats",
		Usage:     "fh stats [--path GAMEDIR]",
		ShortHelp: "Show statistics",
		Flags:     fs,
		Exec: func(ctx context.Context, args []string) error {
			eng, closeStore, err := openEngine(ctx, *path, engine.DefaultSeed)
			if err != nil {
				return err
			}
			defer closeStore()
			w, err := eng.LoadWorld(ctx)
			if err != nil {
				return err
			}
			fmt.Print(engine.Stats(w))
			return nil
		},
	}
}

// newTurnCmd builds "turn".
func newTurnCmd(rootFlags *ff.FlagSet) *ff.Command {
	fs := ff.NewFlagSet("turn").SetParent(rootFlags)
	path := fs.StringLong("path", ".", "Path to the game directory")
	return &ff.Command{
		Name:      "turn",
		Usage:     "fh turn [--path GAMEDIR]",
		ShortHelp: "Show the current turn number",
		Flags:     fs,
		Exec: func(ctx context.Context, args []string) error {
			eng, closeStore, err := openEngine(ctx, *path, engine.DefaultSeed)
			if err != nil {
				return err
			}
			defer closeStore()
			w, err := eng.LoadWorld(ctx)
			if err != nil {
				return err
			}
			fmt.Println(w.Galaxy.TurnNumber)
			return nil
		},
	}
}

// newUpdateSpeciesCmd builds "update species".
func newUpdateSpeciesCmd(parent *ff.FlagSet) *ff.Command {
	fs := ff.NewFlagSet("species").SetParent(parent)
	path := fs.StringLong("path", ".", "Path to the game directory")
	return &ff.Command{
		Name:      "species",
		Usage:     "fh update species [--path GAMEDIR] N (mi|ma|ml|gv|ls|bi|eu|hp|govt-type) VALUE ...",
		ShortHelp: "Change a species' tech levels, economic units, home planet base or government type",
		Flags:     fs,
		Exec: func(ctx context.Context, args []string) error {
			eng, closeStore, err := openEngine(ctx, *path, engine.DefaultSeed)
			if err != nil {
				return err
			}
			defer closeStore()
			changes, err := eng.UpdateSpecies(ctx, args)
			if err != nil {
				return fmt.Errorf("update species: %w", err)
			}
			if len(changes) == 0 {
				fmt.Println("fh: update species: no changes to save")
			}
			for _, c := range changes {
				fmt.Printf("fh: update species %s: %s\n", args[0], c)
			}
			return nil
		},
	}
}
