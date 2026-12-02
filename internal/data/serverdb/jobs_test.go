package serverdb

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/playbymail/fh/internal/cerrs"
)

// TestJobsLifecycle checks starting, per-game locking, finishing, ordering,
// counting and restart recovery of background engine jobs (#98).
func TestJobsLifecycle(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, _, p := gamesStore(t)

	t0 := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	game1, err := st.CreateGame(ctx, Game{Name: "Tidepool"}, p.gm, t0)
	if err != nil {
		t.Fatal(err)
	}
	game2, err := st.CreateGame(ctx, Game{Name: "Delta"}, p.gm, t0)
	if err != nil {
		t.Fatal(err)
	}

	// Start a job on game1.
	id1, err := st.StartJob(ctx, JobGenerateGalaxy, game1, 0, p.gm, t0)
	if err != nil {
		t.Fatal(err)
	}
	// A second concurrent job on the same game is refused.
	if _, err := st.StartJob(ctx, JobGenerateGalaxy, game1, 0, p.gm, t0.Add(time.Second)); !errors.Is(err, ErrGameJobRunning) {
		t.Errorf("concurrent StartJob on game1 = %v, want ErrGameJobRunning", err)
	}
	// A concurrent job on a different game is allowed.
	id2, err := st.StartJob(ctx, JobProcessTurn, game2, 3, p.gm, t0.Add(2*time.Second))
	if err != nil {
		t.Fatal(err)
	}

	// Finish id1 as completed.
	if err := st.FinishJob(ctx, id1, JobCompleted, "", t0.Add(time.Second), 800*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	j1, err := st.Job(ctx, id1)
	if err != nil {
		t.Fatal(err)
	}
	if j1.Status != JobCompleted || j1.Duration != 800*time.Millisecond || j1.Game != "Tidepool" || j1.Kind != JobGenerateGalaxy {
		t.Errorf("Job(id1) = %+v", j1)
	}

	// Now another job on game1 can start; finish it as failed.
	id3, err := st.StartJob(ctx, JobProcessTurn, game1, 1, p.gm, t0.Add(3*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if err := st.FinishJob(ctx, id3, JobFailed, "boom", t0.Add(4*time.Second), 250*time.Millisecond); err != nil {
		t.Fatal(err)
	}

	// Missing job gives ErrNotExist.
	if _, err := st.Job(ctx, 99999); !errors.Is(err, cerrs.ErrNotExist) {
		t.Errorf("Job(missing) = %v, want ErrNotExist", err)
	}

	// Ordering: running (id2), then failed (id3), then completed (id1).
	jobs, err := st.Jobs(ctx, 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 3 || jobs[0].ID != id2 || jobs[1].ID != id3 || jobs[2].ID != id1 {
		t.Fatalf("Jobs order = %v, want [%d(running), %d(failed), %d(completed)]",
			[]int64{jobs[0].ID, jobs[1].ID, jobs[2].ID}, id2, id3, id1)
	}

	// Counts: 1 running, 1 failed.
	running, failed, err := st.JobCounts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if running != 1 || failed != 1 {
		t.Errorf("JobCounts = (%d, %d), want (1, 1)", running, failed)
	}

	// Restart recovery marks the running job (id2) as failed.
	n, err := st.FailInterruptedJobs(ctx, t0.Add(10*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("FailInterruptedJobs = %d, want 1", n)
	}
	j2, err := st.Job(ctx, id2)
	if err != nil {
		t.Fatal(err)
	}
	if j2.Status != JobFailed || j2.Error == "" || j2.Duration != 8*time.Second {
		t.Errorf("interrupted job = %+v, want failed with duration 8s", j2)
	}
	running, failed, err = st.JobCounts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if running != 0 || failed != 2 {
		t.Errorf("JobCounts after recovery = (%d, %d), want (0, 2)", running, failed)
	}
}
