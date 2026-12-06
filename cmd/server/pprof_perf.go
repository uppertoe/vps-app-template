//go:build perf

package main

// The profiler, for make perf only. It exists only in a binary built with
// "-tags perf", which neither the Dockerfile nor CI ever builds, and
// pprof_test.go fails if the ordinary build contains it. It listens on the loopback
// address alone, so nothing outside the computer running the test reaches
// it.

import (
	"fmt"
	"net/http"
	"net/http/pprof"
	"os"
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
	srv := &http.Server{Addr: "127.0.0.1:" + port, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		if err := srv.ListenAndServe(); err != nil {
			fmt.Fprintln(os.Stderr, "pprof:", err)
		}
	}()
}
