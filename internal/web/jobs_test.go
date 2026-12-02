package web

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/playbymail/fh/internal/data/serverdb"
	"github.com/playbymail/fh/internal/engine"
)

// TestJobRunnerGalaxyAndTurn checks the job runner's galaxy generation job,
// failed galaxy generation, concurrent per-game lock, and the turn-run stub
// (#98).
func TestJobRunnerGalaxyAndTurn(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := serverdb.OpenMemory("")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	gmID := addAccount(t, st, serverdb.Account{Username: "gm", DisplayName: "Grace", Gamemaster: true})
	gameID, err := st.CreateGame(ctx, serverdb.Game{Name: "Tidepool"}, gmID, time.Now())
	if err != nil {
		t.Fatal(err)
	}

	runner, err := newJobRunner(st)
	if err != nil {
		t.Fatal(err)
	}

	// Successful galaxy generation leaves a completed job and populates the world.
	opts := engine.GalaxyOptions{Species: 4, Stars: 24, Radius: 12}
	w, job, err := runner.GenerateGalaxy(ctx, gameID, gmID, 12345, opts)
	if err != nil {
		t.Fatalf("GenerateGalaxy: %v", err)
	}
	if w == nil || len(w.Systems) != 24 {
		t.Fatalf("world systems = %v, want 24", w)
	}
	if job == nil || job.Status != serverdb.JobCompleted || job.Kind != serverdb.JobGenerateGalaxy || job.StartedBy != gmID {
		t.Errorf("completed job = %+v", job)
	}

	// Invalid galaxy options leave a failed job with the engine error.
	_, failedJob, err := runner.GenerateGalaxy(ctx, gameID, gmID, 12345, engine.GalaxyOptions{Species: 999})
	if err == nil {
		t.Fatal("GenerateGalaxy with out-of-range species succeeded, want error")
	}
	if failedJob == nil || failedJob.Status != serverdb.JobFailed || failedJob.Error == "" {
		t.Errorf("failed job = %+v", failedJob)
	}

	// Turn processing stub (#95) leaves a failed job until #95 is implemented.
	turnJob, err := runner.ProcessTurn(ctx, gameID, 1, gmID)
	if !errors.Is(err, ErrTurnRunNotImplemented) {
		t.Errorf("ProcessTurn err = %v, want ErrTurnRunNotImplemented", err)
	}
	if turnJob == nil || turnJob.Status != serverdb.JobFailed || turnJob.Kind != serverdb.JobProcessTurn || turnJob.TurnNo != 1 {
		t.Errorf("turn stub job = %+v", turnJob)
	}

	// Concurrent job on the same game is refused.
	started := make(chan struct{})
	release := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, err := runner.runJob(ctx, serverdb.JobGenerateGalaxy, gameID, 0, gmID, func(ctx context.Context) error {
			close(started)
			<-release
			return nil
		})
		done <- err
	}()
	<-started
	if _, err := runner.runJob(ctx, serverdb.JobGenerateGalaxy, gameID, 0, gmID, func(ctx context.Context) error { return nil }); !errors.Is(err, serverdb.ErrGameJobRunning) {
		t.Errorf("concurrent runJob = %v, want ErrGameJobRunning", err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Errorf("first concurrent job failed: %v", err)
	}
}

// TestAdminJobsPageAndRestart checks /admin-jobs, failed jobs on /admin,
// restart recovery of interrupted jobs, access control, and that turn links
// appear only for a game's gamemasters (#98).
func TestAdminJobsPageAndRestart(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := serverdb.OpenMemory("")
	if err != nil {
		t.Fatal(err)
	}

	adminID := addAccount(t, st, serverdb.Account{Username: "admin", DisplayName: "Ada", Administrator: true})
	gmAdminID := addAccount(t, st, serverdb.Account{Username: "gmadm", DisplayName: "Grace", Administrator: true, Gamemaster: true})
	playerID := addAccount(t, st, serverdb.Account{Username: "player", DisplayName: "Pat"})
	_ = adminID
	_ = playerID

	gameID, err := st.CreateGame(ctx, serverdb.Game{Name: "Tidepool"}, gmAdminID, time.Now())
	if err != nil {
		t.Fatal(err)
	}

	// Simulate a job that was running when the previous server stopped, plus a
	// completed galaxy generation job.
	t0 := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	compID, err := st.StartJob(ctx, serverdb.JobGenerateGalaxy, gameID, 0, gmAdminID, t0)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.FinishJob(ctx, compID, serverdb.JobCompleted, "", t0.Add(time.Second), 800*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	stuckID, err := st.StartJob(ctx, serverdb.JobProcessTurn, gameID, 4, gmAdminID, t0.Add(2*time.Second))
	if err != nil {
		t.Fatal(err)
	}

	// Starting the server marks the interrupted job as failed.
	h := newServerOn(t, st)
	stuck, err := st.Job(ctx, stuckID)
	if err != nil {
		t.Fatal(err)
	}
	if stuck.Status != serverdb.JobFailed {
		t.Fatalf("interrupted job status = %s, want failed", stuck.Status)
	}

	// Non-admin is refused /admin-jobs.
	playerCookie := signIn(t, h, "player")
	res, _ := get(t, h, "/admin-jobs", playerCookie, false)
	if res.StatusCode != http.StatusForbidden {
		t.Errorf("player GET /admin-jobs = %d, want 403", res.StatusCode)
	}

	// Admin who does NOT manage Tidepool sees both jobs (failed before
	// completed), sees no turn link to the game, and sees no game state.
	adminCookie := signIn(t, h, "admin")
	res, body := get(t, h, "/admin-jobs", adminCookie, false)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("admin GET /admin-jobs = %d, want 200", res.StatusCode)
	}
	failedIdx := strings.Index(body, "Process turn 4")
	compIdx := strings.Index(body, "Generate galaxy")
	if failedIdx < 0 || compIdx < 0 || failedIdx > compIdx {
		t.Errorf("expected failed job before completed job; failedIdx=%d compIdx=%d", failedIdx, compIdx)
	}
	if !strings.Contains(body, "interrupted by server restart") {
		t.Errorf("expected restart error message on /admin-jobs")
	}
	turnLink := gmPath(gameID) + "/process"
	if strings.Contains(body, turnLink) {
		t.Errorf("non-manager admin should not see turn link %q", turnLink)
	}

	// Admin who DOES manage Tidepool sees the turn run linked to its page.
	gmAdminCookie := signIn(t, h, "gmadm")
	res, body = get(t, h, "/admin-jobs", gmAdminCookie, false)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("gmAdmin GET /admin-jobs = %d, want 200", res.StatusCode)
	}
	if !strings.Contains(body, turnLink) {
		t.Errorf("manager admin should see turn link %q", turnLink)
	}

	// /admin overview shows the failed job count and the failed jobs panel.
	res, body = get(t, h, "/admin", adminCookie, false)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("admin GET /admin = %d, want 200", res.StatusCode)
	}
	if !strings.Contains(body, "1 failed job") || !strings.Contains(body, "Failed jobs") || !strings.Contains(body, "Tidepool") {
		t.Errorf("/admin missing failed jobs summary:\n%s", body)
	}
}
