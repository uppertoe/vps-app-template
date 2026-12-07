// A stand-in for bin/perf-server in the make perf script tests. It listens
// where the app would (LISTEN_ADDR, and the profiler on PPROF_PORT), answers
// every page with 200, serves the real net/http/pprof handlers, and writes
// its process ID to $FAKE_DIR/server.pid so that a fake k6 can kill it.
// FAKE_SERVER=nostart makes it exit at once, as an app that cannot start.
//
// It also serves /debug/sqlite on the profiler's port, as the perf build
// does. Its n-th answer (from 0) reports waits 3n, wait_ms 10n,
// busy_retries n, slow_tx n, longest_tx_ms 7, wal_bytes 1000n and
// statements 1200n, plus a
// canary text field that must never reach the record. FAKE_SQLITE=missing
// makes the path answer 404, and FAKE_SQLITE=garbage makes it answer text
// that is not JSON. At start it copies the database at SQLITE_PATH, if any,
// to $FAKE_DIR/app-at-start.db, so a test can see what the app was given,
// and writes LISTEN_ADDR to $FAKE_DIR/server.addr and its gateway settings
// to $FAKE_DIR/server.env.
//
// /debug/process answers {"cpu_ms": 600n} on its n-th call, plus a canary
// text field; FAKE_PROCESS=missing or garbage break it as FAKE_SQLITE does.
package main

import (
	"fmt"
	"net/http"
	"net/http/pprof"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"
)

func main() {
	if os.Getenv("FAKE_SERVER") == "nostart" {
		fmt.Fprintln(os.Stderr, "fakeserver: refusing to start, as the test asked")
		os.Exit(1)
	}
	if dir := os.Getenv("FAKE_DIR"); dir != "" {
		_ = os.WriteFile(filepath.Join(dir, "server.pid"), []byte(fmt.Sprint(os.Getpid())), 0o644)
		// The address and the gateway settings the app was started with,
		// so a test can see where k6 was pointed and what the app was told.
		_ = os.WriteFile(filepath.Join(dir, "server.addr"), []byte(os.Getenv("LISTEN_ADDR")), 0o644)
		_ = os.WriteFile(filepath.Join(dir, "server.env"), []byte(fmt.Sprintf("GATEWAY_SENDS_TENANT=%s\nGATEWAY_ASSERTION=%s\nGATEWAY_SIGNING_KEYS_FILE=%s\n",
			os.Getenv("GATEWAY_SENDS_TENANT"), os.Getenv("GATEWAY_ASSERTION"), os.Getenv("GATEWAY_SIGNING_KEYS_FILE"))), 0o644)
		if b, err := os.ReadFile(os.Getenv("SQLITE_PATH")); err == nil {
			_ = os.WriteFile(filepath.Join(dir, "app-at-start.db"), b, 0o644)
		}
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
	var calls atomic.Int64
	mux.HandleFunc("/debug/sqlite", func(w http.ResponseWriter, r *http.Request) {
		switch os.Getenv("FAKE_SQLITE") {
		case "missing":
			http.NotFound(w, r)
			return
		case "garbage":
			fmt.Fprintln(w, "sqlite: <html>")
			return
		}
		n := calls.Add(1) - 1
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"waits":%d,"wait_ms":%d,"busy_retries":%d,"slow_tx":%d,"longest_tx_ms":7,"wal_bytes":%d,"statements":%d,"last_sql":"SELECT canary-sql FROM notes WHERE owner = 'canary-person@example.invalid'"}`,
			3*n, 10*n, n, n, 1000*n, 1200*n)
	})
	var pcalls atomic.Int64
	mux.HandleFunc("/debug/process", func(w http.ResponseWriter, r *http.Request) {
		switch os.Getenv("FAKE_PROCESS") {
		case "missing":
			http.NotFound(w, r)
			return
		case "garbage":
			fmt.Fprintln(w, "process: <html>")
			return
		}
		n := pcalls.Add(1) - 1
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"cpu_ms":%d,"cmdline":"canary-process-cmdline"}`, 600*n)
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
