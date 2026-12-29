package main

// The gamemaster's read-only commands: inspect, list, scan, scan-near and
// show.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/peterbourgon/ff/v4"
	"github.com/playbymail/fh/internal/engine"
	"github.com/playbymail/fh/internal/model"
)

// loadWorld opens the game in dir and loads its state.
func loadWorld(ctx context.Context, dir string) (*model.World, error) {
	eng, closeStore, err := openEngine(ctx, dir, engine.DefaultSeed)
	if err != nil {
		return nil, err
	}
	defer closeStore()
	return eng.LoadWorld(ctx)
}

// speciesNumber returns species n of w, or an error when there is none.
// fhc warns and carries on here, then reads out of bounds
// (Far-Horizons#26); fh stops instead, as there is no species to scan for.
func speciesNumber(w *model.World, n int) (*model.Species, error) {
	sp := w.SpeciesByNumber(n)
	if n < 1 || n > w.Galaxy.NumSpecies || sp == nil {
		return nil, fmt.Errorf("invalid species number '%d'", n)
	}
	return sp, nil
}

// checkCoordinates returns an error for the first of x, y, z (and radius,
// when it is not negative one) that fhc calls invalid: a coordinate below 0
// or above twice the galaxy's radius, or a radius below 0 or above the
// galaxy's. fhc prints the error and carries on with the scan
// (Far-Horizons#24); fh stops instead (#120).
func checkCoordinates(w *model.World, x, y, z, radius int) error {
	d := 2 * w.Galaxy.Radius
	switch {
	case x < 0 || x > d:
		return fmt.Errorf("invalid x coordinate '%d'", x)
	case y < 0 || y > d:
		return fmt.Errorf("invalid y coordinate '%d'", y)
	case z < 0 || z > d:
		return fmt.Errorf("invalid z coordinate '%d'", z)
	case radius != -1 && (radius < 0 || radius > w.Galaxy.Radius):
		return fmt.Errorf("invalid range '%d'", radius)
	}
	return nil
}

// newListCmd builds "list galaxy" and "list scanned".
func newListCmd(rootFlags *ff.FlagSet) *ff.Command {
	listFlags := ff.NewFlagSet("list").SetParent(rootFlags)

	galaxyFlags := ff.NewFlagSet("galaxy").SetParent(listFlags)
	galaxyPath := galaxyFlags.StringLong("path", ".", "Path to the game directory")
	planets := galaxyFlags.BoolLongDefault("planets", true, "List each system's planets")
	wormholes := galaxyFlags.BoolLong("wormholes", "List the natural wormholes")
	galaxyCmd := &ff.Command{
		Name:      "galaxy",
		Usage:     "fh list galaxy [--planets=false] [--wormholes] [--path GAMEDIR]",
		ShortHelp: "List all systems in the galaxy",
		Flags:     galaxyFlags,
		Exec: func(ctx context.Context, args []string) error {
			w, err := loadWorld(ctx, *galaxyPath)
			if err != nil {
				return err
			}
			fmt.Print(engine.ListGalaxy(w, *planets, *wormholes))
			return nil
		},
	}

	scannedFlags := ff.NewFlagSet("scanned").SetParent(listFlags)
	scannedPath := scannedFlags.StringLong("path", ".", "Path to the game directory")
	species := scannedFlags.IntLong("species", 0, "Species number")
	scannedCmd := &ff.Command{
		Name:      "scanned",
		Usage:     "fh list scanned --species N [--path GAMEDIR]",
		ShortHelp: "List all systems scanned by a species",
		Flags:     scannedFlags,
		Exec: func(ctx context.Context, args []string) error {
			if err := requireFlags(scannedFlags, "species"); err != nil {
				return err
			}
			w, err := loadWorld(ctx, *scannedPath)
			if err != nil {
				return err
			}
			sp, err := speciesNumber(w, *species)
			if err != nil {
				return err
			}
			fmt.Print(engine.ListScanned(w, sp))
			return nil
		},
	}

	return &ff.Command{
		Name:        "list",
		Usage:       "fh list <subcommand>",
		ShortHelp:   "List game elements",
		Flags:       listFlags,
		Subcommands: []*ff.Command{galaxyCmd, scannedCmd},
	}
}

