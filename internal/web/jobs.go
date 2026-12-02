package web

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/playbymail/fh/internal/cerrs"
	"github.com/playbymail/fh/internal/data/serverdb"
	"github.com/playbymail/fh/internal/engine"
	"github.com/playbymail/fh/internal/model"
)

// The job runner and the job monitor (#98).
//
// Galaxy generation (#86) is the runner's first concrete job kind. Turn
// processing (#95) is still open and is left as a stub (ProcessTurn) that
// records a failed job until #95 wires up the turn-run pipeline.

// ErrTurnRunNotImplemented is returned by jobRunner.ProcessTurn until #95
// wires up turn processing.
const ErrTurnRunNotImplemented = cerrs.Error("turn processing is not implemented yet")

// jobsPageLimit is how many jobs /admin-jobs shows.
const jobsPageLimit = 100

// jobRunner starts, tracks and finishes engine jobs in the store, allowing
// at most one running job per game at a time.
type jobRunner struct {
	st     *serverdb.DB
	mu     sync.Mutex
	active map[int64]int64 // gameID -> jobID
}

// newJobRunner creates a jobRunner on st and marks any jobs left in "running"
// state by a previous server process as failed (#98).
func newJobRunner(st *serverdb.DB) (*jobRunner, error) {
	if _, err := st.FailInterruptedJobs(context.Background(), time.Now()); err != nil {
		return nil, err
	}
	return &jobRunner{st: st, active: map[int64]int64{}}, nil
}

// runJob executes fn as a tracked job for gameID, enforcing one running job
// per game at a time. It records start time, final status (completed or
// failed), duration and any error in the store, and returns the finished job
// record along with any error from fn.
func (r *jobRunner) runJob(ctx context.Context, kind serverdb.JobKind, gameID int64, turnNo int, startedBy int64, fn func(context.Context) error) (*serverdb.Job, error) {
	r.mu.Lock()
	if _, busy := r.active[gameID]; busy {
		r.mu.Unlock()
		return nil, serverdb.ErrGameJobRunning
	}
	start := time.Now()
	id, err := r.st.StartJob(ctx, kind, gameID, turnNo, startedBy, start)
	if err != nil {
		r.mu.Unlock()
		return nil, err
	}
	r.active[gameID] = id
	r.mu.Unlock()

	runErr := func() (err error) {
		defer func() {
			if rec := recover(); rec != nil {
				err = fmt.Errorf("panic: %v", rec)
			}
		}()
		return fn(ctx)
	}()

	r.mu.Lock()
	delete(r.active, gameID)
	r.mu.Unlock()

	status := serverdb.JobCompleted
	errText := ""
	if runErr != nil {
		status = serverdb.JobFailed
		errText = runErr.Error()
	}
	if ferr := r.st.FinishJob(context.Background(), id, status, errText, time.Now(), time.Since(start)); ferr != nil && runErr == nil {
		runErr = ferr
	}
	job, _ := r.st.Job(context.Background(), id)
	return job, runErr
}

// GenerateGalaxy runs galaxy creation and home system template generation for
// gameID's turn 0 as a tracked job (#98, #86).
func (r *jobRunner) GenerateGalaxy(ctx context.Context, gameID, startedBy int64, seed uint64, opts engine.GalaxyOptions) (*model.World, *serverdb.Job, error) {
	var world *model.World
	job, err := r.runJob(ctx, serverdb.JobGenerateGalaxy, gameID, 0, startedBy, func(ctx context.Context) error {
		ws := r.st.WorldStore(gameID, 0)
		eng := engine.New(ws, strconv.FormatInt(gameID, 10)).WithSeed(seed)
		w, err := eng.CreateGalaxy(ctx, opts)
		if err != nil {
			return err
		}
		if err := eng.CreateHomeSystemTemplates(ctx); err != nil {
			return err
		}
		world = w
		return nil
	})
	return world, job, err
}

// ProcessTurn is the turn-run job entry point (#98). Turn processing (#95) is
// still open, so this stub records a failed job until #95 is implemented.
func (r *jobRunner) ProcessTurn(ctx context.Context, gameID int64, turnNo int, startedBy int64) (*serverdb.Job, error) {
	return r.runJob(ctx, serverdb.JobProcessTurn, gameID, turnNo, startedBy, func(ctx context.Context) error {
		return ErrTurnRunNotImplemented
	})
}

