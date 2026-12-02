package serverdb

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/playbymail/fh/internal/cerrs"
)

// TestGalaxyConfig checks reading, saving, updating, persisting and auditing
// a game's galaxy parameters and master seed (#106).
func TestGalaxyConfig(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, _, p := gamesStore(t)

	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	gameID, err := st.CreateGame(ctx, Game{Name: "Tidepool"}, p.gm, now)
	if err != nil {
		t.Fatal(err)
	}
	g, err := st.Game(ctx, gameID)
	if err != nil {
		t.Fatal(err)
	}

	// Before anything is saved, saved is false and Seed is the game's seed.
	got, saved, err := st.GalaxyConfig(ctx, gameID)
	if err != nil {
		t.Fatal(err)
	}
	if saved {
		t.Errorf("saved = true before SetGalaxyConfig, want false")
	}
	if got.Seed != g.Seed {
		t.Errorf("initial Seed = %d, want %d", got.Seed, g.Seed)
	}

	// Missing game returns cerrs.ErrNotExist.
	if _, _, err := st.GalaxyConfig(ctx, 99999); !errors.Is(err, cerrs.ErrNotExist) {
		t.Errorf("GalaxyConfig(missing) = %v, want ErrNotExist", err)
	}
	if err := st.SetGalaxyConfig(ctx, p.gm, 99999, GalaxyConfig{Species: 8, Stars: 48, Radius: 16, Seed: 42}); !errors.Is(err, cerrs.ErrNotExist) {
		t.Errorf("SetGalaxyConfig(missing) = %v, want ErrNotExist", err)
	}

	// Saving persists parameters, updates game.seed, and records one audit event.
	want := GalaxyConfig{Species: 12, Stars: 108, Radius: 22, LessCrowded: true, Seed: 197721}
	if err := st.SetGalaxyConfig(ctx, p.gm, gameID, want); err != nil {
		t.Fatal(err)
	}
	got, saved, err = st.GalaxyConfig(ctx, gameID)
	if err != nil {
		t.Fatal(err)
	}
	if !saved || got != want {
		t.Errorf("GalaxyConfig = (%+v, %v), want (%+v, true)", got, saved, want)
	}
	g, err = st.Game(ctx, gameID)
	if err != nil {
		t.Fatal(err)
	}
	if g.Seed != want.Seed {
		t.Errorf("Game.Seed = %d, want %d", g.Seed, want.Seed)
	}

	events, err := st.AuditEvents(ctx, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) == 0 || events[0].Action != AuditGameGalaxyConfig || events[0].ActorID != p.gm || events[0].GameID != gameID {
		t.Fatalf("latest audit event = %+v, want AuditGameGalaxyConfig by %d for game %d", events[0], p.gm, gameID)
	}
	beforeCount := len(events)

	// Saving identical values is a no-op and writes no second audit event.
	if err := st.SetGalaxyConfig(ctx, p.gm, gameID, want); err != nil {
		t.Fatal(err)
	}
	events, err = st.AuditEvents(ctx, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != beforeCount {
		t.Errorf("idempotent SetGalaxyConfig wrote an audit event: got %d, want %d", len(events), beforeCount)
	}

	// Updating overwrites the saved row and records a second audit event.
	updated := GalaxyConfig{Species: 15, Stars: 90, Radius: 20, LessCrowded: false, Seed: 9876543210123456789}
	if err := st.SetGalaxyConfig(ctx, p.gm, gameID, updated); err != nil {
		t.Fatal(err)
	}
	got, saved, err = st.GalaxyConfig(ctx, gameID)
	if err != nil {
		t.Fatal(err)
	}
	if !saved || got != updated {
		t.Errorf("GalaxyConfig after update = (%+v, %v), want (%+v, true)", got, saved, updated)
	}
	events, err = st.AuditEvents(ctx, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != beforeCount+1 {
		t.Errorf("audit events after update = %d, want %d", len(events), beforeCount+1)
	}
}

// TestGalaxyConfigSurvivesReopen checks saved galaxy parameters and master seed
// survive closing and reopening the database (#106).
func TestGalaxyConfigSurvivesReopen(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := t.TempDir()

	st, err := Create(dir)
	if err != nil {
		t.Fatal(err)
	}
	gm, err := st.CreateAccount(ctx, NoAccount, Account{Username: "gm", Gamemaster: true}, "pw")
	if err != nil {
		t.Fatal(err)
	}
	gameID, err := st.CreateGame(ctx, Game{Name: "Persistent"}, gm, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	want := GalaxyConfig{Species: 10, Stars: 60, Radius: 18, LessCrowded: true, Seed: 424242}
	if err := st.SetGalaxyConfig(ctx, gm, gameID, want); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	st, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	got, saved, err := st.GalaxyConfig(ctx, gameID)
	if err != nil {
		t.Fatal(err)
	}
	if !saved || got != want {
		t.Errorf("after reopen: GalaxyConfig = (%+v, %v), want (%+v, true)", got, saved, want)
	}
}
