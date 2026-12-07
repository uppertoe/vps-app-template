// A stand-in for bin/perf-server in the make perf script tests. It listens
// where the app would (LISTEN_ADDR, and the profiler on PPROF_PORT), answers
// every page with 200, serves the real net/http/pprof handlers, and writes
// its process ID to $FAKE_DIR/server.pid so that a fake k6 can kill it.
// FAKE_SERVER=nostart makes it exit at once, as an app that cannot start.
package main

import (
	"fmt"
	"net/http"
	"net/http/pprof"
	"os"
	"path/filepath"
	"time"
)

func main() {
	if os.Getenv("FAKE_SERVER") == "nostart" {
		fmt.Fprintln(os.Stderr, "fakeserver: refusing to start, as the test asked")
		os.Exit(1)
	}
	if dir := os.Getenv("FAKE_DIR"); dir != "" {
		_ = os.WriteFile(filepath.Join(dir, "server.pid"), []byte(fmt.Sprint(os.Getpid())), 0o644)
	}
	port := os.Getenv("PPROF_PORT")
	if port == "" {
		port = "6060"
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/debug/pprof/", pprof.Index)
	// A one-second CPU profile, whatever the caller asked for, so that the
	// tests do not wait for a twenty-second profile.
	mux.HandleFunc("/debug/pprof/profile", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		q.Set("seconds", "1")
		r.URL.RawQuery = q.Encode()
		pprof.Profile(w, r)
	})
	go func() {
		srv := &http.Server{Addr: "127.0.0.1:" + port, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
		fmt.Fprintln(os.Stderr, "fakeserver pprof:", srv.ListenAndServe())
		os.Exit(1)
	}()
	app := http.NewServeMux()
	app.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { fmt.Fprintln(w, "ok") })
	srv := &http.Server{Addr: os.Getenv("LISTEN_ADDR"), Handler: app, ReadHeaderTimeout: 5 * time.Second}
	fmt.Fprintln(os.Stderr, "fakeserver:", srv.ListenAndServe())
	os.Exit(1)
}
