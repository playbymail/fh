package game

// Differential tests: fh's order tokenizer (internal/engine/orders) against
// this package's command parser, which is byte-faithful to the C engine.
// This file only reads the parser; it changes nothing in fhc. It goes away
// with the rest of internal/game at cutover (#61).

import (
	"bufio"
	"bytes"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/playbymail/fh/internal/engine/orders"
)

// tokenPieces are the fragments the random order text is built from: every
// separator, comment and line-ending character the parser treats specially,
// and words that hit each branch of the tokenizers.
var tokenPieces = []string{
	" ", " ", " ", ",", ", ", "\t", ";", "; note", "\n", "\n", "\r\n", "\r",
	"0", "5", "12", "-3", "+7", "- 4", "99",
	"TR", "TR1", "tr12s", "TR5S", "TRx", "BA", "PB", "dd", "ddS", "DDX", "CTs",
	"PL", "pl", "SP", "sp", "PLANET", "SPx",
	"IU", "iu", "SG1", "sg2", "Sg9", "GU", "X5", "MI", "gv", "BI",
	"Seeker", "Pioneer Two", "Alpha", "a", "b2",
	"Ally", "ENEMY", "neutral", "MESSAGE", "Transfer", "jump", "Build",
	"Start", "START PRE-DEPARTURE", "start jumps", "START PRODUCTION", "Start Pre",
	"END", "end", "ZZZ", "zzz", "Zz", "zzq", "ZZ Z", "From ", "#", "xyz", "Qqq",
}

func randomText(r *rand.Rand, maxPieces int) string {
	var b strings.Builder
	for range r.IntN(maxPieces) + 1 {
		b.WriteString(tokenPieces[r.IntN(len(tokenPieces))])
	}
	return b.String()
}

func TestOrdersVerbTableMatchesC(t *testing.T) {
	for i := range NUM_COMMANDS {
		v := orders.Verb(i)
		if v.Abbr() != command_abbr[i] || v.String() != command_name[i] {
			t.Errorf("verb %d: fh %q/%q, fhc %q/%q", i, v.Abbr(), v.String(), command_abbr[i], command_name[i])
		}
	}
}

// scanResult is everything one tokenizer call leaves behind.
type scanResult struct {
	ok              bool
	value           int
	name            string
	kind, index     int
	tonnage, sublit int
	pos             int
	line            string
}

// cScan runs one fhc tokenizer on line from position pos.
func cScan(op, line string, pos int) scanResult {
	ResetState()
	input_line, readln_buf, input_line_pointer = line, line, pos
	var r scanResult
	switch op {
	case "value":
		r.ok = get_value() != 0
		if r.ok {
			r.value = value
		}
	case "name":
		get_name()
		r.name = original_name
	case "abbr":
		tonnage, sub_light = 0, FALSE
		r.kind = get_class_abbr()
		if r.kind == TECH_ID || r.kind == ITEM_CLASS || r.kind == SHIP_CLASS {
			r.index = abbr_index
		}
		if r.kind == SHIP_CLASS {
			r.tonnage, r.sublit = tonnage, sub_light
		}
	case "fix":
		fix_separator()
	}
	r.pos, r.line = input_line_pointer, readln_buf
	return r
}

// fhScan runs the matching fh Scanner method.
func fhScan(op, line string, pos int) scanResult {
	sc := orders.NewScanner(line, pos)
	var r scanResult
	switch op {
	case "value":
		r.value, r.ok = sc.Value()
	case "name":
		r.name = sc.Name()
	case "abbr":
		a := sc.ClassAbbr()
		r.kind = map[orders.AbbrKind]int{
			orders.AbbrUnknown: UNKNOWN, orders.AbbrTech: TECH_ID, orders.AbbrItem: ITEM_CLASS,
			orders.AbbrShip: SHIP_CLASS, orders.AbbrPlanet: PLANET_ID, orders.AbbrSpecies: SPECIES_ID,
		}[a.Kind]
		r.index, r.tonnage = a.Index, a.Tonnage
		if a.SubLight {
			r.sublit = TRUE
		}
	case "fix":
		sc.FixSeparator()
	}
	r.pos, r.line = sc.Pos(), sc.Line()
	return r
}

