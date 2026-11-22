package supervisor

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"
	"time"
)

const (
	jobRetention = time.Hour
	jobTimeout   = 30 * time.Minute
)

// Job states.
const (
	JobRunning = "running"
	JobDone    = "done"
	JobFailed  = "failed"
)

var (
	// ErrBusy is returned by Jobs.Start while a job for the same app runs.
	ErrBusy = errors.New("another job for this app is running")
	// ErrShuttingDown is returned by Jobs.Start after Shutdown.
	ErrShuttingDown = errors.New("the supervisor is shutting down")
)

// Job is the visible state of one background job.
type Job struct {
	ID     string
	State  string // running, done, failed
	Step   string
	Result string
	Error  string
}

type jobRec struct {
	Job
	finished time.Time
}

// Jobs runs at most one background job per app key and keeps finished jobs
// for one hour. Finished jobs are evicted lazily on access.
type Jobs struct {
	now func() time.Time

	base   context.Context // parent of every job context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	mu      sync.Mutex
	closed  bool
	jobs    map[string]*jobRec
	running map[string]string // app key -> job id
}

// NewJobs returns an empty job registry.
func NewJobs() *Jobs {
	return newJobsWithClock(time.Now)
}

func newJobsWithClock(now func() time.Time) *Jobs {
	base, cancel := context.WithCancel(context.Background())
	return &Jobs{now: now, base: base, cancel: cancel, jobs: map[string]*jobRec{}, running: map[string]string{}}
}

func (j *Jobs) evictLocked() {
	cutoff := j.now().Add(-jobRetention)
	for id, r := range j.jobs {
		if r.State != JobRunning && r.finished.Before(cutoff) {
			delete(j.jobs, id)
		}
	}
}

// Busy reports whether a job for appKey is running.
func (j *Jobs) Busy(appKey string) bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	_, ok := j.running[appKey]
	return ok
}

// Start runs step in a goroutine with a context that is independent of any
// HTTP request. It returns ErrBusy while a job for appKey runs.
func (j *Jobs) Start(appKey string, step func(ctx context.Context, setStep func(string)) (string, error)) (string, error) {
	var raw [12]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	id := hex.EncodeToString(raw[:])

	j.mu.Lock()
	j.evictLocked()
	if j.closed {
		j.mu.Unlock()
		return "", ErrShuttingDown
	}
	if _, busy := j.running[appKey]; busy {
		j.mu.Unlock()
		return "", ErrBusy
	}
	rec := &jobRec{Job: Job{ID: id, State: JobRunning}}
	j.jobs[id] = rec
	j.running[appKey] = id
	j.wg.Add(1)
	j.mu.Unlock()

	go func() {
		defer j.wg.Done()
		ctx, cancel := context.WithTimeout(j.base, jobTimeout)
		defer cancel()
		setStep := func(s string) {
			j.mu.Lock()
			rec.Step = s
			j.mu.Unlock()
		}
		var (
			result string
			err    error
		)
		func() {
			defer func() {
				if p := recover(); p != nil {
					err = fmt.Errorf("job panicked: %v", p)
				}
			}()
			result, err = step(ctx, setStep)
		}()
		j.mu.Lock()
		defer j.mu.Unlock()
		if err != nil {
			rec.State, rec.Error = JobFailed, err.Error()
		} else {
			rec.State, rec.Result = JobDone, result
		}
		rec.finished = j.now()
		delete(j.running, appKey)
	}()
	return id, nil
}

// Shutdown refuses new jobs and waits up to grace for the running ones. After
// that it cancels them and waits a little longer for them to wind down.
func (j *Jobs) Shutdown(grace time.Duration) {
	j.mu.Lock()
	j.closed = true
	j.mu.Unlock()
	done := make(chan struct{})
	go func() {
		j.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return
	case <-time.After(grace):
	}
	j.cancel()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
	}
}

// Get returns a job by ID.
func (j *Jobs) Get(id string) (Job, bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.evictLocked()
	r, ok := j.jobs[id]
	if !ok {
		return Job{}, false
	}
	return r.Job, true
}

type stepKey struct{}

// withStep carries a job's setStep callback to Manager operations.
func withStep(ctx context.Context, setStep func(string)) context.Context {
	return context.WithValue(ctx, stepKey{}, setStep)
}

func reportStep(ctx context.Context, s string) {
	if f, ok := ctx.Value(stepKey{}).(func(string)); ok && f != nil {
		f(s)
	}
}
