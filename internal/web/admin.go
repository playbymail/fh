package web

import (
	"net/http"
	"strconv"

	"github.com/playbymail/fh/internal/data/serverdb"
)

// The administrator's pages that show data from the database: the audit log
// (#83).

// auditPageSize is how many events a page of the audit log shows.
const auditPageSize = 50

// auditLabels are the actions of the audit log as its page names them.
var auditLabels = map[serverdb.AuditAction]string{
	serverdb.AuditSignInFailed:       "Failed sign-in",
	serverdb.AuditAccountCreated:     "Created account",
	serverdb.AuditAccountDisabled:    "Disabled account",
	serverdb.AuditAccountReactivated: "Reactivated account",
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
