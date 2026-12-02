package web

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/playbymail/fh/internal/cerrs"
	"github.com/playbymail/fh/internal/data/serverdb"
)

// Players in a game: invitations, player states, roster, transfer control,
// and the player's dashboard (#85).

// myGamesView is /dashboard (My games): games managed, games played, and
// pending game invitations (#85, #84).
type myGamesView struct {
	Games       []*serverdb.Game       // games the account manages (not deleted)
	Played      []*serverdb.PlayedGame // games the account plays in (not deleted)
	Invitations int                    // count of open game invitations
}

// dashboard loads /dashboard.
func (s *server) dashboard(r *http.Request) (any, error) {
	id := viewer(r).ID
	managed, err := s.st.ManagedGames(r.Context(), id)
	if err != nil {
		return nil, err
	}
	played, err := s.st.PlayedGames(r.Context(), id)
	if err != nil {
		return nil, err
	}
	invs, err := s.st.AccountInvitations(r.Context(), id)
	if err != nil {
		return nil, err
	}
	return myGamesView{
		Games:       newGamesView(managed).Games,
		Played:      played,
		Invitations: len(invs),
	}, nil
}

// gmPlayersView is /games/{game}/gm/players (#85).
type gmPlayersView struct {
	Players    []*serverdb.GamePlayer
	Recruiting bool
	Notice     string
	Error      string
}

// gmPlayers loads /games/{game}/gm/players.
func (s *server) gmPlayers(r *http.Request) (any, error) {
	g := gameOf(r)
	players, err := s.st.GamePlayers(r.Context(), g.ID)
	if err != nil {
		return nil, err
	}
	return gmPlayersView{
		Players:    players,
		Recruiting: g.State == serverdb.GameRecruiting && g.HasOpenTurn && g.OpenTurn == 0,
	}, nil
}

// gmInviteView is /games/{game}/gm/invite (#85).
type gmInviteView struct {
	Username   string
	Recruiting bool
	Invited    string
	Error      string
}

// gmInvite loads /games/{game}/gm/invite.
func (s *server) gmInvite(r *http.Request) (any, error) {
	g := gameOf(r)
	return gmInviteView{
		Recruiting: g.State == serverdb.GameRecruiting && g.HasOpenTurn && g.OpenTurn == 0,
		Invited:    r.URL.Query().Get("invited"),
	}, nil
}

// invitePlayer handles POST /games/{game}/gm/invite: invites an existing
// account by username while the game is recruiting in turn 0 (#85).
func (s *server) invitePlayer(w http.ResponseWriter, r *http.Request) {
	g := gameOf(r)
	username := strings.TrimSpace(r.PostFormValue("username"))
	recruiting := g.State == serverdb.GameRecruiting && g.HasOpenTurn && g.OpenTurn == 0
	refuse := func(why string) {
		s.render(w, r, s.pages["gm-invite"], gmInviteView{
			Username:   username,
			Recruiting: recruiting,
			Error:      why,
		})
	}
	if !recruiting {
		refuse(sentence(serverdb.ErrNotRecruiting))
		return
	}
	acct, err := s.st.FindAccount(r.Context(), username)
	if errors.Is(err, cerrs.ErrNotExist) {
		refuse("No account has that username.")
		return
	}
	if err != nil {
		http.Error(w, "the account could not be looked up", http.StatusInternalServerError)
		return
	}
	_, err = s.st.InvitePlayer(r.Context(), viewer(r).ID, g.ID, acct.ID, time.Now())
	switch {
	case errors.Is(err, serverdb.ErrNotRecruiting),
		errors.Is(err, serverdb.ErrAccountDisabled),
		errors.Is(err, serverdb.ErrGameManagerPlays),
		errors.Is(err, serverdb.ErrAlreadyInGame):
		refuse(sentence(err))
	case err != nil:
		http.Error(w, "the invitation could not be created", http.StatusInternalServerError)
	default:
		redirect(w, r, gmPath(g.ID)+"/invite?invited="+acct.Username)
	}
}

// changePlayerState handles POST /games/{game}/gm/players/state (deactivate /
// reactivate, etc.) (#85).
func (s *server) changePlayerState(w http.ResponseWriter, r *http.Request) {
	g := gameOf(r)
	speciesID, err := strconv.ParseInt(r.PostFormValue("species"), 10, 64)
	to := serverdb.PlayerState(strings.TrimSpace(r.PostFormValue("to")))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	err = s.st.SetPlayerState(r.Context(), viewer(r).ID, g.ID, speciesID, to)
	switch {
	case errors.Is(err, cerrs.ErrNotExist):
		http.NotFound(w, r)
	case errors.Is(err, serverdb.ErrPlayerStateChange):
		v, verr := s.gmPlayers(r)
		if verr != nil {
			http.Error(w, "the roster could not be loaded", http.StatusInternalServerError)
			return
		}
		pv := v.(gmPlayersView)
		pv.Error = sentence(serverdb.ErrPlayerStateChange)
		s.render(w, r, s.pages["gm-players"], pv)
	case err != nil:
		http.Error(w, "the player state could not be changed", http.StatusInternalServerError)
	default:
		redirect(w, r, gmPath(g.ID)+"/players")
	}
}