// jobRow is one row on /admin-jobs. TurnLink is set only for turn runs of
// games the viewing administrator also manages (#98).
type jobRow struct {
	*serverdb.Job
	TurnLink string
}

// jobsView is the /admin-jobs page.
type jobsView struct {
	Jobs    []jobRow
	Running int
	Failed  int
}

// adminJobs loads /admin-jobs: running and failed jobs first, then recent
// completed ones. A turn run links to its page for the game's gamemasters
// alone; nothing on the page shows game state.
func (s *server) adminJobs(r *http.Request) (any, error) {
	jobs, err := s.st.Jobs(r.Context(), jobsPageLimit)
	if err != nil {
		return nil, err
	}
	running, failed, err := s.st.JobCounts(r.Context())
	if err != nil {
		return nil, err
	}
	managed, err := s.st.ManagedGames(r.Context(), viewer(r).ID)
	if err != nil {
		return nil, err
	}
	manages := make(map[int64]bool, len(managed))
	for _, g := range managed {
		if g.State != serverdb.GameDeleted {
			manages[g.ID] = true
		}
	}
	rows := make([]jobRow, len(jobs))
	for i, j := range jobs {
		row := jobRow{Job: j}
		if j.Kind == serverdb.JobProcessTurn && manages[j.GameID] {
			row.TurnLink = gmPath(j.GameID) + "/process"
		}
		rows[i] = row
	}
	return jobsView{Jobs: rows, Running: running, Failed: failed}, nil
}

// adminOverviewView is the /admin overview page: games summary plus failed
// and running job counts (#98).
type adminOverviewView struct {
	gamesView
	RunningJobs int
	FailedJobs  int
	Failed      []*serverdb.Job
}

// adminOverview loads the /admin page.
func (s *server) adminOverview(r *http.Request) (any, error) {
	games, err := s.st.Games(r.Context())
	if err != nil {
		return nil, err
	}
	running, failed, err := s.st.JobCounts(r.Context())
	if err != nil {
		return nil, err
	}
	var failedList []*serverdb.Job
	if failed > 0 {
		all, err := s.st.Jobs(r.Context(), 20)
		if err != nil {
			return nil, err
		}
		for _, j := range all {
			if j.Status == serverdb.JobFailed {
				failedList = append(failedList, j)
				if len(failedList) == 5 {
					break
				}
			}
		}
	}
	return adminOverviewView{
		gamesView:   newGamesView(games),
		RunningJobs: running,
		FailedJobs:  failed,
		Failed:      failedList,
	}, nil
}

// jobKindLabel returns a human-readable label for a job.
func jobKindLabel(j *serverdb.Job) string {
	switch j.Kind {
	case serverdb.JobGenerateGalaxy:
		return "Generate galaxy"
	case serverdb.JobProcessTurn:
		if j.TurnNo > 0 {
			return fmt.Sprintf("Process turn %d", j.TurnNo)
		}
		return "Process turn"
	default:
		return string(j.Kind)
	}
}

// jobStatusLabel returns a job status as the page shows it.
func jobStatusLabel(st serverdb.JobStatus) string {
	switch st {
	case serverdb.JobRunning:
		return "Running"
	case serverdb.JobCompleted:
		return "Completed"
	case serverdb.JobFailed:
		return "Failed"
	default:
		return string(st)
	}
}

// jobPill returns the pill CSS class for a job status.
func jobPill(st serverdb.JobStatus) string {
	if st == serverdb.JobCompleted {
		return ""
	}
	return "warn"
}

// jobDuration formats a job's duration for /admin-jobs.
func jobDuration(j *serverdb.Job) string {
	if j.Status == serverdb.JobRunning {
		return "Running…"
	}
	if j.Duration < time.Second {
		return fmt.Sprintf("%d ms", j.Duration.Milliseconds())
	}
	if j.Duration < time.Minute {
		return fmt.Sprintf("%.1f s", j.Duration.Seconds())
	}
	mins := int(j.Duration / time.Minute)
	secs := int((j.Duration % time.Minute) / time.Second)
	return fmt.Sprintf("%dm %ds", mins, secs)
}
