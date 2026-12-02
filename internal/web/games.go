package web

import (
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/playbymail/fh/internal/cerrs"
	"github.com/playbymail/fh/internal/data/serverdb"
)

// The pages of games in the store (#84): the lists of games, creating one,
// a game's dashboard and its settings. They read the game registry
// (serverdb.Game), never a game's world.

// views are the pages that show data from the database, with what loads it.
// Every other page still holds its mockup's data.
var views = map[string]func(*server, *http.Request) (any, error){
	"dashboard":        (*server).dashboard,
	"game-invitations": (*server).gameInvitations,
	"gm-games":         (*server).managedGames,
	"gm-create":        func(*server, *http.Request) (any, error) { return createForm{}, nil },
	"admin":            (*server).adminOverview,
	"admin-games":      (*server).hostedGames,
	"admin-jobs":       (*server).adminJobs,
	"sitemap":          (*server).sitemap,
	"gm":               (*server).gameDashboard,
	"gm-config":        (*server).gmConfig,
	"gm-generate":      (*server).gmGenerate,
	"gm-players":       (*server).gmPlayers,
	"gm-invite":        (*server).gmInvite,
	"gm-settings":      func(s *server, r *http.Request) (any, error) { return s.settings(r), nil },
	"admin-audit":      (*server).auditLog,
	"admin-gms":        (*server).gamemasters,
}

// funcs are the functions the page templates call.
var funcs = template.FuncMap{
	"gmPath":         gmPath,
	"playerPath":     playerPath,
	"turnText":       turnText,
	"currentTurn":    currentTurn,
	"gamemasters":    gamemasters,
	"pill":           pillClass,
	"playerPill":     playerPill,
	"auditLabel":     auditLabel,
	"jobKindLabel":   jobKindLabel,
	"jobStatusLabel": jobStatusLabel,
	"jobPill":        jobPill,
	"jobDuration":    jobDuration,
	"day":            func(t time.Time) string { return t.UTC().Format("Jan 2, 2006") },
	"clock":          func(t time.Time) string { return t.UTC().Format("15:04 UTC") },
}

// turnText says where a game is in its turns, labelled by turn number: the
// turn players read and the turn whose orders are being collected.
func turnText(g *serverdb.Game) string {
	switch {
	case g.HasReleasedTurn && g.HasOpenTurn:
		return fmt.Sprintf("Released turn %d · orders for turn %d", g.ReleasedTurn, g.OpenTurn)
	case g.HasReleasedTurn:
		return fmt.Sprintf("Released turn %d", g.ReleasedTurn)
	}
	return fmt.Sprintf("Turn %d", g.OpenTurn)
}

// currentTurn returns the game's current turn: its open turn, or the last
// released one when none is open.
func currentTurn(g *serverdb.Game) int {
	if g.HasOpenTurn {
		return g.OpenTurn
	}
	return g.ReleasedTurn
}

// gamemasters returns the display names of a game's managers.
func gamemasters(g *serverdb.Game) string {
	names := make([]string, len(g.Managers))
	for i, a := range g.Managers {
		names[i] = a.DisplayName
	}
	return strings.Join(names, ", ")
}

// pillClass returns the class that marks a state that is not a running game.
func pillClass(state serverdb.GameState) string {
	if state == serverdb.GameActive {
		return ""
	}
	return "warn"
}

// sentence returns an error's text as a sentence for a page.
func sentence(err error) string {
	text := err.Error()
	r, size := utf8.DecodeRuneInString(text)
	return string(unicode.ToUpper(r)) + text[size:] + "."
}

// gamesView is a list of games.
type gamesView struct {
	Games   []*serverdb.Game // the games, without the deleted ones
	Deleted []*serverdb.Game // deleted games whose rows are still kept
	Remove  *serverdb.Game   // the deleted game whose removal is being confirmed
	Manage  *serverdb.Game   // the game an administrator is confirming they take over
	Active  int              // how many of Games are running
	Error   string           // why the last change was refused
}

// newGamesView sorts games into a gamesView.
func newGamesView(games []*serverdb.Game) gamesView {
	var v gamesView
	for _, g := range games {
		switch g.State {
		case serverdb.GameDeleted:
			v.Deleted = append(v.Deleted, g)
			continue
		case serverdb.GameActive:
			v.Active++
		}
		v.Games = append(v.Games, g)
	}
	return v
}

