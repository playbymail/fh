package orders_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/playbymail/fh/internal/engine/orders"
)

func TestScannerTokens(t *testing.T) {
	sc := orders.NewScanner("  12, -3 TR12S Pioneer Two\t SG1 sp Foo ; note\n", 0)
	if v, ok := sc.Value(); !ok || v != 12 {
		t.Fatalf("Value = %d, %v; want 12, true", v, ok)
	}
	if v, ok := sc.Value(); !ok || v != -3 {
		t.Fatalf("Value = %d, %v; want -3, true", v, ok)
	}
	if _, ok := sc.Value(); ok {
		t.Fatal("Value on a word succeeded")
	}
	want := orders.Abbr{Kind: orders.AbbrShip, Index: 17, Tonnage: 12, SubLight: true}
	if a := sc.ClassAbbr(); a != want {
		t.Fatalf("ClassAbbr = %+v; want %+v", a, want)
	}
	if n := sc.Name(); n != "Pioneer Two" {
		t.Fatalf("Name = %q; want %q (a tab ends a name)", n, "Pioneer Two")
	}
	if a := sc.ClassAbbr(); a.Kind != orders.AbbrItem || a.Index != 15 {
		t.Fatalf("ClassAbbr = %+v; want item SG1 (15)", a)
	}
	if a := sc.ClassAbbr(); a.Kind != orders.AbbrSpecies {
		t.Fatalf("ClassAbbr = %+v; want species", a)
	}
	if n := sc.Name(); n != "Foo" {
		t.Fatalf("Name = %q; want %q (a semicolon ends a name)", n, "Foo")
	}
	if sc.Peek() != ';' {
		t.Fatalf("Peek = %q; want the semicolon left unread", sc.Peek())
	}
}

func TestScannerNameLimit(t *testing.T) {
	sc := orders.NewScanner("abcdefghijklmnopqrstuvwxyz0123456789  ,next\n", 0)
	if n := sc.Name(); n != "abcdefghijklmnopqrstuvwxyz01234" {
		t.Errorf("Name = %q; want the first 31 bytes", n)
	}
	if n := sc.Name(); n != "next" {
		t.Errorf("second Name = %q; want %q", n, "next")
	}
}

func TestScannerClassAbbrRejects(t *testing.T) {
	for _, in := range []string{"PLANET x", "DDX", "TR5Q", "Seeker", "x", "#"} {
		if a := orders.NewScanner(in, 0).ClassAbbr(); a.Kind != orders.AbbrUnknown {
			t.Errorf("ClassAbbr(%q) = %+v; want unknown", in, a)
		}
	}
}

func TestNameRef(t *testing.T) {
	tests := []struct {
		in         string
		kind       orders.AbbrKind
		name, bare string
		rest       string
	}{
		{"SP Foo Bar, 5\n", orders.AbbrSpecies, "Foo Bar", "SP Foo Bar", " 5\n"},
		// Not an abbreviation: the word is consumed anyway, so the Name
		// reading is the next argument; the Bare reading is the one a
		// resolver will match.
		{"Seeker, 5\n", orders.AbbrUnknown, "5", "Seeker", ""},
		{"TR1 Seeker\n", orders.AbbrShip, "Seeker", "TR1 Seeker", ""},
		// The readings end at different places when the abbreviation is
		// cut short by a separator.
		{"A,B\n", orders.AbbrUnknown, "B", "A", ""},
	}
	for _, tt := range tests {
		sc := orders.NewScanner(tt.in, 0)
		r := sc.NameRef()
		if r.Abbr.Kind != tt.kind || r.Name != tt.name || r.Bare != tt.bare || sc.Rest() != tt.rest {
			t.Errorf("NameRef(%q) = %+v, rest %q; want kind %d, name %q, bare %q, rest %q",
				tt.in, r, sc.Rest(), tt.kind, tt.name, tt.bare, tt.rest)
		}
		if sc.Pos() != r.NameEnd {
			t.Errorf("NameRef(%q): position %d, want NameEnd %d", tt.in, sc.Pos(), r.NameEnd)
		}
	}
}

