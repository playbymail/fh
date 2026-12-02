package serverdb

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/playbymail/fh/internal/cerrs"
)

// TestPlayerStateMachine exhaustively checks every allowed and disallowed
// transition in playerStateChanges (#85).
func TestPlayerStateMachine(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	// Reachable path from invited to each source state.
	pathTo := map[PlayerState][]PlayerState{
		PlayerInvited:     {},
		PlayerAccepted:    {PlayerAccepted},
		PlayerConfiguring: {PlayerAccepted, PlayerConfiguring},
		PlayerReady:       {PlayerAccepted, PlayerReady},
		PlayerActive:      {PlayerAccepted, PlayerReady, PlayerActive},
		PlayerInactive:    {PlayerAccepted, PlayerReady, PlayerActive, PlayerInactive},
		PlayerWithdrawn:   {PlayerAccepted, PlayerWithdrawn},
		PlayerDeclined:    {PlayerDeclined},
		PlayerRevoked:     {PlayerRevoked},
	}

	for _, from := range PlayerStates() {
		for _, to := range PlayerStates() {
			wantAllowed := from.CanBecome(to)
			t.Run(string(from)+"_to_"+string(to), func(t *testing.T) {
				st, _, p := gamesStore(t)
				now := time.Now()
				gameID, err := st.CreateGame(ctx, Game{Name: "G"}, p.gm, now)
				if err != nil {
					t.Fatal(err)
				}
				if err := st.SetGameState(ctx, p.gm, gameID, GameRecruiting); err != nil {
					t.Fatal(err)
				}
				spID, err := st.InvitePlayer(ctx, p.gm, gameID, p.player, now)
				if err != nil {
					t.Fatal(err)
				}
				for _, step := range pathTo[from] {
					if err := st.SetPlayerState(ctx, p.gm, gameID, spID, step); err != nil {
						t.Fatalf("setup step %s: %v", step, err)
					}
				}
				err = st.SetPlayerState(ctx, p.gm, gameID, spID, to)
				if wantAllowed && err != nil {
					t.Errorf("%s -> %s failed: %v, want allowed", from, to, err)
				}
				if !wantAllowed && !errors.Is(err, ErrPlayerStateChange) {
					t.Errorf("%s -> %s = %v, want ErrPlayerStateChange", from, to, err)
				}
			})
		}
	}
}