// managedGames loads the games the viewer manages. With ?remove=ID naming a
// deleted one of them, the page asks to confirm removing it.
func (s *server) managedGames(r *http.Request) (any, error) {
	games, err := s.st.ManagedGames(r.Context(), viewer(r).ID)
	if err != nil {
		return nil, err
	}
	v := newGamesView(games)
	if id := r.URL.Query().Get("remove"); id != "" {
		for _, g := range v.Deleted {
			if strconv.FormatInt(g.ID, 10) == id {
				v.Remove = g
			}
		}
	}
	return v, nil
}

// hostedGames loads every game of the server for the administrator: the
// registry's metadata and nothing of any game's state. With ?manage=ID
// naming a game the administrator does not manage, the page asks to confirm
// taking it over.
func (s *server) hostedGames(r *http.Request) (any, error) {
	games, err := s.st.Games(r.Context())
	if err != nil {
		return nil, err
	}
	v := newGamesView(games)
	if id := r.URL.Query().Get("manage"); r.Method == http.MethodGet && id != "" {
		for _, g := range v.Games {
			if strconv.FormatInt(g.ID, 10) == id && !g.ManagedBy(viewer(r).ID) {
				v.Manage = g
			}
		}
	}
	return v, nil
}

// sitemapGame is a game's pages on the page index.
type sitemapGame struct {
	Name       string
	GM, Player []navItem
}

// sitemap loads the page index's links to the pages of each game the viewer
// manages or plays in, since a game's pages have no address without a game.
func (s *server) sitemap(r *http.Request) (any, error) {
	id := viewer(r).ID
	managed, err := s.st.ManagedGames(r.Context(), id)
	if err != nil {
		return nil, err
	}
	played, err := s.st.PlayedGames(r.Context(), id)
	if err != nil {
		return nil, err
	}
	links := func(ws *workspace, gameID int64) []navItem {
		var out []navItem
		for _, l := range append(append([]navLink{}, ws.Nav...), ws.Details...) {
			out = append(out, navItem{Label: l.Label, Href: s.pages[l.Page].path(gameID)})
		}
		return out
	}
	var out []sitemapGame
	for _, g := range newGamesView(managed).Games {
		out = append(out, sitemapGame{Name: g.Name, GM: links(gameGM, g.ID)})
	}
	for _, pg := range played {
		out = append(out, sitemapGame{Name: pg.Game.Name, Player: links(gamePlayer, pg.Game.ID)})
	}
	return out, nil
}

// createForm is the state of the form that creates a game.
type createForm struct {
	Name, Description, TurnFrequency, HouseRules string
	Error                                        string
}

// createGame creates a game from the form. The game exists as soon as it is
// saved, with the account as its gamemaster, and setup continues from its
// dashboard.
func (s *server) createGame(w http.ResponseWriter, r *http.Request) {
	form := createForm{
		Name:          strings.TrimSpace(r.PostFormValue("name")),
		Description:   strings.TrimSpace(r.PostFormValue("description")),
		TurnFrequency: strings.TrimSpace(r.PostFormValue("turn_frequency")),
		HouseRules:    strings.TrimSpace(r.PostFormValue("house_rules")),
	}
	id, err := s.st.CreateGame(r.Context(), serverdb.Game{
		Name: form.Name, Description: form.Description, TurnFrequency: form.TurnFrequency, HouseRules: form.HouseRules,
	}, viewer(r).ID, time.Now())
	switch {
	case errors.Is(err, serverdb.ErrBadGameName), errors.Is(err, serverdb.ErrGameTextTooLong):
		form.Error = sentence(err)
		s.render(w, r, s.pages["gm-create"], form)
	case err != nil:
		http.Error(w, "the game could not be created", http.StatusInternalServerError)
	default:
		redirect(w, r, gmPath(id))
	}
}

// setupStep is a step of turn 0 on a game's dashboard.
type setupStep struct {
	Label string
	Href  string
	Done  bool
}

// dashboardView is what a game's dashboard shows beside the game itself.
type dashboardView struct {
	Steps    []setupStep // the steps of setup, during turn 0
	Next     *setupStep  // the next unfinished step
	NextNote string      // what to do next when it is not a step of setup
}

// gameDashboard loads a game's dashboard: during turn 0 the steps of setup,
// as far as the registry can tell which are done, and the next of them. The
// issues that add each step (#85, #86, #87) sharpen what "done" means.
func (s *server) gameDashboard(r *http.Request) (any, error) {
	g := gameOf(r)
	gm := gmPath(g.ID)
	var v dashboardView
	switch g.State {
	case serverdb.GameSetup, serverdb.GameRecruiting:
		v.Steps = []setupStep{
			{Label: "Game identity", Href: gm + "/settings", Done: true},
			{Label: "Configure and generate the galaxy", Href: gm + "/config", Done: g.HasGalaxy},
			{Label: "Recruit players and initialize species", Href: gm + "/players", Done: g.Species > 0},
			{Label: "Review initial conditions and launch", Href: gm + "/launch"},
		}
		for i := range v.Steps {
			if !v.Steps[i].Done {
				v.Next = &v.Steps[i]
				break
			}
		}
	case serverdb.GamePaused:
		v.NextNote = "The game is paused: players can read but not submit orders. Resume it from Game settings."
	}
	return v, nil
}

