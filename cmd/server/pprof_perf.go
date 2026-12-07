//go:build perf

package main

// The profiler, for make perf only. It exists only in a binary built with
// "-tags perf", which neither the Dockerfile nor CI ever builds, and
// pprof_test.go fails if the ordinary build contains it. It listens on the loopback
// address alone, so nothing outside the computer running the test reaches
// it.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/pprof"
	"os"
	"syscall"
	"time"
)

func init() {
	port := os.Getenv("PPROF_PORT")
	if port == "" {
		port = "6060"
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/debug/pprof/", pprof.Index)
	mux.HandleFunc("/debug/pprof/profile", pprof.Profile)
	mux.HandleFunc("/debug/pprof/symbol", pprof.Symbol)
	mux.HandleFunc("/debug/pprof/trace", pprof.Trace)
	// The database's counters, as numbers only, for make perf to read
	// before and after each scenario. Reading resets the longest
	// transaction, so the app's own counter log is off in this build.
	logSQLiteCounters = false
	mux.HandleFunc("/debug/sqlite", func(w http.ResponseWriter, r *http.Request) {
		read := perfCounters.Load()
		if read == nil {
			http.Error(w, "the database is not open yet", http.StatusServiceUnavailable)
			return
		}
		c := (*read)()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]int64{
			"waits":         c.Waits,
			"wait_ms":       c.WaitTime.Milliseconds(),
			"busy_retries":  c.BusyRetries,
			"slow_tx":       c.SlowTx,
			"longest_tx_ms": c.LongestTx.Milliseconds(),
			"wal_bytes":     c.WALBytes,
			"statements":    c.Statements,
		})
	})
	// The app's processor time so far, user and system, for make perf to
	// work out the time each request costs.
	mux.HandleFunc("/debug/process", func(w http.ResponseWriter, r *http.Request) {
		var ru syscall.Rusage
		if err := syscall.Getrusage(syscall.RUSAGE_SELF, &ru); err != nil {
			http.Error(w, "the processor time could not be read", http.StatusInternalServerError)
			return
		}
		ms := (time.Duration(ru.Utime.Nano()) + time.Duration(ru.Stime.Nano())).Milliseconds()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]int64{"cpu_ms": ms})
	})
	srv := &http.Server{Addr: "127.0.0.1:" + port, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		if err := srv.ListenAndServe(); err != nil {
			fmt.Fprintln(os.Stderr, "pprof:", err)
		}
	}()
}
