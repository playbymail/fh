package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// TestDiffReports checks that diffReports passes identical reports, and for
// each report that differs, names the first differing line and fails.
func TestDiffReports(t *testing.T) {
	write := func(dir, name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, want := t.TempDir(), t.TempDir()
	write(want, "sp01.rpt.t2", "a\nb\nc\nd\n")
	write(got, "sp01.rpt.t2", "a\nb\nc\nd\n")
	write(want, "sp02.rpt.t2", "a\nb\nc\nd\n")
	write(got, "sp02.rpt.t2", "a\nb\nX\nd\n")
	write(want, "sp03.rpt.t2", "a\nb\nc\n")
	write(got, "sp03.rpt.t2", "a\nb\n")
	write(got, "sp04.rpt.t2", "a\n")
	write(want, "sp01.rpt.t1", "only in the reference\n")

	var out bytes.Buffer
	err := diffReports(&out, got, want)
	if err == nil || err.Error() != "3 of 4 reports differ" {
		t.Errorf("err = %v, want 3 of 4 reports differ", err)
	}
	wantOut := "sp01.rpt.t2: same\n" +
		"sp02.rpt.t2: differs at line 3\n  fhc: \"c\\n\"\n  fh:  \"X\\n\"\n" +
		"sp03.rpt.t2: differs at line 3\n  fhc: \"c\\n\"\n  fh:  \"\"\n" +
		"sp04.rpt.t2: missing from " + want + "\n"
	if out.String() != wantOut {
		t.Errorf("output:\n%s\nwant:\n%s", out.String(), wantOut)
	}

	for _, name := range []string{"sp02.rpt.t2", "sp03.rpt.t2", "sp04.rpt.t2"} {
		os.Remove(filepath.Join(got, name))
	}
	if err := diffReports(&out, got, want); err != nil {
		t.Errorf("identical reports: %v", err)
	}
	if err := diffReports(&out, t.TempDir(), want); err == nil {
		t.Error("no reports: got nil error")
	}
}
