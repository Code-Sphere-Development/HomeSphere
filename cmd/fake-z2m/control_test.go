package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestControlNeedsJSONContentType(t *testing.T) {
	c := &controlServer{}
	called := 0
	h := c.json(func(args) error { called++; return nil })
	for ct, want := range map[string]int{
		"application/json":                  http.StatusOK,
		"application/json; charset=utf-8":   http.StatusOK,
		"text/plain":                        http.StatusUnsupportedMediaType,
		"application/x-www-form-urlencoded": http.StatusUnsupportedMediaType,
		"":                                  http.StatusUnsupportedMediaType,
	} {
		r := httptest.NewRequest("POST", "/press", strings.NewReader(`{"name":"x"}`))
		if ct != "" {
			r.Header.Set("Content-Type", ct)
		}
		w := httptest.NewRecorder()
		h(w, r)
		if w.Code != want {
			t.Errorf("%q: %d, want %d", ct, w.Code, want)
		}
	}
	if called != 2 {
		t.Errorf("handler ran %d times, want 2", called)
	}
}
