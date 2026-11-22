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

// ErrBusy is returned by Jobs.Start while a job for the same app runs.
var ErrBusy = errors.New("another job for this app is running")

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

	mu      sync.Mutex
	jobs    map[string]*jobRec
	running map[string]string // app key -> job id
}

// NewJobs returns an empty job registry.
func NewJobs() *Jobs {
	return newJobsWithClock(time.Now)
}

func newJobsWithClock(now func() time.Time) *Jobs {
	return &Jobs{now: now, jobs: map[string]*jobRec{}, running: map[string]string{}}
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
	if _, busy := j.running[appKey]; busy {
		j.mu.Unlock()
		return "", ErrBusy
	}
	rec := &jobRec{Job: Job{ID: id, State: JobRunning}}
	j.jobs[id] = rec
	j.running[appKey] = id
	j.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), jobTimeout)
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
