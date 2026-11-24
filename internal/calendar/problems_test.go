package calendar

import (
	"net/http"
	"testing"
	"time"

	"smarthome/internal/calendar/caldavtest"
)

func TestProblemAfterThreeIntervals(t *testing.T) {
	e := newSvcEnv(t, nil)
	src, _ := e.davSource("Konto", pw(davPass), "work")
	t0 := e.clock.Now()
	if err := e.sync(src.ID); err != nil {
		t.Fatal(err)
	}
	if ps := e.svc.Problems(e.ctx); len(ps) != 0 {
		t.Fatalf("problems after success = %+v", ps)
	}
	e.fake.SetFailure(e.fake.CalendarPath("work"), caldavtest.Failure{Status: http.StatusUnauthorized})
	e.clock.Set(t0.Add(15 * time.Minute))
	_ = e.sync(src.ID)
	if ps := e.svc.Problems(e.ctx); len(ps) != 0 {
		t.Fatalf("problem one interval after the last success: %+v", ps)
	}
	e.clock.Set(t0.Add(45 * time.Minute))
	if ps := e.svc.Problems(e.ctx); len(ps) != 0 {
		t.Fatalf("problem at exactly three intervals: %+v", ps)
	}
	e.clock.Set(t0.Add(46 * time.Minute))
	ps := e.svc.Problems(e.ctx)
	if len(ps) != 1 || ps[0].Kind != KindSyncFailed || ps[0].Detail["source_id"] != src.ID ||
		ps[0].Detail["error"] != "auth" || ps[0].IsDevice() {
		t.Fatalf("problems = %+v", ps)
	}

	// Never synced successfully: reported right away.
	other, _ := e.davSource("Neu", nil, "home")
	_ = e.sync(other.ID)
	if ps := e.svc.Problems(e.ctx); len(ps) != 2 {
		t.Fatalf("problems = %+v", ps)
	}

	// A success clears it.
	e.fake.SetFailure(e.fake.CalendarPath("work"), caldavtest.Failure{})
	if err := e.sync(src.ID); err != nil {
		t.Fatal(err)
	}
	if ps := e.svc.Problems(e.ctx); len(ps) != 1 || ps[0].Detail["source_id"] != other.ID {
		t.Fatalf("problems after recovery = %+v", ps)
	}
}
