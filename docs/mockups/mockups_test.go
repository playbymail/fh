package mockups

import (
	"io/fs"
	"os"
	"strings"
	"testing"
)

// TestFSHoldsEveryFile checks that the embed patterns cover every file in
// this directory, so a page or asset added later is not silently left out
// of "fh mockup".
func TestFSHoldsEveryFile(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || strings.HasSuffix(name, ".go") {
			continue
		}
		want, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		got, err := fs.ReadFile(FS, name)
		if err != nil {
			t.Errorf("%s is not embedded: %v", name, err)
			continue
		}
		if string(got) != string(want) {
			t.Errorf("%s: embedded copy differs from the file", name)
		}
	}
}
