// Command fake-caldav is a CalDAV and ICS server for the end-to-end tests of
// the Kalender feature (e2e/calendar.spec.ts). It listens on 127.0.0.1:18400
// (or the first argument) and serves internal/calendar/caldavtest with Basic
// auth (user "e2e", password "e2e-secret") and one calendar "home" (name
// "E2E Familie") holding three seeded events relative to now: a one-off
// tomorrow 10:00 UTC ("E2E Zahnarzt"), a weekly one ("E2E Chor") and an
// all-day one the day after tomorrow ("E2E Ausflug"). /feed.ics serves the
// same events as a subscription. GET /debug/puts answers the bodies of all
// objects written by PUT as a JSON array of strings, so the tests can check
// that a change reached the server.
package main

import (
	"bytes"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"os"
	"sync"
	"time"

	"smarthome/internal/calendar/caldavtest"
)

const (
	user  = "e2e"
	pass  = "e2e-secret"
	stamp = "20260101T000000Z"
)

func vcal(events ...string) string {
	s := "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//fake-caldav//EN\r\n"
	for _, e := range events {
		s += e
	}
	return s + "END:VCALENDAR\r\n"
}

func event(uid string, lines ...string) string {
	s := "BEGIN:VEVENT\r\nUID:" + uid + "\r\nDTSTAMP:" + stamp + "\r\n"
	for _, l := range lines {
		s += l + "\r\n"
	}
	return s + "END:VEVENT\r\n"
}

func main() {
	addr := "127.0.0.1:18400"
	if len(os.Args) > 1 {
		addr = os.Args[1]
	}
	now := time.Now().UTC()
	day := func(n int) time.Time { return time.Date(now.Year(), now.Month(), now.Day()+n, 0, 0, 0, 0, time.UTC) }
	at := func(t time.Time, h int) string { return t.Add(time.Duration(h) * time.Hour).Format("20060102T150405Z") }

	oneOff := event("e2e-zahnarzt@fake", "SUMMARY:E2E Zahnarzt", "DTSTART:"+at(day(1), 10), "DTEND:"+at(day(1), 11), "LOCATION:Praxis")
	weekly := event("e2e-chor@fake", "SUMMARY:E2E Chor", "DTSTART:"+at(day(-7), 18), "DTEND:"+at(day(-7), 19), "RRULE:FREQ=WEEKLY")
	allDay := event("e2e-ausflug@fake", "SUMMARY:E2E Ausflug", "DTSTART;VALUE=DATE:"+day(2).Format("20060102"), "DTEND;VALUE=DATE:"+day(3).Format("20060102"))

	f := caldavtest.New(caldavtest.Config{Username: user, Password: pass})
	f.AddCalendar(caldavtest.Calendar{Slug: "home", Name: "E2E Familie"})
	f.PutObject("home", "zahnarzt.ics", vcal(oneOff))
	f.PutObject("home", "chor.ics", vcal(weekly))
	f.PutObject("home", "ausflug.ics", vcal(allDay))
	f.SetICS("/feed.ics", vcal(oneOff, weekly, allDay), now)

	var mu sync.Mutex
	puts := []string{}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /debug/puts", func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(puts)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
			r.Body = io.NopCloser(bytes.NewReader(body))
			mu.Lock()
			puts = append(puts, string(body))
			mu.Unlock()
		}
		f.ServeHTTP(w, r)
	})
	log.Fatal(http.ListenAndServe(addr, mux))
}