// TestPlayerRulesAndInvitations checks invitations, one species per account
// per game, manager-cannot-play, accept/decline/revoke, and transfer (#85).
func TestPlayerRulesAndInvitations(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, _, p := gamesStore(t)
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

	gameID, err := st.CreateGame(ctx, Game{Name: "Tidepool"}, p.gm, now)
	if err != nil {
		t.Fatal(err)
	}

	// Inviting while in setup (not recruiting) is refused.
	if _, err := st.InvitePlayer(ctx, p.gm, gameID, p.player, now); !errors.Is(err, ErrNotRecruiting) {
		t.Errorf("invite in setup = %v, want ErrNotRecruiting", err)
	}

	if err := st.SetGameState(ctx, p.gm, gameID, GameRecruiting); err != nil {
		t.Fatal(err)
	}

	// A game manager cannot be invited as a player.
	if _, err := st.InvitePlayer(ctx, p.gm, gameID, p.gm, now); !errors.Is(err, ErrGameManagerPlays) {
		t.Errorf("invite manager = %v, want ErrGameManagerPlays", err)
	}

	// Invite p.player.
	sp1, err := st.InvitePlayer(ctx, p.gm, gameID, p.player, now)
	if err != nil {
		t.Fatal(err)
	}

	// A second open invitation for the same account in the same game is refused.
	if _, err := st.InvitePlayer(ctx, p.gm, gameID, p.player, now); !errors.Is(err, ErrAlreadyInGame) {
		t.Errorf("duplicate invite = %v, want ErrAlreadyInGame", err)
	}

	// While invited, p.player cannot open Player pages yet.
	if _, err := st.PlayerInGame(ctx, gameID, p.player); !errors.Is(err, cerrs.ErrNotExist) {
		t.Errorf("PlayerInGame while invited = %v, want ErrNotExist", err)
	}

	// Another account cannot accept p.player's invitation.
	if err := st.AcceptInvitation(ctx, p.other, gameID, sp1); !errors.Is(err, ErrNotInvited) {
		t.Errorf("other accepts player's invite = %v, want ErrNotInvited", err)
	}

	// Accepting is refused if game stops recruiting.
	if err := st.SetGameState(ctx, p.gm, gameID, GameSetup); err != nil {
		t.Fatal(err)
	}
	if err := st.AcceptInvitation(ctx, p.player, gameID, sp1); !errors.Is(err, ErrNotRecruiting) {
		t.Errorf("accept while not recruiting = %v, want ErrNotRecruiting", err)
	}
	if err := st.SetGameState(ctx, p.gm, gameID, GameRecruiting); err != nil {
		t.Fatal(err)
	}

	// AccountInvitations lists the open invitation.
	invs, err := st.AccountInvitations(ctx, p.player)
	if err != nil || len(invs) != 1 || invs[0].SpeciesID != sp1 {
		t.Fatalf("AccountInvitations = %+v (%v), want 1 invitation for sp %d", invs, err, sp1)
	}

	// Accept transitions to accepted, removes from invitations, grants Player
	// page access, and adds to PlayedGames.
	if err := st.AcceptInvitation(ctx, p.player, gameID, sp1); err != nil {
		t.Fatal(err)
	}
	if invs, _ := st.AccountInvitations(ctx, p.player); len(invs) != 0 {
		t.Errorf("invitations after accept = %d, want 0", len(invs))
	}
	gp, err := st.PlayerInGame(ctx, gameID, p.player)
	if err != nil || gp.SpeciesID != sp1 || gp.State != PlayerAccepted {
		t.Fatalf("PlayerInGame after accept = %+v (%v)", gp, err)
	}
	played, err := st.PlayedGames(ctx, p.player)
	if err != nil || len(played) != 1 || played[0].Game.ID != gameID {
		t.Fatalf("PlayedGames = %+v (%v)", played, err)
	}

	// A second species for the same account is still refused.
	if _, err := st.InvitePlayer(ctx, p.gm, gameID, p.player, now); !errors.Is(err, ErrAlreadyInGame) {
		t.Errorf("second species for player = %v, want ErrAlreadyInGame", err)
	}

	// Move player through ready -> active -> inactive -> transfer to p.other.
	for _, s := range []PlayerState{PlayerReady, PlayerActive, PlayerInactive} {
		if err := st.SetPlayerState(ctx, p.gm, gameID, sp1, s); err != nil {
			t.Fatalf("SetPlayerState(%s): %v", s, err)
		}
	}
	// Cannot transfer to a game manager.
	if err := st.TransferSpecies(ctx, p.gm, gameID, sp1, p.gm); !errors.Is(err, ErrGameManagerPlays) {
		t.Errorf("transfer to manager = %v, want ErrGameManagerPlays", err)
	}
	// Transfer to p.other succeeds and reactivates the species.
	if err := st.TransferSpecies(ctx, p.gm, gameID, sp1, p.other); err != nil {
		t.Fatal(err)
	}
	if _, err := st.PlayerInGame(ctx, gameID, p.player); !errors.Is(err, cerrs.ErrNotExist) {
		t.Errorf("old player still in game after transfer: %v", err)
	}
	gp, err = st.PlayerInGame(ctx, gameID, p.other)
	if err != nil || gp.SpeciesID != sp1 || gp.State != PlayerActive {
		t.Fatalf("new player after transfer = %+v (%v)", gp, err)
	}

	// Invite p.player again and decline; declining frees the slot.
	sp2, err := st.InvitePlayer(ctx, p.gm, gameID, p.player, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.DeclineInvitation(ctx, p.player, gameID, sp2); err != nil {
		t.Fatal(err)
	}
	if _, err := st.InvitePlayer(ctx, p.gm, gameID, p.player, now); err != nil {
		t.Errorf("re-invite after decline failed: %v", err)
	}
}
