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

// acquire takes the single job slot (ErrBusy if it is taken).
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
	return nil
}

func (i *Installer) release() {
	i.mu.Lock()
	i.busy = false
	i.mu.Unlock()
}

// start runs fn as a job in the background; the caller holds the slot,
// which is released when fn returned.
func (i *Installer) start(typ, id, firstStep string, fn jobFunc) string {
	j := &Job{ID: ids.New(), Type: typ, PackageID: id, Step: firstStep, StartedAt: i.now()}
	i.mu.Lock()
	i.pruneLocked()
	i.jobs[j.ID] = j
	i.mu.Unlock()

	i.wg.Add(1)
	go func() {
		defer i.wg.Done()
		ctx, cancel := context.WithTimeout(context.Background(), jobTimeout)
		defer cancel()
		err := fn(ctx, func(step string) {
			i.mu.Lock()
			j.Step = step
			i.mu.Unlock()
		})
		i.mu.Lock()
		j.Done, j.finishedAt, j.Step = true, i.now(), StepDone
		if err != nil {
			j.Step, j.Error = StepFailed, err.Error()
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

// Close refuses further jobs (ErrClosed) and waits until a running job
// has finished (shutdown). Jobs start only while the slot is held, so no
// job can start after Close took the lock.
func (i *Installer) Close() {
	i.mu.Lock()
	i.closed = true
	i.mu.Unlock()
	i.wg.Wait()
}