func TestOrdersScannerMatchesC(t *testing.T) {
	defer ResetState()
	r := rand.New(rand.NewPCG(10, 1))
	ops := []string{"value", "name", "abbr", "fix"}
	fixed := []string{
		"", "\n", "  ,\t\n", "TR12S Seeker, 7\n", "PL Alpha, TR1 Bob\n", "Jump TR1 Seeker 7 99 99 99\n",
		"Build TR1 Seeker 7 50\n", "10 IU PL Alpha TR1 Bob\n", "Seeker Alpha\n", "SP Foo Bar\n",
		"A,B\n", "-12x\n", "+\n", "abcdefghijklmnopqrstuvwxyzABCDEFGHIJ   , x\n", "name ; comment\n",
		// Lines with no trailing newline: the last line of a file (#71).
		"TR1S Tibula Longer Name", "Jump PB Tiny 17 25 24", "Build TR1 Seeker 7 50", "PL Alpha TR1 Bob",
		"10 IU TR1 Bob", "Seeker   ", "name ; comment", "42", "SP Foo Bar,",
	}
	check := func(op, line string, pos int) {
		t.Helper()
		if c, f := cScan(op, line, pos), fhScan(op, line, pos); c != f {
			t.Fatalf("%s(%q, %d):\n fhc %+v\n fh  %+v", op, line, pos, c, f)
		}
	}
	for _, line := range fixed {
		for _, op := range ops {
			for pos := range len(line) + 1 {
				check(op, line, pos)
			}
		}
	}
	for range 20000 {
		line := randomText(r, 12)
		check(ops[r.IntN(len(ops))], line, r.IntN(len(line)+1))
	}
}

// cmdRecord is one command as a phase's order loop sees it.
type cmdRecord struct {
	verb   int
	line   string
	args   int
	body   []string
	unterm bool
}

// cSection reads section kw of src the way fhc's phase loops do: the
// pre-departure style search (or production's, if production is set), then
// get_command until END or the end of the file, copying a MESSAGE body when
// the section accepts MESSAGE.
func cSection(src []byte, kw string, production, acceptsMessage bool) (bool, []cmdRecord) {
	ResetState()
	input_file = &cfile{r: bufio.NewReader(bytes.NewReader(src))}
	end_of_file, just_opened_file = FALSE, TRUE
	found := false
search:
	for {
		command := get_command()
		if command == MESSAGE {
			if production {
				for command > 0 && command != ZZZ {
					command = get_command()
				}
			} else {
				for command = get_command(); command != ZZZ; command = get_command() {
					if command < 0 {
						break search
					}
				}
			}
		}
		if command < 0 {
			break
		}
		if command == START {
			skip_whitespace()
			k := ""
			for i := 0; i < 3 && at(readln_buf, input_line_pointer) != 0; i++ {
				k += string(toupper(at(readln_buf, input_line_pointer)))
				input_line_pointer++
			}
			if k == kw {
				found = true
				break
			}
		}
	}
	if !found {
		return false, nil
	}
	var out []cmdRecord
	for {
		command := get_command()
		if command != 0 && (end_of_file != FALSE || command == END) {
			return true, out
		}
		rec := cmdRecord{verb: command, line: input_line, args: input_line_pointer}
		if command == MESSAGE && acceptsMessage {
			for {
				line, ok := readln(input_file, 256)
				if !ok {
					rec.unterm = true
					end_of_file = TRUE
					break
				}
				input_line, input_line_pointer = line, 0
				skip_whitespace()
				p := input_line_pointer
				if toupper(at(readln_buf, p)) == 'Z' && toupper(at(readln_buf, p+1)) == 'Z' && toupper(at(readln_buf, p+2)) == 'Z' {
					break
				}
				rec.body = append(rec.body, line)
			}
		}
		out = append(out, rec)
	}
}

func fhSection(src []byte, s orders.Section) (bool, []cmdRecord) {
	o := orders.Parse(src, orders.GrammarFor(s))
	var out []cmdRecord
	for _, e := range o.Entries {
		out = append(out, cmdRecord{verb: int(e.Verb), line: e.Line, args: e.Args, body: e.Body, unterm: e.Unterminated})
	}
	return o.Found, out
}