// revokeInvitation handles POST /games/{game}/gm/players/revoke (#85).
func (s *server) revokeInvitation(w http.ResponseWriter, r *http.Request) {
	g := gameOf(r)
	speciesID, err := strconv.ParseInt(r.PostFormValue("species"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	err = s.st.SetPlayerState(r.Context(), viewer(r).ID, g.ID, speciesID, serverdb.PlayerRevoked)
	switch {
	case errors.Is(err, cerrs.ErrNotExist):
		http.NotFound(w, r)
	case errors.Is(err, serverdb.ErrPlayerStateChange):
		v, verr := s.gmPlayers(r)
		if verr != nil {
			http.Error(w, "the roster could not be loaded", http.StatusInternalServerError)
			return
		}
		pv := v.(gmPlayersView)
		pv.Error = sentence(serverdb.ErrPlayerStateChange)
		s.render(w, r, s.pages["gm-players"], pv)
	case err != nil:
		http.Error(w, "the invitation could not be revoked", http.StatusInternalServerError)
	default:
		redirect(w, r, gmPath(g.ID)+"/players")
	}
}

// transferSpecies handles POST /games/{game}/gm/players/transfer: passes
// control of a species to another account by username (#85).
func (s *server) transferSpecies(w http.ResponseWriter, r *http.Request) {
	g := gameOf(r)
	refuse := func(why string) {
		v, verr := s.gmPlayers(r)
		if verr != nil {
			http.Error(w, "the roster could not be loaded", http.StatusInternalServerError)
			return
		}
		pv := v.(gmPlayersView)
		pv.Error = why
		s.render(w, r, s.pages["gm-players"], pv)
	}
	speciesID, err := strconv.ParseInt(r.PostFormValue("species"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	username := strings.TrimSpace(r.PostFormValue("to"))
	acct, err := s.st.FindAccount(r.Context(), username)
	if errors.Is(err, cerrs.ErrNotExist) {
		refuse("No account has that username.")
		return
	}
	if err != nil {
		http.Error(w, "the account could not be looked up", http.StatusInternalServerError)
		return
	}
	err = s.st.TransferSpecies(r.Context(), viewer(r).ID, g.ID, speciesID, acct.ID)
	switch {
	case errors.Is(err, cerrs.ErrNotExist):
		http.NotFound(w, r)
	case errors.Is(err, serverdb.ErrAccountDisabled),
		errors.Is(err, serverdb.ErrGameManagerPlays),
		errors.Is(err, serverdb.ErrAlreadyInGame),
		errors.Is(err, serverdb.ErrPlayerStateChange):
		refuse(sentence(err))
	case err != nil:
		http.Error(w, "the species could not be transferred", http.StatusInternalServerError)
	default:
		redirect(w, r, gmPath(g.ID)+"/players")
	}
}

// invitationsView is /game-invitations (#85).
type invitationsView struct {
	Invitations []*serverdb.GameInvitation
	Error       string
}

// gameInvitations loads /game-invitations for the signed-in account.
func (s *server) gameInvitations(r *http.Request) (any, error) {
	invs, err := s.st.AccountInvitations(r.Context(), viewer(r).ID)
	if err != nil {
		return nil, err
	}
	return invitationsView{Invitations: invs}, nil
}

// acceptInvitation handles POST /game-invitations/{game}/{species}/accept (#85).
func (s *server) acceptInvitation(w http.ResponseWriter, r *http.Request) {
	gameID, err1 := strconv.ParseInt(r.PathValue("game"), 10, 64)
	speciesID, err2 := strconv.ParseInt(r.PathValue("species"), 10, 64)
	if err1 != nil || err2 != nil {
		http.NotFound(w, r)
		return
	}
	err := s.st.AcceptInvitation(r.Context(), viewer(r).ID, gameID, speciesID)
	switch {
	case errors.Is(err, serverdb.ErrNotInvited),
		errors.Is(err, serverdb.ErrNotRecruiting),
		errors.Is(err, serverdb.ErrGameManagerPlays):
		v, verr := s.gameInvitations(r)
		if verr != nil {
			http.Error(w, "the invitations could not be loaded", http.StatusInternalServerError)
			return
		}
		iv := v.(invitationsView)
		iv.Error = sentence(err)
		s.render(w, r, s.pages["game-invitations"], iv)
	case err != nil:
		http.Error(w, "the invitation could not be accepted", http.StatusInternalServerError)
	default:
		redirect(w, r, playerPath(gameID)+"/setup")
	}
}

// declineInvitation handles POST /game-invitations/{game}/{species}/decline (#85).
func (s *server) declineInvitation(w http.ResponseWriter, r *http.Request) {
	gameID, err1 := strconv.ParseInt(r.PathValue("game"), 10, 64)
	speciesID, err2 := strconv.ParseInt(r.PathValue("species"), 10, 64)
	if err1 != nil || err2 != nil {
		http.NotFound(w, r)
		return
	}
	err := s.st.DeclineInvitation(r.Context(), viewer(r).ID, gameID, speciesID)
	switch {
	case errors.Is(err, serverdb.ErrNotInvited), errors.Is(err, serverdb.ErrPlayerStateChange):
		v, verr := s.gameInvitations(r)
		if verr != nil {
			http.Error(w, "the invitations could not be loaded", http.StatusInternalServerError)
			return
		}
		iv := v.(invitationsView)
		iv.Error = sentence(err)
		s.render(w, r, s.pages["game-invitations"], iv)
	case err != nil:
		http.Error(w, "the invitation could not be declined", http.StatusInternalServerError)
	default:
		redirect(w, r, "/game-invitations")
	}
}

// playerPill returns the CSS pill class for a player state.
func playerPill(st serverdb.PlayerState) string {
	switch st {
	case serverdb.PlayerActive, serverdb.PlayerReady:
		return ""
	default:
		return "warn"
	}
}
