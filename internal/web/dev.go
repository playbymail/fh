package web

import (
	"crypto/rand"
	"errors"
	"net/http"
	"strings"

	"github.com/playbymail/fh/internal/cerrs"
	"github.com/playbymail/fh/internal/data/serverdb"
)

// devLogIn serves GET /__dev/log-me-in/{login}?returnTo=PATH, Amp's
// development sign-in route (docs: "Dev Magic Link Authentication"). It
// exists only when the database is in memory (fh serve --memory); with
// any other database the route is not registered and gives 404.
//
// login is an email if it contains "@", and a username otherwise. The route
// signs the browser in as that account, creating it if there is none: an
// email's account gets the part before "@" as its username. A new account has
// the administrator and gamemaster roles, or, when the request has an admin
// or gm parameter, only the roles set to 1. An existing account keeps its
// roles. It then goes to returnTo if that is a path on this site, else to /.
func (s *server) devLogIn(w http.ResponseWriter, r *http.Request) {
	login := strings.TrimSpace(r.PathValue("login"))
	acct, err := s.st.FindAccount(r.Context(), login)
	if errors.Is(err, cerrs.ErrNotExist) {
		acct, err = s.devCreateAccount(r, login)
	}
	if errors.Is(err, cerrs.ErrExists) || errors.Is(err, serverdb.ErrBadUsername) {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	if err != nil {
		http.Error(w, "dev sign-in failed: "+err.Error(), http.StatusInternalServerError)
		return
	}
	if acct.Disabled {
		http.Error(w, "the account is disabled", http.StatusForbidden)
		return
	}
	if err := s.startSession(w, r, acct); err != nil {
		http.Error(w, "dev sign-in failed", http.StatusInternalServerError)
		return
	}
	to := safeNext(r.URL.Query().Get("returnTo"))
	if to == "" {
		to = "/"
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
}

// devCreateAccount creates the account devLogIn signs in when login has none.
// Its password is random and never shown, so it signs in only through the
// development route.
func (s *server) devCreateAccount(r *http.Request, login string) (*serverdb.Account, error) {
	a := serverdb.Account{Username: login}
	if user, _, ok := strings.Cut(login, "@"); ok {
		a.Username, a.Email = user, login
	}
	q := r.URL.Query()
	if q.Has("admin") || q.Has("gm") {
		a.Administrator, a.Gamemaster = q.Get("admin") == "1", q.Get("gm") == "1"
	} else {
		a.Administrator, a.Gamemaster = true, true
	}
	id, err := s.st.CreateAccount(r.Context(), serverdb.NoAccount, a, rand.Text())
	if err != nil {
		return nil, err
	}
	a.ID = id
	return &a, nil
}
