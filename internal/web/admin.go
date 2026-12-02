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

// The administrator's pages that show data from the database: the audit log
// (#83), and what an administrator does about who runs a game (#84).

// auditPageSize is how many events a page of the audit log shows.
const auditPageSize = 50

// auditLabels are the actions of the audit log as its page names them.
var auditLabels = map[serverdb.AuditAction]string{
	serverdb.AuditSignInFailed:       "Failed sign-in",
	serverdb.AuditAccountCreated:     "Created account",
	serverdb.AuditAccountDisabled:    "Disabled account",
	serverdb.AuditAccountReactivated: "Reactivated account",

	serverdb.AuditGameCreated:             "Created game",
	serverdb.AuditGameRenamed:             "Renamed game",
	serverdb.AuditGameDetails:             "Updated game details",
	serverdb.AuditGameSeed:                "Changed game seed",
	serverdb.AuditGameGalaxyConfig:        "Configured galaxy",
	serverdb.AuditGameOrdersDue:           "Set order deadline",
	serverdb.AuditGameState:               "Changed game state",
	serverdb.AuditGameDeleted:             "Deleted game",
	serverdb.AuditGameRemoved:             "Removed game data",
	serverdb.AuditGamemasterAdded:         "Added gamemaster",
	serverdb.AuditGamemasterRemoved:       "Removed gamemaster",
	serverdb.AuditGameTransferred:         "Transferred game to",
	serverdb.AuditAdministratorJoined:     "Became gamemaster as administrator",
	serverdb.AuditPlayerInvited:           "Invited player",
	serverdb.AuditPlayerInvitationRevoked: "Revoked game invitation",
	serverdb.AuditPlayerState:             "Changed player state",
	serverdb.AuditSpeciesTransferred:      "Transferred species control",
}

// auditLabel returns an action as the audit log's page names it.
func auditLabel(a serverdb.AuditAction) string {
	if label, ok := auditLabels[a]; ok {
		return label
	}
	return string(a)
}

// auditView is a page of the audit log.
type auditView struct {
	Events []*serverdb.AuditEvent // newest first
	Older  int64                  // the event the next page starts before, or 0 on the last page
	Paged  bool                   // the page is not the newest one
}

// auditLog loads a page of the audit log: the newest events, or with
// ?before=ID the events before that one.
func (s *server) auditLog(r *http.Request) (any, error) {
	before, _ := strconv.ParseInt(r.URL.Query().Get("before"), 10, 64)
	if before < 0 {
		before = 0
	}
	events, err := s.st.AuditEvents(r.Context(), before, auditPageSize+1)
	if err != nil {
		return nil, err
	}
	v := auditView{Events: events, Paged: before > 0}
	if len(events) > auditPageSize {
		v.Events = events[:auditPageSize]
		v.Older = v.Events[auditPageSize-1].ID
	}
	return v, nil
}

// joinGame makes the administrator a gamemaster of a game they do not
// manage, after the confirmation on Hosted games. The audit log records it:
// it is the one way the administrator role leads into a game. They then
// reach the game like any of its gamemasters.
func (s *server) joinGame(w http.ResponseWriter, r *http.Request) {
	gameID, err := strconv.ParseInt(r.PathValue("game"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	err = s.st.JoinGameAsAdministrator(r.Context(), viewer(r).ID, gameID, time.Now())
	switch {
	case errors.Is(err, cerrs.ErrNotExist):
		http.NotFound(w, r)
	case errors.Is(err, serverdb.ErrGameManagerPlays):
		v, err := s.hostedGames(r)
		if err != nil {
			http.Error(w, "the page could not be loaded", http.StatusInternalServerError)
			return
		}
		games := v.(gamesView)
		games.Error = sentence(serverdb.ErrGameManagerPlays)
		s.render(w, r, s.pages["admin-games"], games)
	case err != nil:
		http.Error(w, "the game could not be taken over", http.StatusInternalServerError)
	default:
		redirect(w, r, gmPath(gameID))
	}
}

// gamemastersView is the Gamemasters page: the accounts with the gamemaster
// role with how many games each manages, and who runs each game.
type gamemastersView struct {
	Gamemasters []serverdb.Gamemaster
	Games       []*serverdb.Game // every game that is not deleted
	Error       string           // why the last transfer was refused
}

// gamemasters loads the Gamemasters page. Granting and revoking the role is
// #82's; this is the games each account manages and the transfers (#84).
func (s *server) gamemasters(r *http.Request) (any, error) {
	gms, err := s.st.Gamemasters(r.Context())
	if err != nil {
		return nil, err
	}
	games, err := s.st.Games(r.Context())
	if err != nil {
		return nil, err
	}
	return gamemastersView{Gamemasters: gms, Games: newGamesView(games).Games}, nil
}

// transferGame passes a game from one of its gamemasters to another account
// with the gamemaster role, named by username. One message covers every
// account that cannot take a game.
func (s *server) transferGame(w http.ResponseWriter, r *http.Request) {
	refuse := func(why string) {
		v, err := s.gamemasters(r)
		if err != nil {
			http.Error(w, "the page could not be loaded", http.StatusInternalServerError)
			return
		}
		view := v.(gamemastersView)
		view.Error = why
		s.render(w, r, s.pages["admin-gms"], view)
	}
	gameID, err1 := strconv.ParseInt(r.PostFormValue("game"), 10, 64)
	fromID, err2 := strconv.ParseInt(r.PostFormValue("from"), 10, 64)
	if err1 != nil || err2 != nil {
		refuse("That account is not a gamemaster of that game.")
		return
	}
	to, err := s.st.FindAccount(r.Context(), strings.TrimSpace(r.PostFormValue("to")))
	if err == nil && (to.Disabled || !to.Gamemaster) {
		err = cerrs.ErrNotExist
	}
	if errors.Is(err, cerrs.ErrNotExist) {
		refuse("No account with the gamemaster role has that username.")
		return
	}
	if err == nil {
		err = s.st.TransferGame(r.Context(), viewer(r).ID, gameID, fromID, to.ID, time.Now())
	}
	switch {
	case errors.Is(err, cerrs.ErrNotExist):
		refuse("That account is not a gamemaster of that game.")
	case errors.Is(err, serverdb.ErrGameManagerPlays):
		refuse(sentence(err))
	case err != nil:
		http.Error(w, "the game could not be transferred", http.StatusInternalServerError)
	default:
		redirect(w, r, "/admin-gms")
	}
}