// lifecycleAction is a change of state a gamemaster makes from the game's
// settings.
type lifecycleAction struct {
	To     serverdb.GameState
	Label  string
	Effect string // what the confirmation says will happen
	Danger bool
}

// lifecycle are the changes of state the settings page can make, by the
// state they lead to. Which of them a game offers is the table of changes'
// business (serverdb.GameState.CanBecome).
var lifecycle = []lifecycleAction{
	{To: serverdb.GameRecruiting, Label: "Open recruiting", Effect: "Accounts you invite can accept their invitations."},
	{To: serverdb.GameSetup, Label: "Close recruiting", Effect: "No one can accept an invitation until recruiting is opened again."},
	{To: serverdb.GamePaused, Label: "Pause game", Effect: "Players can read but cannot submit orders until the game is resumed."},
	{To: serverdb.GameActive, Label: "Resume game", Effect: "Players can submit orders again."},
	{To: serverdb.GameEnded, Label: "End game", Effect: "No further turns are processed and the game becomes read-only. This cannot be undone."},
	{To: serverdb.GameArchived, Label: "Archive game", Effect: "The game is kept for reading and hidden from players' game lists. This cannot be undone."},
	{To: serverdb.GameDeleted, Label: "Delete game", Effect: "No one will be able to open the game. Its data is kept until you remove it from Managed games.", Danger: true},
}

// isLaunch reports whether a change of state is launching the game, which
// does more than change the state and is not done from the settings (#87).
func isLaunch(from, to serverdb.GameState) bool {
	return from == serverdb.GameRecruiting && to == serverdb.GameActive
}

// dueLayout is the form's layout for the orders deadline, the value of an
// <input type="datetime-local">, read as UTC.
const dueLayout = "2006-01-02T15:04"

// settingsView is the state of a game's settings page.
type settingsView struct {
	Name      string            // the name in the form
	OrdersDue string            // the deadline in the form, in dueLayout
	Username  string            // the account being added as a gamemaster
	Error     string            // why the last change was refused
	Actions   []lifecycleAction // the changes of state the game allows
	Confirm   *lifecycleAction  // the one being confirmed
}

// settings returns the settings page for the request's game as it is. With
// ?confirm=STATE naming a change the game allows, the page asks to confirm
// it.
func (s *server) settings(r *http.Request) settingsView {
	g := gameOf(r)
	v := settingsView{Name: g.Name}
	if !g.OrdersDueAt.IsZero() {
		v.OrdersDue = g.OrdersDueAt.UTC().Format(dueLayout)
	}
	for _, a := range lifecycle {
		if g.State.CanBecome(a.To) && !isLaunch(g.State, a.To) {
			v.Actions = append(v.Actions, a)
		}
	}
	if to := r.URL.Query().Get("confirm"); r.Method == http.MethodGet && to != "" {
		for i := range v.Actions {
			if string(v.Actions[i].To) == to {
				v.Confirm = &v.Actions[i]
			}
		}
	}
	return v
}

// saveSettings renames the game and, while it collects orders, sets or
// clears the deadline of the open turn's orders.
func (s *server) saveSettings(w http.ResponseWriter, r *http.Request) {
	g := gameOf(r)
	v := s.settings(r)
	v.Name = strings.TrimSpace(r.PostFormValue("name"))
	var due time.Time
	if g.CollectsOrders() {
		v.OrdersDue = strings.TrimSpace(r.PostFormValue("orders_due"))
		if v.OrdersDue != "" {
			var err error
			if due, err = time.Parse(dueLayout, v.OrdersDue); err != nil {
				v.Error = "The order deadline must be a date and a time, as in 2026-12-13T18:00."
				s.render(w, r, s.pages["gm-settings"], v)
				return
			}
		}
	}
	err := s.st.RenameGame(r.Context(), viewer(r).ID, g.ID, v.Name)
	if err == nil && g.CollectsOrders() {
		err = s.st.SetOrdersDue(r.Context(), viewer(r).ID, g.ID, due)
	}
	switch {
	case errors.Is(err, serverdb.ErrBadGameName), errors.Is(err, serverdb.ErrNoOrdersTurn):
		v.Error = sentence(err)
		s.render(w, r, s.pages["gm-settings"], v)
	case err != nil:
		http.Error(w, "the settings could not be saved", http.StatusInternalServerError)
	default:
		redirect(w, r, gmPath(g.ID)+"/settings")
	}
}

