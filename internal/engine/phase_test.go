package engine_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/playbymail/fh/internal/data/store"
	"github.com/playbymail/fh/internal/engine"
	"github.com/playbymail/fh/internal/model"
)

// TestRunPhaseUnknown checks that running an unregistered phase is an error
// and leaves the store alone.
func TestRunPhaseUnknown(t *testing.T) {
	st, err := store.NewSQLiteStore(filepath.Join(t.TempDir(), "fh.db"), false)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	eng := engine.New(st, "g")
	err = eng.RunPhase(t.Context(), "no-such-phase", nil)
	if e, ok := errors.AsType[*engine.UnknownPhaseError](err); !ok || e.Name != "no-such-phase" {
		t.Fatalf("RunPhase: got %v, want UnknownPhaseError", err)
	}
}

// TestRunPhasePersists checks that RunPhase hands the phase the stored World
// and the orders, and persists what the phase changed.
func TestRunPhasePersists(t *testing.T) {
	ctx := t.Context()
	st, err := store.NewSQLiteStore(filepath.Join(t.TempDir(), "fh.db"), false)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.CreateGame(ctx, "g", "run phase test"); err != nil {
		t.Fatal(err)
	}
	eng := engine.New(st, "g")
	if err := eng.IngestWorld(ctx, &model.World{Galaxy: model.Galaxy{TurnNumber: 3, Radius: 10}}); err != nil {
		t.Fatal(err)
	}
	var gotOrders []byte
	eng.WithPhase(engine.PhaseFinish, func(_ context.Context, st *engine.PhaseState) error {
		gotOrders = st.Orders[1]
		st.World.Galaxy.TurnNumber++
		return nil
	})
	if err := eng.RunPhase(ctx, engine.PhaseFinish, engine.Orders{1: []byte("START COMBAT\n")}); err != nil {
		t.Fatal(err)
	}
	if string(gotOrders) != "START COMBAT\n" {
		t.Errorf("phase saw orders %q", gotOrders)
	}
	w, err := eng.LoadWorld(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if w.Galaxy.TurnNumber != 4 {
		t.Errorf("turn number after phase = %d, want 4", w.Galaxy.TurnNumber)
	}
}

// TestRunPhaseLogAllBackends checks that what a phase appends to a species
// log persists through every store backend.
func TestRunPhaseLogAllBackends(t *testing.T) {
	ctx := t.Context()
	for _, typ := range []store.StoreType{store.StoreBinary, store.StoreJSON, store.StoreSQLite} {
		t.Run(string(typ), func(t *testing.T) {
			st, err := store.Create(ctx, filepath.Join(t.TempDir(), "game"), store.CreateOptions{ID: "g", Type: typ})
			if err != nil {
				t.Fatal(err)
			}
			defer st.Close()
			eng := engine.New(st, "g")
			w := &model.World{
				Galaxy:  model.Galaxy{TurnNumber: 1, NumSpecies: 1, DNumSpecies: 1, Radius: 10},
				Species: []*model.Species{{ID: 1, Name: "Humans", Log: []byte("Start of turn.\n")}},
			}
			if err := eng.IngestWorld(ctx, w); err != nil {
				t.Fatal(err)
			}
			eng.WithPhase(engine.PhaseCombat, func(_ context.Context, st *engine.PhaseState) error {
				st.World.SpeciesByNumber(1).Logf("Battle at %d %d %d.\n", 1, 2, 3)
				return nil
			})
			if err := eng.RunPhase(ctx, engine.PhaseCombat, nil); err != nil {
				t.Fatal(err)
			}
			got, err := eng.LoadWorld(ctx)
			if err != nil {
				t.Fatal(err)
			}
			const want = "Start of turn.\nBattle at 1 2 3.\n"
			if log := string(got.SpeciesByNumber(1).Log); log != want {
				t.Errorf("log = %q, want %q", log, want)
			}
		})
	}
}
