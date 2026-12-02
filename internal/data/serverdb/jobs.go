package serverdb

import (
	"context"
	"fmt"
	"time"

	"github.com/playbymail/fh/internal/cerrs"
	"zombiezen.com/go/sqlite"
	"zombiezen.com/go/sqlite/sqlitex"
)

// jobsMigration is migration 6: background engine jobs (#98).
const jobsMigration = `
-- Background engine jobs (#98): galaxy generation (#86) and turn runs (#95).
-- game_id is not a foreign key: like audit_event, a job record outlives a
-- removed game, and game IDs are never reused.
-- kind is "generate-galaxy" or "process-turn".
-- status is "running", "completed" or "failed".
-- turn_no is 0 for galaxy generation, or the turn number for a turn run.
-- duration_ms is 0 while running and set when the job ends.
-- error is empty unless status = 'failed' and never holds game state.
CREATE TABLE job (
  id          INTEGER PRIMARY KEY AUTOINCREMENT,
  kind        TEXT NOT NULL,
  game_id     INTEGER NOT NULL,
  turn_no     INTEGER NOT NULL,
  status      TEXT NOT NULL,
  started_by  INTEGER,
  started_at  TEXT NOT NULL,
  ended_at    TEXT,
  duration_ms INTEGER NOT NULL,
  error       TEXT NOT NULL,
  FOREIGN KEY (started_by) REFERENCES account(id)
);
CREATE INDEX idx_job_game ON job(game_id, id DESC);
CREATE INDEX idx_job_status ON job(status, id DESC);
`

// ErrGameJobRunning is returned when starting a job for a game that already
// has a running job.
const ErrGameJobRunning = cerrs.Error("a job is already running for this game")

// JobKind names what kind of engine work a job runs.
type JobKind string

const (
	JobGenerateGalaxy JobKind = "generate-galaxy"
	JobProcessTurn    JobKind = "process-turn"
)

// JobStatus is where a job is in its life.
type JobStatus string

const (
	JobRunning   JobStatus = "running"
	JobCompleted JobStatus = "completed"
	JobFailed    JobStatus = "failed"
)

// Job is one record of a background engine job (#98).
type Job struct {
	ID        int64
	Kind      JobKind
	GameID    int64
	TurnNo    int
	Status    JobStatus
	StartedBy int64 // account ID, or NoAccount
	StartedAt time.Time
	EndedAt   time.Time
	Duration  time.Duration
	Error     string

	// Joined for /admin-jobs: the game's current name (empty if removed) and
	// the display name of the account that started the job (empty if none).
	Game        string
	StartedName string
}

// StartJob records a new running job for gameID and returns its ID. Only one
// job may run for a game at a time: if the game already has a running job,
// StartJob returns ErrGameJobRunning.
func (s *DB) StartJob(ctx context.Context, kind JobKind, gameID int64, turnNo int, startedBy int64, now time.Time) (id int64, err error) {
	conn, err := s.pool.Take(ctx)
	if err != nil {
		return 0, err
	}
	defer s.pool.Put(conn)
	endFn, err := sqlitex.ImmediateTransaction(conn)
	if err != nil {
		return 0, err
	}
	defer endFn(&err)

	running := false
	err = sqlitex.Execute(conn, `SELECT 1 FROM job WHERE game_id = ? AND status = ? LIMIT 1`, &sqlitex.ExecOptions{
		Args:       []any{gameID, string(JobRunning)},
		ResultFunc: func(stmt *sqlite.Stmt) error { running = true; return nil },
	})
	if err != nil {
		return 0, err
	}
	if running {
		return 0, ErrGameJobRunning
	}

	var actor any
	if startedBy != NoAccount {
		actor = startedBy
	}
	err = sqlitex.Execute(conn, `
		INSERT INTO job (kind, game_id, turn_no, status, started_by, started_at, duration_ms, error)
		VALUES (?, ?, ?, ?, ?, ?, 0, '')
	`, &sqlitex.ExecOptions{Args: []any{
		string(kind), gameID, turnNo, string(JobRunning), actor, dbTime(now),
	}})
	if err != nil {
		return 0, err
	}
	return conn.LastInsertRowID(), nil
}

// FinishJob records the final status, end time, duration and error text of a
// job.
func (s *DB) FinishJob(ctx context.Context, id int64, status JobStatus, errText string, endedAt time.Time, duration time.Duration) (err error) {
	conn, err := s.pool.Take(ctx)
	if err != nil {
		return err
	}
	defer s.pool.Put(conn)

	ms := duration.Milliseconds()
	if ms < 0 {
		ms = 0
	}
	return sqlitex.Execute(conn, `
		UPDATE job SET status = ?, ended_at = ?, duration_ms = ?, error = ?
		WHERE id = ?
	`, &sqlitex.ExecOptions{Args: []any{string(status), dbTime(endedAt), ms, errText, id}})
}