func TestOrdersParseMatchesC(t *testing.T) {
	defer ResetState()
	sections := []struct {
		s              orders.Section
		kw             string
		production     bool
		acceptsMessage bool
	}{
		{orders.SectionPreDeparture, "PRE", false, true},
		{orders.SectionJump, "JUM", false, false},
		{orders.SectionProduction, "PRO", true, false},
		{orders.SectionPostArrival, "POS", false, true},
		{orders.SectionCombat, "COM", false, false},
	}
	fixed := []string{
		"START PRE-DEPARTURE\nAlly SP Foo\nEND\n",
		"From someone\nSubject: x\n\nSTART PRE\nmessage sp Foo\nhello\n  zzz\nEnemy 1\nEND\n",
		"\n\n; comment\nmessage sp x\nstart pre\nzzz\nSTART PRE-DEPARTURE\nfoo\n123\nJump\n",
		"MESSAGE SP x\n12 start production\nSTART PRODUCTION\nzzz\nSTART PRODUCTION\nBuild 1 IU\nEND\n",
		"START JUMPS\nmessage sp x\nJump TR1 A, 1 2 3\nzzz\nEND",
		// The last line has no trailing newline (#71).
		"START PRODUCTION\n    PRODUCTION PL Optimus\n    BUILD TR1S Tibula Longer Name",
		"START POST-ARRIVAL\n    AUTO",
		"START JUMPS\n    JUMP PB Tiny 17 25 24",
		"START PRE-DEPARTURE\nAlly SP Foo\n   ",
		"START PRODUCTION\n    BUILD TR1 Mule" + strings.Repeat(" ", 1100) + "\n    BUILD 3 IU\nEND",
		"START POST-ARRIVAL\nMESSAGE SP Foo\nnever ends\n",
		"START POST-ARRIVAL\nMESSAGE SP Foo\nzzq is not the end\n zz\n\t,zZz end\nAlly Foo\nEND\n",
		"START PRE-DEPARTURE\r\nAlly SP Foo\r\nEND\r\n",
		"START PRE-DEPARTURE\n" + strings.Repeat("x", 1500) + "\nAlly " + strings.Repeat("y", 300) + "\nEND\n",
	}
	check := func(src string) {
		t.Helper()
		for _, sec := range sections {
			cf, cc := cSection([]byte(src), sec.kw, sec.production, sec.acceptsMessage)
			ff, fc := fhSection([]byte(src), sec.s)
			if cf != ff || !slices.EqualFunc(cc, fc, func(a, b cmdRecord) bool {
				return a.verb == b.verb && a.line == b.line && a.args == b.args &&
					slices.Equal(a.body, b.body) && a.unterm == b.unterm
			}) {
				t.Fatalf("section %s of %q:\n fhc %v %+v\n fh  %v %+v", sec.s, src, cf, cc, ff, fc)
			}
		}
	}
	for _, src := range fixed {
		check(src)
	}
	fixtures, err := filepath.Glob("../../testdata/scenarios/*/*.ord")
	if err != nil {
		t.Fatal(err)
	}
	more, err := filepath.Glob("../../testdata/scenarios/*/*/*.ord")
	if err != nil {
		t.Fatal(err)
	}
	fixtures = append(fixtures, more...)
	if len(fixtures) == 0 {
		t.Fatal("no scenario order fixtures found")
	}
	for _, name := range fixtures {
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		check(string(src))
	}
	r := rand.New(rand.NewPCG(10, 2))
	for range 5000 {
		check(randomText(r, 60))
	}
}

// TestFixSeparatorLeavesLoggedLine checks that the comma fix_separator
// inserts goes into the parse buffer only. C logs input_line, a copy that
// readln made before parsing, so an "!!! Order ignored" or "! WARNING"
// message quotes the order as the player wrote it (#68).
func TestFixSeparatorLeavesLoggedLine(t *testing.T) {
	defer ResetState()
	ResetState()
	const line = "    DEVELOP 20 PL Beta TR2 Barge\n"
	input_line, readln_buf, input_line_pointer = line, line, len("    DEVELOP 20")
	fix_separator()
	if input_line != line {
		t.Errorf("input_line = %q; want it unchanged", input_line)
	}
	if want := "    DEVELOP 20 PL Beta,TR2 Barge\n"; readln_buf != want {
		t.Errorf("readln_buf = %q; want %q", readln_buf, want)
	}
}

// TestReadlnKeepsWholeLineForParsing checks that readln cuts only the copy it
// returns for logging to 255 bytes, and leaves the whole line, up to the
// 1023 bytes fgets reads, in the buffer the parser reads.
func TestReadlnKeepsWholeLineForParsing(t *testing.T) {
	defer ResetState()
	ResetState()
	t.Chdir(t.TempDir())
	long := "Ally " + strings.Repeat("y", 300) + " tail\n"
	if err := os.WriteFile("long.ord", []byte(long), 0o644); err != nil {
		t.Fatal(err)
	}
	fp := fopen_r("long.ord")
	if fp == nil {
		t.Fatal("fopen_r failed")
	}
	defer fp.fclose()
	got, ok := readln(fp, 256)
	if !ok || got != long[:255] {
		t.Errorf("readln returned %d bytes, ok %v; want the first 255", len(got), ok)
	}
	if readln_buf != long {
		t.Errorf("readln_buf holds %d bytes; want the whole %d-byte line", len(readln_buf), len(long))
	}
}
