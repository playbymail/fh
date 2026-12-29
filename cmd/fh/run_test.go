package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/peterbourgon/ff/v4"
)

// runFH runs one fh command line in-process.
func runFH(t *testing.T, args ...string) {
	t.Helper()
	rootFlags := ff.NewFlagSet("fh")
	root := &ff.Command{Name: "fh", Flags: rootFlags, Subcommands: buildSubcommands(rootFlags)}
	if err := root.ParseAndRun(t.Context(), args); err != nil {
		t.Fatalf("fh %v: %v", args, err)
	}
}

// TestGameWithFhAlone plays the default-orders game the way a gamemaster
// would: setup, then four turns of default orders, one `fh run` per phase.
// The game uses the JSON store, whose directory is a state directory `fh
// replay` reads, so each turn is also replayed from the game as it stood
// before the turn's phases, and the reports of the two must be identical.
func TestGameWithFhAlone(t *testing.T) {
	game := filepath.Join(t.TempDir(), "game")
	runFH(t, "create", "game", "--path", game, "--id", "default", "--store-type", "json")
	runFH(t, "create", "galaxy", "--path", game, "--num-species", "9")
	runFH(t, "create", "home-system-templates", "--path", game)
	runFH(t, "create", "species", "--path", game, "--config", "../../testdata/behaviour/species.cfg", "--min-distance", "6")

	phases := [][]string{
		{"combat"}, {"pre-departure"}, {"jump"}, {"production"},
		{"post-arrival"}, {"locations"}, {"combat", "--strike"}, {"finish"},
	}
	createOrders := []string{"create", "orders", "--path", game, "--message", "../../tools/noorders.txt"}
	for turn := 1; turn <= 4; turn++ {
		// Turn 1 makes its orders after locations, later turns before.
		if turn == 1 {
			runFH(t, "run", "locations", "--path", game)
			runFH(t, createOrders...)
		} else {
			for sp := 1; sp <= 4; sp++ {
				if err := os.Remove(filepath.Join(game, fmt.Sprintf("sp%02d.ord", sp))); err != nil {
					t.Fatal(err)
				}
			}
			runFH(t, createOrders...)
		}
		replayed := t.TempDir()
		runFH(t, "replay", "--state", game, "--out", replayed)
		if turn > 1 {
			runFH(t, "run", "locations", "--path", game)
		}
		for _, phase := range phases {
			runFH(t, append(append([]string{"run"}, phase...), "--path", game)...)
		}
		out := t.TempDir()
		runFH(t, "create", "reports", "--path", game, "--out", out)
		for sp := 1; sp <= 4; sp++ {
			name := fmt.Sprintf("sp%02d.rpt.t%d", sp, turn)
			got, err := os.ReadFile(filepath.Join(out, name))
			if err != nil {
				t.Fatal(err)
			}
			want, err := os.ReadFile(filepath.Join(replayed, name))
			if err != nil {
				t.Fatal(err)
			}
			if len(got) == 0 || !bytes.Equal(got, want) {
				t.Errorf("%s: fh run's report (%d bytes) differs from fh replay's (%d bytes)", name, len(got), len(want))
			}
		}
	}
}

// TestRunReadsDotEnv checks that fh takes a flag from an FH_-prefixed variable
// in the working directory's .env file, and that the command line wins over it.
func TestRunReadsDotEnv(t *testing.T) {
	t.Chdir(t.TempDir())
	// Unset FH_ENV, FH_PATH and FH_ID for the test, restoring them afterwards.
	for _, key := range []string{"FH_ENV", "FH_PATH", "FH_ID"} {
		t.Setenv(key, "")
		os.Unsetenv(key)
	}
	for _, dir := range []string{"from-dotenv", "from-flag"} {
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(".env.development", []byte("FH_PATH=from-dotenv\nFH_ID=dotenv\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	newRoot := func() *ff.Command {
		rootFlags := ff.NewFlagSet("fh")
		return &ff.Command{Name: "fh", Flags: rootFlags, Subcommands: buildSubcommands(rootFlags)}
	}
	if err := run(t.Context(), newRoot(), []string{"create", "game"}); err != nil {
		t.Fatalf("fh create game: %v", err)
	}
	if err := run(t.Context(), newRoot(), []string{"create", "game", "--path", "from-flag"}); err != nil {
		t.Fatalf("fh create game --path from-flag: %v", err)
	}
	for _, dir := range []string{"from-dotenv", "from-flag"} {
		if _, err := os.Stat(filepath.Join(dir, "far-horizons.json")); err != nil {
			t.Errorf("%s: %v", dir, err)
		}
	}
}

// TestFlagNamesHaveOneMeaning checks that a flag name means the same thing on
// every command, so that one FH_ environment variable, such as FH_PATH, never
// sets two different things. Two flags with the same long name must have the
// same help text, ignoring a trailing note in parentheses such as a default.
func TestFlagNamesHaveOneMeaning(t *testing.T) {
	rootFlags := ff.NewFlagSet("fh")
	root := &ff.Command{Name: "fh", Flags: rootFlags, Subcommands: buildSubcommands(rootFlags)}
	type use struct{ command, help string }
	first := map[string]use{}
	var walk func(cmd *ff.Command, path string)
	walk = func(cmd *ff.Command, path string) {
		path = strings.TrimSpace(path + " " + cmd.Name)
		_ = cmd.Flags.WalkFlags(func(f ff.Flag) error {
			name, ok := f.GetLongName()
			if !ok {
				return nil
			}
			help := f.GetUsage()
			if i := strings.LastIndex(help, " ("); i >= 0 && strings.HasSuffix(help, ")") {
				help = help[:i]
			}
			if prev, ok := first[name]; !ok {
				first[name] = use{path, help}
			} else if prev.help != help {
				t.Errorf("--%s means %q in %q but %q in %q", name, prev.help, prev.command, help, path)
			}
			return nil
		})
		for _, sub := range cmd.Subcommands {
			walk(sub, path)
		}
	}
	walk(root, "")
}
