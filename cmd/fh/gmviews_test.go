package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/peterbourgon/ff/v4"
)

// tryFH runs one fh command line in-process and returns what it printed to
// standard output and its error.
func tryFH(t *testing.T, args ...string) (string, error) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout := os.Stdout
	os.Stdout = w
	out := make(chan string)
	go func() {
		b, _ := io.ReadAll(r)
		out <- string(b)
	}()
	rootFlags := ff.NewFlagSet("fh")
	root := &ff.Command{Name: "fh", Flags: rootFlags, Subcommands: buildSubcommands(rootFlags)}
	runErr := root.ParseAndRun(t.Context(), args)
	os.Stdout = stdout
	w.Close()
	return <-out, runErr
}

// TestScanStopsOnInvalidArguments checks that scan and scan-near refuse a
// coordinate or range outside the galaxy and print no scan (#120). The C
// engine printed an error and carried on.
func TestScanStopsOnInvalidArguments(t *testing.T) {
	game := filepath.Join(t.TempDir(), "game")
	runFH(t, "create", "game", "--path", game, "--id", "default", "--store-type", "json")
	runFH(t, "create", "galaxy", "--path", game, "--num-species", "9")
	runFH(t, "create", "home-system-templates", "--path", game)
	runFH(t, "create", "species", "--path", game, "--config", "../../testdata/behaviour/species.cfg", "--min-distance", "6")
	// The galaxy has a radius of 17 parsecs.
	near := func(x, y, z, r string) []string {
		return []string{"scan-near", "--path", game, "--x", x, "--y", y, "--z", z, "--range", r}
	}
	for _, tc := range []struct {
		args []string
		want string // the error, or "" for a command that must work
	}{
		{[]string{"scan", "--path", game, "1", "22", "25", "25"}, ""},
		{[]string{"scan", "--path", game, "1", "35", "25", "25"}, "invalid x coordinate '35'"},
		{[]string{"scan", "--path", game, "1", "22", "-1", "25"}, "invalid y coordinate '-1'"},
		{[]string{"scan", "--path", game, "1", "22", "25", "99"}, "invalid z coordinate '99'"},
		{[]string{"scan", "--path", game, "9", "22", "25", "25"}, "invalid species number '9'"},
		{near("22", "25", "25", "5"), ""},
		{near("22", "25", "25", "17"), ""},
		{near("99", "25", "25", "5"), "invalid x coordinate '99'"},
		{near("22", "99", "25", "5"), "invalid y coordinate '99'"},
		{near("22", "25", "-3", "5"), "invalid z coordinate '-3'"},
		{near("22", "25", "25", "18"), "invalid range '18'"},
		{near("22", "25", "25", "-2"), "invalid range '-2'"},
		{append(near("22", "25", "25", "18"), "--systems"), "invalid range '18'"},
	} {
		name := strings.Join(tc.args[:1], " ") + " " + strings.Join(tc.args[3:], " ")
		out, err := tryFH(t, tc.args...)
		switch {
		case tc.want == "":
			if err != nil {
				t.Errorf("fh %s: %v", name, err)
			} else if out == "" {
				t.Errorf("fh %s printed nothing", name)
			}
		case err == nil:
			t.Errorf("fh %s carried on, want the error %q", name, tc.want)
		case err.Error() != tc.want:
			t.Errorf("fh %s: error %q, want %q", name, err, tc.want)
		case out != "":
			t.Errorf("fh %s printed a scan before it stopped:\n%s", name, out)
		}
	}
}