// FailInterruptedJobs marks every job still in status "running" as failed,
// for recovery on server startup (#98). It returns how many jobs were marked.
func (s *DB) FailInterruptedJobs(ctx context.Context, now time.Time) (count int, err error) {
	conn, err := s.pool.Take(ctx)
	if err != nil {
		return 0, err
	}
	defer s.pool.Put(conn)
	endFn, err := sqlitex.ImmediateTransaction(conn)
	if err != nil {
		return 0, err
	}
	defer endFn(&err)

	type stuck struct {
		id        int64
		startedAt time.Time
	}
	var list []stuck
	err = sqlitex.Execute(conn, `SELECT id, started_at FROM job WHERE status = ?`, &sqlitex.ExecOptions{
		Args: []any{string(JobRunning)},
		ResultFunc: func(stmt *sqlite.Stmt) error {
			t, _ := time.Parse(time.RFC3339, stmt.ColumnText(1))
			list = append(list, stuck{id: stmt.ColumnInt64(0), startedAt: t})
			return nil
		},
	})
	if err != nil {
		return 0, err
	}
	for _, j := range list {
		ms := int64(0)
		if !j.startedAt.IsZero() && now.After(j.startedAt) {
			ms = now.Sub(j.startedAt).Milliseconds()
		}
		err = sqlitex.Execute(conn, `
			UPDATE job SET status = ?, ended_at = ?, duration_ms = ?, error = ?
			WHERE id = ?
		`, &sqlitex.ExecOptions{Args: []any{
			string(JobFailed), dbTime(now), ms, "interrupted by server restart", j.id,
		}})
		if err != nil {
			return 0, err
		}
	}
	return len(list), nil
}

// scanJob reads one job row from the standard job SELECT.
func scanJob(stmt *sqlite.Stmt) *Job {
	j := &Job{
		ID:          stmt.ColumnInt64(0),
		Kind:        JobKind(stmt.ColumnText(1)),
		GameID:      stmt.ColumnInt64(2),
		TurnNo:      stmt.ColumnInt(3),
		Status:      JobStatus(stmt.ColumnText(4)),
		StartedBy:   stmt.ColumnInt64(5),
		StartedName: stmt.ColumnText(6),
		Game:        stmt.ColumnText(7),
		Duration:    time.Duration(stmt.ColumnInt64(10)) * time.Millisecond,
		Error:       stmt.ColumnText(11),
	}
	j.StartedAt, _ = time.Parse(time.RFC3339, stmt.ColumnText(8))
	if !stmt.ColumnIsNull(9) {
		j.EndedAt, _ = time.Parse(time.RFC3339, stmt.ColumnText(9))
	}
	return j
}

const jobSelect = `
	SELECT j.id, j.kind, j.game_id, j.turn_no, j.status,
	       COALESCE(j.started_by, 0), COALESCE(a.display_name, ''),
	       COALESCE(g.name, ''), j.started_at, j.ended_at, j.duration_ms, j.error
	FROM job j
	LEFT JOIN account a ON a.id = j.started_by
	LEFT JOIN game g ON g.id = j.game_id
`

// Job returns the job with the ID, or cerrs.ErrNotExist.
func (s *DB) Job(ctx context.Context, id int64) (*Job, error) {
	conn, err := s.pool.Take(ctx)
	if err != nil {
		return nil, err
	}
	defer s.pool.Put(conn)

	var got *Job
	err = sqlitex.Execute(conn, jobSelect+` WHERE j.id = ?`, &sqlitex.ExecOptions{
		Args:       []any{id},
		ResultFunc: func(stmt *sqlite.Stmt) error { got = scanJob(stmt); return nil },
	})
	if err != nil {
		return nil, err
	}
	if got == nil {
		return nil, fmt.Errorf("job %d: %w", id, cerrs.ErrNotExist)
	}
	return got, nil
}

// Jobs returns up to limit jobs: running jobs first, then failed jobs, then
// completed ones, newest first within each group (#98).
func (s *DB) Jobs(ctx context.Context, limit int) ([]*Job, error) {
	conn, err := s.pool.Take(ctx)
	if err != nil {
		return nil, err
	}
	defer s.pool.Put(conn)

	var out []*Job
	err = sqlitex.Execute(conn, jobSelect+`
		ORDER BY
		  CASE j.status
		    WHEN 'running' THEN 0
		    WHEN 'failed'  THEN 1
		    ELSE 2
		  END,
		  j.id DESC
		LIMIT ?
	`, &sqlitex.ExecOptions{
		Args:       []any{limit},
		ResultFunc: func(stmt *sqlite.Stmt) error { out = append(out, scanJob(stmt)); return nil },
	})
	return out, err
}

// JobCounts returns how many jobs are currently running and how many failed.
func (s *DB) JobCounts(ctx context.Context) (running, failed int, err error) {
	conn, err := s.pool.Take(ctx)
	if err != nil {
		return 0, 0, err
	}
	defer s.pool.Put(conn)

	err = sqlitex.Execute(conn, `
		SELECT
		  COALESCE(SUM(CASE WHEN status = 'running' THEN 1 ELSE 0 END), 0),
		  COALESCE(SUM(CASE WHEN status = 'failed'  THEN 1 ELSE 0 END), 0)
		FROM job
	`, &sqlitex.ExecOptions{
		ResultFunc: func(stmt *sqlite.Stmt) error {
			running, failed = stmt.ColumnInt(0), stmt.ColumnInt(1)
			return nil
		},
	})
	return running, failed, err
}
