// Command fake-app is a tiny upstream web app for the end-to-end tests of
// the Apps feature (e2e/apps.spec.ts). It listens on 127.0.0.1:18200 and
// offers what the proxy has to handle: a page, a WebSocket echo, a cookie
// echo, a redirect to its own origin and an attempt to set a platform cookie.
package main

import (
	"fmt"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/coder/websocket"
)

const origin = "http://127.0.0.1:18200"

func main() {
	addr := "127.0.0.1:18200"
	if len(os.Args) > 1 {
		addr = os.Args[1]
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, "<!doctype html><title>Fake App</title><h1>Fake App</h1>")
	})
	mux.HandleFunc("/ws", echo)
	mux.HandleFunc("/whoami-cookies", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		fmt.Fprintf(w, "cookies: %s", r.Header.Get("Cookie"))
	})
	mux.HandleFunc("/redirect", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, origin+"/", http.StatusFound)
	})
	mux.HandleFunc("/set-platform-cookie", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "sh_session", Value: "evil", Path: "/", Secure: true, HttpOnly: true})
		fmt.Fprint(w, "set")
	})
	srv := &http.Server{Addr: addr, Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	log.Fatal(srv.ListenAndServe())
}

// echo sends every message back.
func echo(w http.ResponseWriter, r *http.Request) {
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer c.CloseNow()
	for {
		typ, msg, err := c.Read(r.Context())
		if err != nil {
			return
		}
		if err := c.Write(r.Context(), typ, msg); err != nil {
			return
		}
	}
}
