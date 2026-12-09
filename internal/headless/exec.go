package headless

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/uppertoe/vps-app-kit/serve"
)

func bytesReader(b []byte) io.Reader { return bytes.NewReader(b) }

// Run starts what service.yaml lists and returns when the process is asked
// to stop. A service with an api serves it, with the kit's /readyz and the
// drain on stop; one without runs the lifecycle alone, with no listener.
func (s *Service) Run(ctx context.Context, secret []byte) error {
	ctx, stop := signal.NotifyContext(ctx, syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if s.cfg.Has(CapAPI) {
		s.lc.Started()
		return serve.RunWith(ctx, serve.Options{
			Addr:          s.env.ListenAddr,
			Handler:       s.lc.Track(s.Routes(secret)),
			Log:           s.log,
			Ready:         s.lc.Ready,
			OnDrain:       s.lc.Drain,
			AfterShutdown: s.lc.Wait,
		})
	}
	s.lc.Started()
	s.lc.Activate()
	s.log.Info("running with no listener", "capabilities", s.cfg.Capabilities)
	<-ctx.Done()
	s.lc.Drain()
	wctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	return s.lc.Wait(wctx)
}

// Healthcheck is the container's probe. With an api it asks the listener;
// without one it reads the planner's heartbeat file, which the planner
// touches after each successful pass.
func Healthcheck(cfg Decl, env Env) int {
	if cfg.Has(CapAPI) {
		return serve.HealthcheckTo(env.ListenAddr, io.Discard, os.Stderr)
	}
	return HeartbeatCheck(env.HeartbeatPath, time.Now())
}

// HeartbeatCheck is 0 when the file was touched within Heartbeat of now.
func HeartbeatCheck(path string, now time.Time) int {
	fi, err := os.Stat(path)
	if err != nil {
		fmt.Fprintln(os.Stderr, "healthcheck: no heartbeat:", err)
		return 1
	}
	if age := now.Sub(fi.ModTime()); age > Heartbeat {
		fmt.Fprintln(os.Stderr, "healthcheck: the planner last ticked", age.Round(time.Second), "ago")
		return 1
	}
	return 0
}

// ErrNoSecret is returned when the api capability has no signing secret.
var ErrNoSecret = errors.New("READINGS_WEBHOOK_SECRET must be set to a whsec_ value of at least 32 bytes")
