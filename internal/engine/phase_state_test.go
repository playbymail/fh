package engine_test

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/playbymail/fh/internal/engine"
	"github.com/playbymail/fh/internal/engine/rng"
	"github.com/playbymail/fh/internal/model"
)

// TestPhasesMatchFhcState checks the phases' state, not just their reports:
// after fh runs a phase from fhc's pre-phase snapshot, every species, colony
// and ship equals fhc's post-phase snapshot. Later phases read state the
// reports do not show, such as where a withdrawing ship jumps to, which
// colonies are besieged, and where a transport loaded its colonists.
func TestPhasesMatchFhcState(t *testing.T) {
	phasesRoot(t)
	for _, run := range phaseRuns() {
		for _, phase := range []string{engine.PhaseCombat, engine.PhasePreDeparture, engine.PhaseStrike} {
			h := newHarness(t, run, nil)
			h.ingestPre(phase)
			h.runPhase(phase)
			got, err := h.eng.LoadWorld(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			want, err := engine.LoadWorldFromDir(h.snapshot("post", phase))
			if err != nil {
				t.Fatal(err)
			}
			label := run.dir + " " + phase
			if d := systemsDiff(got.Systems, want.Systems); d != "" {
				t.Errorf("%s: %s", label, d)
			}
			for _, ws := range want.Species {
				gs := got.SpeciesByNumber(ws.ID)
				if d := speciesDiff(gs, ws); d != "" {
					t.Errorf("%s: sp%02d: %s", label, ws.ID, d)
				}
			}
		}
	}
}

// speciesDiff describes the first difference between two species' state,
// leaving out the log, which the report gate checks.
func speciesDiff(got, want *model.Species) string {
	g, w := *got, *want
	g.Log, w.Log = nil, nil
	g.Namplas, w.Namplas = nil, nil
	g.Ships, w.Ships = nil, nil
	if !reflect.DeepEqual(g, w) {
		return "species record differs"
	}
	if len(got.Namplas) != len(want.Namplas) || len(got.Ships) != len(want.Ships) {
		return "colony or ship count differs"
	}
	for i, np := range want.Namplas {
		a, b := *got.Namplas[i], *np
		a.Planet, b.Planet = nil, nil
		if a != b {
			return "colony " + np.Name + " differs"
		}
	}
	for i, sh := range want.Ships {
		if *got.Ships[i] != *sh {
			return "ship " + sh.Name + " differs"
		}
	}
	return ""
}

// systemsDiff describes the first difference between two lists of star
// systems and their planets.
func systemsDiff(got, want []*model.System) string {
	if len(got) != len(want) {
		return "system count differs"
	}
	for i, ws := range want {
		g, w := *got[i], *ws
		g.Planets, w.Planets = nil, nil
		if !reflect.DeepEqual(g, w) || len(got[i].Planets) != len(ws.Planets) {
			return fmt.Sprintf("system at %d %d %d differs", ws.X, ws.Y, ws.Z)
		}
		for j, wp := range ws.Planets {
			a, b := *got[i].Planets[j], *wp
			a.System, b.System = nil, nil
			if a != b {
				return fmt.Sprintf("planet %d at %d %d %d differs", wp.Orbit, ws.X, ws.Y, ws.Z)
			}
		}
	}
	return ""
}

// TestPreDepartureTransactions checks the interspecies transactions the
// pre-departure phase records (economic units sent, messages, landing
// requests) against the ones fhc saves in interspecies.dat. The stores keep
// neither transactions nor messages yet, so the phase runs on a World loaded
// from fhc's pre-phase snapshot with that snapshot's transactions and the
// numbers of the messages fhc has stored (m<number>.msg), which a new
// message must not reuse.
func TestPreDepartureTransactions(t *testing.T) {
	root := phasesRoot(t)
	run := engine.DefaultPhases()[engine.PhasePreDeparture]
	recorded := 0
	for _, r := range phaseRuns() {
		h := &harness{t: t, root: root, run: r}
		pre, post := h.snapshot("pre", engine.PhasePreDeparture), h.snapshot("post", engine.PhasePreDeparture)
		w, err := engine.LoadWorldFromDir(pre)
		if err != nil {
			t.Fatal(err)
		}
		w.Transactions = readTransactions(t, pre)
		msgs, err := filepath.Glob(filepath.Join(pre, "m*.msg"))
		if err != nil {
			t.Fatal(err)
		}
		w.Messages = map[int][]string{}
		for _, m := range msgs {
			var n int
			if _, err := fmt.Sscanf(filepath.Base(m), "m%d.msg", &n); err != nil {
				t.Fatal(err)
			}
			w.Messages[n] = nil
		}
		st := &engine.PhaseState{World: w, Orders: h.orders(engine.PhasePreDeparture), Rand: rng.NewAlgorithmM(engine.DefaultSeed)}
		if err := run(t.Context(), st); err != nil {
			t.Fatalf("%s: %v", r.dir, err)
		}
		want := readTransactions(t, post)
		if !reflect.DeepEqual(w.Transactions, want) {
			t.Errorf("%s: transactions differ:\ngot  %+v\nwant %+v", r.dir, w.Transactions, want)
		}
		recorded += len(want) - len(readTransactions(t, pre))
	}
	if recorded == 0 {
		t.Error("no run records a transaction in pre-departure")
	}
}

// readTransactions decodes fhc's interspecies.dat in dir: 148-byte records
// of type, donor, recipient, value, x y z pn, and three number and name
// pairs.
// fhc: get_transaction_data.
func readTransactions(t *testing.T, dir string) []model.Transaction {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "interspecies.dat"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	i32 := func(r []byte) int { return int(int32(binary.LittleEndian.Uint32(r))) }
	i16 := func(r []byte) int { return int(int16(binary.LittleEndian.Uint16(r))) }
	str := func(r []byte) string { return string(r[:bytes.IndexByte(append(r[:40:40], 0), 0)]) }
	var out []model.Transaction
	for ; len(b) >= 148; b = b[148:] {
		out = append(out, model.Transaction{
			Type: i32(b[0:]), Donor: i16(b[4:]), Recipient: i16(b[6:]), Value: i32(b[8:]),
			X: int(b[12]), Y: int(b[13]), Z: int(b[14]), PN: int(b[15]),
			Number1: i32(b[16:]), Name1: str(b[20:]), Number2: i32(b[60:]), Name2: str(b[64:]),
			Number3: i32(b[104:]), Name3: str(b[108:]),
		})
	}
	return out
}