func TestFixSeparator(t *testing.T) {
	tests := []struct{ in, want string }{
		// A space before a later ship, planet or species abbreviation.
		{"PL Alpha TR1 Bob\n", "PL Alpha,TR1 Bob\n"},
		// Spaces before digits, the first restored when there are two or four.
		{"TR1 Seeker 7 99 99 99\n", "TR1 Seeker 7,99,99,99\n"},
		{"TR1 Seeker 7 50\n", "TR1 Seeker 7,50\n"},
		{"Seeker 7\n", "Seeker,7\n"},
		// A guess: after the second word when the first is an abbreviation.
		{"PL Alpha Beta\n", "PL Alpha,Beta\n"},
		{"Alpha Beta\n", "Alpha,Beta\n"},
		// Nothing to do.
		{"7 Seeker\n", "7 Seeker\n"},
	}
	for _, tt := range tests {
		sc := orders.NewScanner(tt.in, 0)
		sc.FixSeparator()
		if sc.Line() != tt.want || sc.Pos() != 0 {
			t.Errorf("FixSeparator(%q) = %q at %d; want %q at 0", tt.in, sc.Line(), sc.Pos(), tt.want)
		}
	}
}

const sampleOrders = "From gm@example.com\nSubject: orders\n\n" +
	"; Species 1 orders\n" +
	"MESSAGE SP Bar\nSTART PRE-DEPARTURE in a message is not a section\nzzz\n" +
	"START PRE-DEPARTURE\n" +
	"  Ally SP Foo Bar\n" +
	"Enemy 1\n" +
	"neutral Baz ; comment\n" +
	"\n" +
	"MESSAGE SP Foo\nHello,\n  world.\n ZZZ\n" +
	"Jump TR1 Seeker, 1 2 3\n" +
	"Frobnicate everything\n" +
	"123\n" +
	"Transfer 10 IU PL Alpha, TR1 Seeker\n" +
	"END\n" +
	"START JUMPS\nJump TR1 Seeker, 1 2 3\nEND\n"

func TestParseSection(t *testing.T) {
	o := orders.Parse([]byte(sampleOrders), orders.GrammarFor(orders.SectionPreDeparture))
	if !o.Found {
		t.Fatal("pre-departure section not found")
	}
	var verbs []orders.Verb
	for _, e := range o.Entries {
		verbs = append(verbs, e.Verb)
	}
	wantVerbs := []orders.Verb{orders.Ally, orders.Enemy, orders.Neutral, orders.Message,
		orders.Jump, orders.Undefined, orders.Undefined, orders.Transfer}
	if !slices.Equal(verbs, wantVerbs) {
		t.Fatalf("verbs = %v; want %v", verbs, wantVerbs)
	}
	e := o.Entries
	if e[0].LineNo != 9 || e[0].Line != "  Ally SP Foo Bar\n" {
		t.Errorf("entry 0: line %d %q", e[0].LineNo, e[0].Line)
	}

	if d, ok := e[0].Order.(orders.Declaration); !ok || d.Kind != orders.Ally || d.All || d.Species.Name != "Foo Bar" {
		t.Errorf("ALLY order = %#v", e[0].Order)
	}
	if d, ok := e[1].Order.(orders.Declaration); !ok || d.Kind != orders.Enemy || !d.All {
		t.Errorf("ENEMY order = %#v", e[1].Order)
	}
	if d, ok := e[2].Order.(orders.Declaration); !ok || d.Kind != orders.Neutral || d.Species.Bare != "Baz" {
		t.Errorf("NEUTRAL order = %#v", e[2].Order)
	}
	m, ok := e[3].Order.(orders.MessageOrder)
	if !ok || m.To.Name != "Foo" || m.Unterminated || !slices.Equal(m.Body, []string{"Hello,\n", "  world.\n"}) {
		t.Errorf("MESSAGE order = %#v", e[3].Order)
	}

	// JUMP is not a pre-departure command.
	if ig, ok := errors.AsType[*orders.IgnoredError](e[4].Err); !ok || ig.Log() != "!!! Order ignored:\n!!! Jump TR1 Seeker, 1 2 3\n!!! Invalid pre-departure command.\n" {
		t.Errorf("JUMP entry: err %v", e[4].Err)
	}
	for _, i := range []int{5, 6} {
		if ig, ok := errors.AsType[*orders.IgnoredError](e[i].Err); !ok || ig.Reason != "Unknown or missing command." {
			t.Errorf("entry %d (%q): err %v", i, e[i].Line, e[i].Err)
		}
	}
	// TRANSFER is accepted but has no parser yet: the entry carries only its
	// command, with the arguments ready to scan.
	if e[7].Order != nil || e[7].Err != nil {
		t.Errorf("TRANSFER entry: order %v, err %v", e[7].Order, e[7].Err)
	}
	if v, ok := e[7].Scanner().Value(); !ok || v != 10 {
		t.Errorf("TRANSFER arguments: Value = %d, %v", v, ok)
	}
}

