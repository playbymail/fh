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

// homeScan heads the scan of its home system that setup writes to a species'
// log.
const homeScan = "Scan of home star system"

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
// would: setup, then four turns of default orders, one `fh run` per phase,
// closing the turn with `fh close turn` after setup and after every turn
// (#78), so that each report holds only its own turn's events.
// The game uses the JSON store, whose directory is a state directory `fh
// replay` reads, so each turn is also replayed from the game as it stood
// before the turn's phases, and the reports of the two must be identical.
func TestGameWithFhAlone(t *testing.T) {
	game := filepath.Join(t.TempDir(), "game")
	runFH(t, "create", "game", "--path", game, "--id", "default", "--store-type", "json")
	runFH(t, "create", "galaxy", "--path", game, "--num-species", "9")
	runFH(t, "create", "home-system-templates", "--path", game)
	runFH(t, "create", "species", "--path", game, "--config", "../../testdata/behaviour/species.cfg", "--min-distance", "6")

	// Closing turn 0 writes the setup reports, which hold the home system
	// scans, and empties the logs they came from.
	reports := t.TempDir()
	runFH(t, "close", "turn", "--path", game, "--out", reports)
	for sp := 1; sp <= 4; sp++ {
		name := fmt.Sprintf("sp%02d.rpt.t0", sp)
		setup, err := os.ReadFile(filepath.Join(reports, name))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Contains(setup, []byte(homeScan)) {
			t.Errorf("%s: no home system scan", name)
		}
		// Turn 0 is setup, not a turn (#108).
		if !bytes.Contains(setup, []byte("\t\t\tSTART OF SETUP\n")) || bytes.Contains(setup, []byte("START OF TURN")) {
			t.Errorf("%s: want the status headed START OF SETUP and not START OF TURN", name)
		}
		if bytes.Contains(setup, []byte("EVENT LOG")) {
			t.Errorf("%s: the setup scan is headed as an event log", name)
		}
	}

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
			if !bytes.Contains(got, fmt.Appendf(nil, "\t\t\tSTART OF TURN %d\n", turn)) || bytes.Contains(got, []byte("START OF SETUP")) {
				t.Errorf("%s: want the status headed START OF TURN %d", name, turn)
			}
			// The event log is headed with the same turn as the status (#109).
			if !bytes.Contains(got, fmt.Appendf(nil, "\t\t\tEVENT LOG FOR TURN %d\n", turn)) || bytes.Count(got, []byte("EVENT LOG FOR TURN")) != 1 {
				t.Errorf("%s: want one event log, headed EVENT LOG FOR TURN %d", name, turn)
			}
			// The report holds this turn's events once and no earlier turn's.
			if bytes.Contains(got, []byte(homeScan)) {
				t.Errorf("%s: holds the home system scan of setup", name)
			}
			for _, section := range []string{"Note from the gamemaster:", "Production orders:"} {
				if n := bytes.Count(got, []byte(section)); n != 1 {
					t.Errorf("%s: %q appears %d times; want 1", name, section, n)
				}
			}
		}
		// Closing the turn writes the same reports and leaves nothing of the
		// turn in the logs: a report made afterwards has no event log.
		runFH(t, "close", "turn", "--path", game, "--out", reports)
		closed := t.TempDir()
		runFH(t, "create", "reports", "--path", game, "--out", closed)
		for sp := 1; sp <= 4; sp++ {
			name := fmt.Sprintf("sp%02d.rpt.t%d", sp, turn)
			got, err := os.ReadFile(filepath.Join(reports, name))
			if err != nil {
				t.Fatal(err)
			}
			want, err := os.ReadFile(filepath.Join(out, name))
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, want) {
				t.Errorf("%s: fh close turn's report differs from fh create reports'", name)
			}
			after, err := os.ReadFile(filepath.Join(closed, name))
			if err != nil {
				t.Fatal(err)
			}
			if bytes.Contains(after, []byte("orders:")) || len(after) >= len(got) {
				t.Errorf("%s: the report made after fh close turn still has events", name)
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

// TestCloseTurnLeavesGameWhenReportsFail checks that `fh close turn` empties
// nothing when it cannot write the reports (#78): the logs are still there
// for a second try.
func TestCloseTurnLeavesGameWhenReportsFail(t *testing.T) {
	game := filepath.Join(t.TempDir(), "game")
	runFH(t, "create", "game", "--path", game, "--id", "default", "--store-type", "json")
	runFH(t, "create", "galaxy", "--path", game, "--num-species", "9")
	runFH(t, "create", "home-system-templates", "--path", game)
	runFH(t, "create", "species", "--path", game, "--config", "../../testdata/behaviour/species.cfg", "--min-distance", "6")

	// A file where the output directory should be.
	blocked := filepath.Join(t.TempDir(), "reports")
	if err := os.WriteFile(blocked, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	rootFlags := ff.NewFlagSet("fh")
	root := &ff.Command{Name: "fh", Flags: rootFlags, Subcommands: buildSubcommands(rootFlags)}
	if err := root.ParseAndRun(t.Context(), []string{"close", "turn", "--path", game, "--out", blocked}); err == nil {
		t.Fatal("fh close turn wrote reports into a file")
	}

	out := t.TempDir()
	runFH(t, "close", "turn", "--path", game, "--out", out)
	report, err := os.ReadFile(filepath.Join(out, "sp01.rpt.t0"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(report, []byte(homeScan)) {
		t.Error("the failed fh close turn emptied the log")
	}
}
