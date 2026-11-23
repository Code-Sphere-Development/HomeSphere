// Command fake-market is a tiny marketplace source for the end-to-end tests
// (e2e/market.spec.ts): it serves a directory (index.json, index.json.sig
// and the artifacts, built and signed by the test with `smarthome market`)
// over HTTP. POST /__tamper switches to a tampered copy of the index (its
// serial raised, the signature left as it is), DELETE /__tamper back.
package main

import (
	"bytes"
	"flag"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"sync/atomic"
	"time"
)

var serialRE = regexp.MustCompile(`"serial":\s*(\d+)`)

func main() {
	dir := flag.String("dir", ".", "directory to serve")
	listen := flag.String("listen", "127.0.0.1:18300", "listen address")
	flag.Parse()

	var tampered atomic.Bool
	files := http.FileServer(http.Dir(*dir))
	mux := http.NewServeMux()
	mux.HandleFunc("POST /__tamper", func(w http.ResponseWriter, _ *http.Request) {
		tampered.Store(true)
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("DELETE /__tamper", func(w http.ResponseWriter, _ *http.Request) {
		tampered.Store(false)
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /index.json", func(w http.ResponseWriter, r *http.Request) {
		if !tampered.Load() {
			files.ServeHTTP(w, r)
			return
		}
		data, err := os.ReadFile(filepath.Join(*dir, "index.json"))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(tamper(data))
	})
	mux.Handle("GET /", files)
	srv := &http.Server{Addr: *listen, Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	log.Fatal(srv.ListenAndServe())
}

// tamper raises the serial by one, as an attacker replaying a changed
// index would; the signature no longer matches the bytes.
func tamper(data []byte) []byte {
	return serialRE.ReplaceAllFunc(data, func(m []byte) []byte {
		n, err := strconv.ParseInt(string(serialRE.FindSubmatch(m)[1]), 10, 64)
		if err != nil {
			return append(bytes.Clone(m), ' ')
		}
		return []byte(`"serial": ` + strconv.FormatInt(n+1, 10))
	})
}