func TestParseSectionVariants(t *testing.T) {
	// Combat does not tell unknown commands apart from invalid ones.
	o := orders.Parse([]byte("START COMBAT\nfrob\nBuild 1 IU\nEND\n"), orders.GrammarFor(orders.SectionCombat))
	for _, e := range o.Entries {
		if ig, ok := errors.AsType[*orders.IgnoredError](e.Err); !ok || ig.Reason != "Invalid combat command." {
			t.Errorf("combat %q: err %v", e.Line, e.Err)
		}
	}
	// A section the jump phase does not read a MESSAGE body in: the body
	// lines are commands.
	o = orders.Parse([]byte("START JUMPS\nMessage SP x\nMove TR1 A, 1 2 3\nZZZ\n"), orders.GrammarFor(orders.SectionJump))
	var verbs []orders.Verb
	for _, e := range o.Entries {
		verbs = append(verbs, e.Verb)
	}
	if want := []orders.Verb{orders.Message, orders.Move, orders.Zzz}; !slices.Equal(verbs, want) {
		t.Errorf("jump verbs = %v; want %v", verbs, want)
	}
	// No such section.
	if o := orders.Parse([]byte(sampleOrders), orders.GrammarFor(orders.SectionProduction)); o.Found || len(o.Entries) != 0 {
		t.Errorf("production: found %v, %d entries", o.Found, len(o.Entries))
	}
	// An unterminated message runs to the end of the file.
	o = orders.Parse([]byte("START POST-ARRIVAL\nMESSAGE SP x\nhi\nEND\n"), orders.GrammarFor(orders.SectionPostArrival))
	if len(o.Entries) != 1 || !o.Entries[0].Order.(orders.MessageOrder).Unterminated {
		t.Errorf("unterminated message: %+v", o.Entries)
	}
}

func TestGrammarFor(t *testing.T) {
	for _, s := range orders.Sections() {
		g := orders.GrammarFor(s)
		if len(g.Verbs) != len(s.Verbs()) {
			t.Errorf("%s: %d verbs, want %d", s, len(g.Verbs), len(s.Verbs()))
		}
		for v, syn := range g.Verbs {
			if syn.Body != (v == orders.Message) {
				t.Errorf("%s %s: Body = %v", s, v, syn.Body)
			}
		}
	}
	g := orders.GrammarFor(orders.SectionPreDeparture)
	delete(g.Verbs, orders.Ally)
	if _, ok := orders.GrammarFor(orders.SectionPreDeparture).Verbs[orders.Ally]; !ok {
		t.Error("changing one grammar changed another")
	}
}