// newScanCmd builds "scan".
func newScanCmd(rootFlags *ff.FlagSet) *ff.Command {
	fs := ff.NewFlagSet("scan").SetParent(rootFlags)
	path := fs.StringLong("path", ".", "Path to the game directory")
	return &ff.Command{
		Name:      "scan",
		Usage:     "fh scan [--path GAMEDIR] SPECIES X Y Z",
		ShortHelp: "Display a species-specific scan for a location",
		Flags:     fs,
		Exec: func(ctx context.Context, args []string) error {
			if len(args) != 4 {
				return fmt.Errorf("usage: fh scan SPECIES X Y Z")
			}
			n := make([]int, 4)
			for i, a := range args {
				v, err := strconv.Atoi(a)
				if err != nil {
					return fmt.Errorf("invalid number '%s'", a)
				}
				n[i] = v
			}
			w, err := loadWorld(ctx, *path)
			if err != nil {
				return err
			}
			sp, err := speciesNumber(w, n[0])
			if err != nil {
				return err
			}
			if err := checkCoordinates(w, n[1], n[2], n[3], -1); err != nil {
				return err
			}
			fmt.Print(engine.Scan(w, sp, n[1], n[2], n[3]))
			return nil
		},
	}
}

// newScanNearCmd builds "scan-near".
func newScanNearCmd(rootFlags *ff.FlagSet) *ff.Command {
	fs := ff.NewFlagSet("scan-near").SetParent(rootFlags)
	path := fs.StringLong("path", ".", "Path to the game directory")
	x := fs.IntLong("x", 0, "X coordinate")
	y := fs.IntLong("y", 0, "Y coordinate")
	z := fs.IntLong("z", 0, "Z coordinate")
	radius := fs.IntLong("range", 0, "Distance in parsecs from X Y Z to search")
	systems := fs.BoolLong("systems", "List the star systems instead of ships and colonies")
	return &ff.Command{
		Name:      "scan-near",
		Usage:     "fh scan-near --x N --y N --z N --range N [--systems] [--path GAMEDIR]",
		ShortHelp: "Display all ships and colonies near a location",
		Flags:     fs,
		Exec: func(ctx context.Context, args []string) error {
			w, err := loadWorld(ctx, *path)
			if err != nil {
				return err
			}
			if err := checkCoordinates(w, *x, *y, *z, *radius); err != nil {
				return err
			}
			if *systems {
				fmt.Print(engine.ScanNearSystems(w, *x, *y, *z, *radius))
			} else {
				fmt.Print(engine.ScanNear(w, *x, *y, *z, *radius))
			}
			return nil
		},
	}
}

// newShowCmd builds "show", which prints game values, and "show galaxy".
func newShowCmd(rootFlags *ff.FlagSet) *ff.Command {
	showFlags := ff.NewFlagSet("show").SetParent(rootFlags)
	showPath := showFlags.StringLong("path", ".", "Path to the game directory")

	galaxyFlags := ff.NewFlagSet("galaxy").SetParent(showFlags)
	ascii := galaxyFlags.BoolLong("ascii", "Print a crude ASCII map instead of writing galaxy.map")
	galaxyCmd := &ff.Command{
		Name:      "galaxy",
		Usage:     "fh show galaxy [--ascii] [--path GAMEDIR]",
		ShortHelp: "Write a printable map of the galaxy to galaxy.map in the game directory",
		Flags:     galaxyFlags,
		Exec: func(ctx context.Context, args []string) error {
			w, err := loadWorld(ctx, *showPath)
			if err != nil {
				return err
			}
			if *ascii {
				fmt.Print(engine.ShowGalaxyASCII(w))
				return nil
			}
			m, pages := engine.ShowGalaxyMap(w)
			fmt.Printf("\nI will generate %d page(s).\n\n", pages)
			return os.WriteFile(filepath.Join(*showPath, "galaxy.map"), []byte(m), 0o644)
		},
	}

	return &ff.Command{
		Name:        "show",
		Usage:       "fh show [--path GAMEDIR] VALUE... | fh show galaxy [--ascii]",
		ShortHelp:   "Show game values or a map of the galaxy",
		LongHelp:    "Values: " + strings.Join(engine.ShowValueNames, ", ") + ". A name may use - for _.",
		Flags:       showFlags,
		Subcommands: []*ff.Command{galaxyCmd},
		Exec: func(ctx context.Context, args []string) error {
			if len(args) == 0 {
				return ff.ErrHelp
			}
			w, err := loadWorld(ctx, *showPath)
			if err != nil {
				return err
			}
			vs := make([]string, len(args))
			for i, name := range args {
				v, err := engine.ShowValue(w, name)
				if err != nil {
					return err
				}
				vs[i] = strconv.Itoa(v)
			}
			fmt.Println(strings.Join(vs, " "))
			return nil
		},
	}
}

// newInspectCmd builds "inspect".
func newInspectCmd(rootFlags *ff.FlagSet) *ff.Command {
	return &ff.Command{
		Name:      "inspect",
		Usage:     "fh inspect",
		ShortHelp: "Show the record size of each binary .dat file",
		Flags:     ff.NewFlagSet("inspect").SetParent(rootFlags),
		Exec: func(ctx context.Context, args []string) error {
			fmt.Print(engine.Inspect())
			return nil
		},
	}
}
