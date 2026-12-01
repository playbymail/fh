package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"

	"github.com/peterbourgon/ff/v4"
)

// newDiffCmd builds "diff": compare fh's turn reports with fhc's. It is a
// port-time tool, meaningful only while fh has byte-parity with fhc, and is
// removed with fhc at cutover (#61).
func newDiffCmd(rootFlags *ff.FlagSet) *ff.Command {
	fs := ff.NewFlagSet("diff").SetParent(rootFlags)
	reports := fs.StringLong("reports", ".", "Directory holding fh's sp0X.rpt.tN reports")
	ref := fs.StringLong("ref", "", "Directory holding fhc's reports to compare against")

	return &ff.Command{
		Name:      "diff",
		Usage:     "fh diff --ref DIR [--reports DIR]",
		ShortHelp: "Compare fh's turn reports with fhc's (port-time only)",
		LongHelp: "Diff compares every sp0X.rpt.tN report in --reports with the report of the same " +
			"name in --ref, byte for byte, and prints the first differing line of each report " +
			"that differs. It fails when any report differs or has no counterpart in --ref.",
		Flags: fs,
		Exec: func(ctx context.Context, args []string) error {
			if err := requireFlags(fs, "ref"); err != nil {
				return err
			}
			return diffReports(os.Stdout, *reports, *ref)
		},
	}
}

// diffReports compares each sp*.rpt.t* report in gotDir with the one of the
// same name in wantDir and writes one line per report to w, followed by the
// first differing line of each report that differs. It returns an error when
// any report differs or is missing from wantDir, or gotDir has no reports.
func diffReports(w io.Writer, gotDir, wantDir string) error {
	names, err := filepath.Glob(filepath.Join(gotDir, "sp*.rpt.t*"))
	if err != nil {
		return err
	}
	if len(names) == 0 {
		return fmt.Errorf("no sp*.rpt.t* reports in %s", gotDir)
	}
	sort.Strings(names)
	differ := 0
	for _, path := range names {
		name := filepath.Base(path)
		got, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		want, err := os.ReadFile(filepath.Join(wantDir, name))
		if os.IsNotExist(err) {
			fmt.Fprintf(w, "%s: missing from %s\n", name, wantDir)
			differ++
			continue
		} else if err != nil {
			return err
		}
		if bytes.Equal(got, want) {
			fmt.Fprintf(w, "%s: same\n", name)
			continue
		}
		differ++
		line, gotLine, wantLine := firstDiffLine(got, want)
		fmt.Fprintf(w, "%s: differs at line %d\n  fhc: %q\n  fh:  %q\n", name, line, wantLine, gotLine)
	}
	if differ > 0 {
		return fmt.Errorf("%d of %d reports differ", differ, len(names))
	}
	return nil
}

// firstDiffLine returns the 1-based number of the first line where got and
// want differ, with that line from each, newline included. A report that
// ends first gives an empty line. got and want must differ.
func firstDiffLine(got, want []byte) (int, string, string) {
	for n := 1; ; n++ {
		g, gRest := cutLine(got)
		h, wRest := cutLine(want)
		if !bytes.Equal(g, h) {
			return n, string(g), string(h)
		}
		got, want = gRest, wRest
	}
}

// cutLine splits b after its first newline. With no newline the whole of b
// is the line.
func cutLine(b []byte) (line, rest []byte) {
	if i := bytes.IndexByte(b, '\n'); i >= 0 {
		return b[:i+1], b[i+1:]
	}
	return b, nil
}