func TestDispatcher(t *testing.T) {
	o := orders.Parse([]byte(sampleOrders), orders.GrammarFor(orders.SectionPreDeparture))
	var log []string
	d := orders.Dispatcher[*[]string]{
		Handlers: map[orders.Verb]orders.Handler[*[]string]{},
		Rejected: func(l *[]string, e orders.Entry) error {
			*l = append(*l, "rejected "+e.Verb.String())
			return nil
		},
	}
	for _, v := range []orders.Verb{orders.Ally, orders.Enemy, orders.Neutral, orders.Message, orders.Transfer} {
		d.Handlers[v] = func(l *[]string, e orders.Entry) error {
			*l = append(*l, e.Verb.String())
			return nil
		}
	}
	if err := d.Run(&log, o); err != nil {
		t.Fatal(err)
	}
	want := []string{"Ally", "Enemy", "Neutral", "Message", "rejected Jump",
		"rejected Undefined", "rejected Undefined", "Transfer"}
	if !slices.Equal(log, want) {
		t.Errorf("dispatch order = %v; want %v", log, want)
	}

	delete(d.Handlers, orders.Transfer)
	err := d.Run(&log, o)
	if uv, ok := errors.AsType[*orders.UnhandledVerbError](err); !ok || uv.Verb != orders.Transfer {
		t.Errorf("Run without a TRANSFER handler: err %v", err)
	}
}

func TestSplitLongAndCRLFLines(t *testing.T) {
	src := "START PRE-DEPARTURE\r\nAlly " + strings.Repeat("a", 300) + "\r\nEND\r\n"
	o := orders.Parse([]byte(src), orders.GrammarFor(orders.SectionPreDeparture))
	if len(o.Entries) != 1 {
		t.Fatalf("entries = %d; want 1", len(o.Entries))
	}
	if l := o.Entries[0].Line; len(l) != 255 || l[len(l)-1] != 'a' {
		t.Errorf("long line: %d bytes, ends %q; want 255 bytes, newline cut off", len(l), l[len(l)-1])
	}
}

// TestLongLineParsedPastLogLimit checks the two views of a line longer than
// 255 bytes: Line, which messages quote, is cut to 255 bytes, but the scanner
// reads the whole line, as the C engine does (#68).
func TestLongLineParsedPastLogLimit(t *testing.T) {
	src := "START PRE-DEPARTURE\nAlly " + strings.Repeat(" ", 300) + "SP Foo\nEND\n"
	o := orders.Parse([]byte(src), orders.GrammarFor(orders.SectionPreDeparture))
	if len(o.Entries) != 1 {
		t.Fatalf("entries = %d; want 1", len(o.Entries))
	}
	e := o.Entries[0]
	if len(e.Line) != 255 {
		t.Errorf("Line is %d bytes; want 255", len(e.Line))
	}
	if ref := e.Scanner().NameRef(); ref.Name != "Foo" {
		t.Errorf("scanner read name %q past byte 255; want Foo", ref.Name)
	}
}

// TestFixSeparatorLeavesCommandLine checks that the comma FixSeparator
// inserts stays in the scanner's copy: Command.Line, which "!!! Order
// ignored" messages quote, keeps the order as written (#68).
func TestFixSeparatorLeavesCommandLine(t *testing.T) {
	src := "START PRODUCTION\n    DEVELOP 20 PL Beta TR2 Barge\nEND\n"
	o := orders.Parse([]byte(src), orders.GrammarFor(orders.SectionProduction))
	if len(o.Entries) != 1 {
		t.Fatalf("entries = %d; want 1", len(o.Entries))
	}
	e := o.Entries[0]
	sc := e.Scanner()
	if _, ok := sc.Value(); !ok {
		t.Fatal("no count")
	}
	sc.FixSeparator()
	if want := "    DEVELOP 20 PL Beta,TR2 Barge\n"; sc.Line() != want {
		t.Errorf("scanner line = %q; want %q", sc.Line(), want)
	}
	if want := "    DEVELOP 20 PL Beta TR2 Barge\n"; e.Line != want {
		t.Errorf("Command.Line = %q; want %q", e.Line, want)
	}
}