// changeState makes a change of state the table of changes allows, and
// refuses any other. A deleted game cannot be opened, so deleting goes back
// to the list of games.
func (s *server) changeState(w http.ResponseWriter, r *http.Request) {
	g := gameOf(r)
	to := serverdb.GameState(r.PostFormValue("to"))
	var err error = serverdb.ErrGameStateChange
	if !isLaunch(g.State, to) {
		err = s.st.SetGameState(r.Context(), viewer(r).ID, g.ID, to)
	}
	switch {
	case errors.Is(err, serverdb.ErrGameStateChange):
		v := s.settings(r)
		v.Error = sentence(serverdb.ErrGameStateChange)
		s.render(w, r, s.pages["gm-settings"], v)
	case err != nil:
		http.Error(w, "the game's state could not be changed", http.StatusInternalServerError)
	case to == serverdb.GameDeleted:
		redirect(w, r, s.gamesList(r))
	default:
		redirect(w, r, gmPath(g.ID)+"/settings")
	}
}

// gamesList returns the page that lists the viewer's games: Managed games,
// or the dashboard for an account that manages a game without a server role.
func (s *server) gamesList(r *http.Request) string {
	if allows(viewer(r), gamemaster.Access) {
		return "/gm-games"
	}
	return "/dashboard"
}

// addGamemaster gives another account the right to run the game. The account
// must have the gamemaster role. One message covers every account that
// cannot be added, so the form does not say which usernames exist.
func (s *server) addGamemaster(w http.ResponseWriter, r *http.Request) {
	g := gameOf(r)
	v := s.settings(r)
	v.Username = strings.TrimSpace(r.PostFormValue("username"))
	acct, err := s.st.FindAccount(r.Context(), v.Username)
	if err == nil && (acct.Disabled || !acct.Gamemaster) {
		err = cerrs.ErrNotExist
	}
	if err == nil {
		err = s.st.AddGameManager(r.Context(), viewer(r).ID, g.ID, acct.ID, time.Now())
	}
	switch {
	case errors.Is(err, cerrs.ErrNotExist):
		v.Error = "No account with the gamemaster role has that username."
		s.render(w, r, s.pages["gm-settings"], v)
	case errors.Is(err, serverdb.ErrGameManagerPlays):
		v.Error = sentence(err)
		s.render(w, r, s.pages["gm-settings"], v)
	case err != nil:
		http.Error(w, "the gamemaster could not be added", http.StatusInternalServerError)
	default:
		redirect(w, r, gmPath(g.ID)+"/settings")
	}
}

// removeGamemaster takes the right to run the game from an account. A
// gamemaster who removes themselves has handed the game over and can no
// longer open it.
func (s *server) removeGamemaster(w http.ResponseWriter, r *http.Request) {
	g := gameOf(r)
	accountID, err := strconv.ParseInt(r.PostFormValue("account"), 10, 64)
	if err != nil {
		err = cerrs.ErrNotExist
	} else {
		err = s.st.RemoveGameManager(r.Context(), viewer(r).ID, g.ID, accountID)
	}
	switch {
	case errors.Is(err, cerrs.ErrNotExist):
		v := s.settings(r)
		v.Error = "That account is not a gamemaster of this game."
		s.render(w, r, s.pages["gm-settings"], v)
	case errors.Is(err, serverdb.ErrLastGameManager):
		v := s.settings(r)
		v.Error = sentence(err)
		s.render(w, r, s.pages["gm-settings"], v)
	case err != nil:
		http.Error(w, "the gamemaster could not be removed", http.StatusInternalServerError)
	case accountID == viewer(r).ID:
		redirect(w, r, s.gamesList(r))
	default:
		redirect(w, r, gmPath(g.ID)+"/settings")
	}
}

// removeGame removes the rows of a deleted game: the second, confirmed step
// of deleting it.
func (s *server) removeGame(w http.ResponseWriter, r *http.Request) {
	err := s.st.RemoveGame(r.Context(), viewer(r).ID, gameOf(r).ID)
	switch {
	case errors.Is(err, serverdb.ErrGameNotDeleted):
		http.Error(w, sentence(serverdb.ErrGameNotDeleted), http.StatusConflict)
	case err != nil:
		http.Error(w, "the game could not be removed", http.StatusInternalServerError)
	default:
		redirect(w, r, s.gamesList(r))
	}
}
