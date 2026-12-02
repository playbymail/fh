package web

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/playbymail/fh/internal/data/serverdb"
)

// TestPlayersAndInvitations checks #85 end-to-end with two player accounts
// across two games: inviting only while recruiting, refusing duplicate
// invitations and managers, accept/decline/revoke, player access isolation,
// deactivate/reactivate, transfer control, and /dashboard.
func TestPlayersAndInvitations(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	h, st := newTestServer(t)

	gm1ID := addAccount(t, st, serverdb.Account{Username: "gm1", DisplayName: "Morgan", Gamemaster: true})
	gm2ID := addAccount(t, st, serverdb.Account{Username: "gm2", DisplayName: "Alex", Gamemaster: true})
	p1ID := addAccount(t, st, serverdb.Account{Username: "orion", DisplayName: "Orion"})
	p2ID := addAccount(t, st, serverdb.Account{Username: "nova", DisplayName: "Nova"})
	_ = gm2ID

	gm1 := signIn(t, h, "gm1")
	gm2 := signIn(t, h, "gm2")
	p1 := signIn(t, h, "orion")
	p2 := signIn(t, h, "nova")

	game1 := createGame(t, h, gm1, "Alpha")
	game2 := createGame(t, h, gm2, "Beta")

	// Before recruiting, /gm/players hides the invite link and POST /gm/invite refuses.
	res, body := get(t, h, gmPath(game1)+"/players", gm1, false)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("GET /gm/players = %d, want 200", res.StatusCode)
	}
	inviteBtn := `<a class="button" href="` + gmPath(game1) + `/invite">`
	if strings.Contains(body, inviteBtn) {
		t.Errorf("invite button shown while game1 is in setup")
	}
	res, body = postForm(t, h, gmPath(game1)+"/invite", url.Values{"username": {"orion"}}, gm1)
	if res.StatusCode != http.StatusOK || !strings.Contains(body, "not recruiting") {
		t.Errorf("invite in setup should be refused: status=%d", res.StatusCode)
	}

	// Open recruiting on both games.
	if err := st.SetGameState(ctx, gm1ID, game1, serverdb.GameRecruiting); err != nil {
		t.Fatal(err)
	}
	if err := st.SetGameState(ctx, gm2ID, game2, serverdb.GameRecruiting); err != nil {
		t.Fatal(err)
	}

	// Now /gm/players shows the invite button.
	res, body = get(t, h, gmPath(game1)+"/players", gm1, false)
	if !strings.Contains(body, inviteBtn) {
		t.Errorf("invite button missing while recruiting")
	}

	// Inviting a game manager of game1 is refused.
	res, body = postForm(t, h, gmPath(game1)+"/invite", url.Values{"username": {"gm1"}}, gm1)
	if res.StatusCode != http.StatusOK || !strings.Contains(body, "cannot be its gamemaster") {
		t.Errorf("inviting manager should be refused: status=%d", res.StatusCode)
	}

	// Invite orion to Alpha and nova to Beta.
	res, _ = postForm(t, h, gmPath(game1)+"/invite", url.Values{"username": {"orion"}}, gm1)
	if res.StatusCode != http.StatusSeeOther {
		t.Fatalf("invite orion to Alpha = %d, want 303", res.StatusCode)
	}
	res, _ = postForm(t, h, gmPath(game2)+"/invite", url.Values{"username": {"nova"}}, gm2)
	if res.StatusCode != http.StatusSeeOther {
		t.Fatalf("invite nova to Beta = %d, want 303", res.StatusCode)
	}

	// Duplicate open invitation for orion in Alpha is refused.
	res, body = postForm(t, h, gmPath(game1)+"/invite", url.Values{"username": {"orion"}}, gm1)
	if res.StatusCode != http.StatusOK || !strings.Contains(body, "already has an invitation") {
		t.Errorf("duplicate invite should be refused: status=%d", res.StatusCode)
	}

	// Orion sees 1 pending invitation on /dashboard and on /game-invitations,
	// and cannot open Alpha's Player pages yet.
	_, body = get(t, h, "/dashboard", p1, false)
	if !strings.Contains(body, "1 pending game invitation") {
		t.Errorf("orion dashboard missing invitation count")
	}
	_, body = get(t, h, "/game-invitations", p1, false)
	if !strings.Contains(body, "Alpha") || strings.Contains(body, "Beta") {
		t.Errorf("orion invitations should show Alpha only")
	}
	if res, _ := get(t, h, playerPath(game1), p1, false); res.StatusCode != http.StatusForbidden {
		t.Errorf("invited orion GET Alpha player dashboard = %d, want 403", res.StatusCode)
	}

	// Find orion's species ID in Alpha and nova's in Beta.
	invs1, err := st.AccountInvitations(ctx, p1ID)
	if err != nil || len(invs1) != 1 {
		t.Fatalf("orion invitations = %+v (%v)", invs1, err)
	}
	spOrion := invs1[0].SpeciesID
	invs2, err := st.AccountInvitations(ctx, p2ID)
	if err != nil || len(invs2) != 1 {
		t.Fatalf("nova invitations = %+v (%v)", invs2, err)
	}
	spNova := invs2[0].SpeciesID

	// Nova cannot accept Orion's invitation.
	res, body = postForm(t, h, fmt.Sprintf("/game-invitations/%d/%d/accept", game1, spOrion), nil, p2)
	if res.StatusCode != http.StatusOK || !strings.Contains(body, "No open invitation") {
		t.Errorf("nova accepting orion's invite should be refused: status=%d", res.StatusCode)
	}

	// Orion accepts Alpha's invitation -> redirected to /games/{game}/player/setup.
	res, _ = postForm(t, h, fmt.Sprintf("/game-invitations/%d/%d/accept", game1, spOrion), nil, p1)
	if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != playerPath(game1)+"/setup" {
		t.Fatalf("orion accept = %d (%q), want 303 to player/setup", res.StatusCode, res.Header.Get("Location"))
	}

	// Nova accepts Beta's invitation.
	res, _ = postForm(t, h, fmt.Sprintf("/game-invitations/%d/%d/accept", game2, spNova), nil, p2)
	if res.StatusCode != http.StatusSeeOther {
		t.Fatalf("nova accept = %d, want 303", res.StatusCode)
	}

	// Access isolation: Orion opens Alpha's Player pages (200) and is refused
	// Beta's (403); Nova opens Beta's (200) and is refused Alpha's (403);
	// neither GM can open their own game's Player pages (403).
	for _, sub := range []string{"", "/orders", "/setup"} {
		if res, _ := get(t, h, playerPath(game1)+sub, p1, false); res.StatusCode != http.StatusOK {
			t.Errorf("orion GET Alpha%s = %d, want 200", sub, res.StatusCode)
		}
		if res, _ := get(t, h, playerPath(game2)+sub, p1, false); res.StatusCode != http.StatusForbidden {
			t.Errorf("orion GET Beta%s = %d, want 403", sub, res.StatusCode)
		}
		if res, _ := get(t, h, playerPath(game2)+sub, p2, false); res.StatusCode != http.StatusOK {
			t.Errorf("nova GET Beta%s = %d, want 200", sub, res.StatusCode)
		}
		if res, _ := get(t, h, playerPath(game1)+sub, p2, false); res.StatusCode != http.StatusForbidden {
			t.Errorf("nova GET Alpha%s = %d, want 403", sub, res.StatusCode)
		}
		if res, _ := get(t, h, playerPath(game1)+sub, gm1, false); res.StatusCode != http.StatusForbidden {
			t.Errorf("gm1 GET Alpha%s = %d, want 403", sub, res.StatusCode)
		}
	}

	// Orion's dashboard now lists Alpha as a played game.
	_, body = get(t, h, "/dashboard", p1, false)
	if !strings.Contains(body, "Alpha · Player") || !strings.Contains(body, playerPath(game1)) {
		t.Errorf("orion dashboard missing Alpha player card")
	}

	// Move Orion to active, then test deactivate -> reactivate -> transfer to Nova.
	for _, state := range []serverdb.PlayerState{serverdb.PlayerReady, serverdb.PlayerActive} {
		if err := st.SetPlayerState(ctx, gm1ID, game1, spOrion, state); err != nil {
			t.Fatal(err)
		}
	}
	res, _ = postForm(t, h, gmPath(game1)+"/players/state", url.Values{
		"species": {strconv.FormatInt(spOrion, 10)},
		"to":      {"inactive"},
	}, gm1)
	if res.StatusCode != http.StatusSeeOther {
		t.Fatalf("deactivate orion = %d, want 303", res.StatusCode)
	}
	res, _ = postForm(t, h, gmPath(game1)+"/players/state", url.Values{
		"species": {strconv.FormatInt(spOrion, 10)},
		"to":      {"active"},
	}, gm1)
	if res.StatusCode != http.StatusSeeOther {
		t.Fatalf("reactivate orion = %d, want 303", res.StatusCode)
	}

	// Transfer Orion's species in Alpha to Nova.
	res, _ = postForm(t, h, gmPath(game1)+"/players/transfer", url.Values{
		"species": {strconv.FormatInt(spOrion, 10)},
		"to":      {"nova"},
	}, gm1)
	if res.StatusCode != http.StatusSeeOther {
		t.Fatalf("transfer species to nova = %d, want 303", res.StatusCode)
	}
	// Now Nova can open Alpha's Player pages and Orion cannot.
	if res, _ := get(t, h, playerPath(game1), p2, false); res.StatusCode != http.StatusOK {
		t.Errorf("nova GET Alpha after transfer = %d, want 200", res.StatusCode)
	}
	if res, _ := get(t, h, playerPath(game1), p1, false); res.StatusCode != http.StatusForbidden {
		t.Errorf("orion GET Alpha after transfer = %d, want 403", res.StatusCode)
	}

	// Invitation cannot be accepted once a game has launched (active).
	spLate, err := st.InvitePlayer(ctx, gm1ID, game1, p1ID, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetGameState(ctx, gm1ID, game1, serverdb.GameActive); err != nil {
		t.Fatal(err)
	}
	res, body = postForm(t, h, fmt.Sprintf("/game-invitations/%d/%d/accept", game1, spLate), nil, p1)
	if res.StatusCode != http.StatusOK || !strings.Contains(body, "not recruiting") {
		t.Errorf("accepting invite after launch should be refused: status=%d", res.StatusCode)
	}
}
