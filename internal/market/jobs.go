package market

import (
	"context"
	"log/slog"
	"time"

	"smarthome/internal/ids"
)

// Steps of a job (spec §12).
const (
	StepDownload = "download"
	StepVerify   = "verify"
	StepExtract  = "extract"
	StepActivate = "activate"
	StepDone     = "done"
	StepFailed   = "failed"
)

const (
	// jobRetention is how long finished jobs stay queryable.
	jobRetention = time.Hour
	// jobTimeout bounds one job (a 100 MiB download included).
	jobTimeout = 15 * time.Minute
)

// Job is the progress of an install, update, rollback or removal.
type Job struct {
	ID, Type, PackageID, Step, Error string
	Done                             bool
	StartedAt                        time.Time

	finishedAt time.Time
}

// jobFunc does the work of a job; step reports progress.
type jobFunc func(ctx context.Context, step func(string)) error

// acquire takes the single job slot (ErrBusy if it is taken, ErrClosed
// after Close). The slot counts in i.wg from here on, so Close waits for
// it whatever the holder does next; release or the end of the started
// job gives it back.
func (i *Installer) acquire() error {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.closed {
		return ErrClosed
	}
	if i.busy {
		return ErrBusy
	}
	i.busy = true
	i.wg.Add(1)
	return nil
}

// release gives the slot back without a job (failed validation, end of
// Restore).
func (i *Installer) release() {
	i.mu.Lock()
	i.busy = false
	i.mu.Unlock()
	i.wg.Done()
}

// start runs fn as a job in the background; the caller holds the slot,
// which the job gives back when fn returned.
func (i *Installer) start(typ, id, firstStep string, fn jobFunc) string {
	j := &Job{ID: ids.New(), Type: typ, PackageID: id, Step: firstStep, StartedAt: i.now()}
	i.mu.Lock()
	i.pruneLocked()
	i.jobs[j.ID] = j
	i.mu.Unlock()

	go func() {
		defer i.wg.Done() // the slot's count, taken in acquire
		ctx, cancel := context.WithTimeout(i.life, jobTimeout)
		defer cancel()
		err := fn(ctx, func(step string) {
			i.mu.Lock()
			j.Step = step
			i.mu.Unlock()
		})
		i.mu.Lock()
		j.Done, j.finishedAt, j.Step = true, i.now(), StepDone
		if err != nil {
			j.Step, j.Error = StepFailed, publicError(err) // the details are logged below
		}
		i.busy = false
		i.mu.Unlock()
		if err != nil {
			slog.Warn("market: job failed", "type", typ, "id", id, "err", err)
		}
		i.notify()
	}()
	return j.ID
}

// pruneLocked drops jobs finished more than jobRetention ago (i.mu held).
func (i *Installer) pruneLocked() {
	limit := i.now().Add(-jobRetention)
	for id, j := range i.jobs {
		if j.Done && j.finishedAt.Before(limit) {
			delete(i.jobs, id)
		}
	}
}

// Job returns a job by ID; finished jobs are kept for an hour.
func (i *Installer) Job(id string) (Job, bool) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.pruneLocked()
	j, ok := i.jobs[id]
	if !ok {
		return Job{}, false
	}
	return *j, true
}

// Close refuses further jobs and restores (ErrClosed), cancels the
// running one (it fails through its usual failure path: the row goes back
// to its prior state, staging is emptied) and waits until the holder of
// the slot – a job being validated or running, a dry run or Restore – has
// given it back, at most closeWait (shutdown has a grace period). A tree
// staged by a dry run is removed.
func (i *Installer) Close() {
	i.mu.Lock()
	i.closed = true
	i.mu.Unlock()
	i.stop()
	done := make(chan struct{})
	go func() { i.wg.Wait(); close(done) }()
	select {
	case <-done:
		i.takeStaged().discard(i.d.StagingDir)
	case <-time.After(i.closeWait):
		slog.Warn("market: shutdown does not wait longer for the running job", "waited", i.closeWait)
	}
}
