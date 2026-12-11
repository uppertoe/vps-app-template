package headless

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/uppertoe/vps-app-kit/access"
	"github.com/uppertoe/vps-app-kit/jobs"
	"github.com/uppertoe/vps-app-kit/lease"
	"github.com/uppertoe/vps-app-kit/lifecycle"
	"github.com/uppertoe/vps-app-kit/router"
	"github.com/uppertoe/vps-app-kit/sqlitex"
	"github.com/uppertoe/vps-app-kit/wallclock"
	"github.com/uppertoe/vps-app-kit/webhook"

	"github.com/uppertoe/vps-app-template/internal/sched"
)

// Env is the service's settings, read from the environment by the caller.
type Env struct {
	SQLitePath   string
	SnapshotPath string
	// ListenAddr and PublicURL are needed only with the api capability.
	ListenAddr string
	PublicURL  string
	// WebhookSecret is the signing secret of the one sender, "whsec_..."
	// as the standard webhooks scheme writes it.
	WebhookSecret string
	// HeartbeatPath is the file the healthcheck reads when the service has
	// no listener. It lives on the container's tmpfs.
	HeartbeatPath string
}

// Heartbeat is how stale the heartbeat file may be before the container is
// unhealthy: the planner ticks every 15 seconds.
const Heartbeat = 3 * time.Minute

// Service is a built service: the capabilities that service.yaml lists are
// wired, and the ones it does not list never are.
type Service struct {
	cfg   Decl
	env   Env
	log   *slog.Logger
	db    *sql.DB
	lc    *lifecycle.Lifecycle
	sched *sched.Scheduler
	queue *jobs.Queue
	snap  *lease.Lease
	plan  *lease.Lease
}

// Build opens the database and wires what service.yaml lists.
func Build(ctx context.Context, cfg Decl, env Env, log *slog.Logger) (*Service, error) {
	db, err := sqlitex.Open(env.SQLitePath)
	if err != nil {
		return nil, err
	}
	s := &Service{cfg: cfg, env: env, log: log, db: db}
	fail := func(err error) (*Service, error) { db.Close(); return nil, err }
	if err := sqlitex.Check(ctx, db); err != nil {
		return fail(err)
	}
	if err := sqlitex.Migrate(ctx, db, Migrations()); err != nil {
		return fail(err)
	}
	s.lc = lifecycle.New(lifecycle.Options{Log: log, ActivateAfter: 5 * time.Second})
	s.lc.Check("database", func(ctx context.Context) error {
		if err := db.PingContext(ctx); err != nil {
			return err
		}
		return sqlitex.Applied(ctx, db, Migrations())
	})
	if s.snap, err = lease.New(ctx, db, "snapshot", lease.Options{Log: log}); err != nil {
		return fail(err)
	}
	s.lc.OnActive("snapshot", func(ctx context.Context) error {
		return s.snap.Run(ctx, func(ctx context.Context) error {
			sqlitex.SnapshotEvery(ctx, env.SQLitePath, env.SnapshotPath, time.Hour, func(err error) {
				log.Error("snapshot failed", "err", err)
			})
			return nil
		})
	})
	if cfg.Has(CapSchedule) {
		if err := s.wireSchedule(ctx); err != nil {
			return fail(err)
		}
	}
	return s, nil
}

// handlers maps a schedule's name to the work it does. A schedule with no
// handler is refused at start-up.
func (s *Service) handler(name string) func(context.Context, sched.Run) error {
	switch name {
	case "digest":
		return s.digest
	}
	return nil
}

func (s *Service) wireSchedule(ctx context.Context) error {
	var err error
	if s.queue, err = jobs.New(ctx, s.db, jobs.Options{Log: s.log}); err != nil {
		return err
	}
	if s.sched, err = sched.New(ctx, s.db, s.queue, s.log); err != nil {
		return err
	}
	for _, d := range s.cfg.Schedules {
		h := s.handler(d.Name)
		if h == nil {
			return fmt.Errorf("service.yaml: no handler for schedule %q", d.Name)
		}
		sp := sched.Spec{Handler: h}
		if err := d.Apply(&sp); err != nil {
			return err
		}
		if err := s.sched.Add(sp); err != nil {
			return err
		}
	}
	if s.env.HeartbeatPath != "" {
		s.sched.OnTick = func(time.Time) { touch(s.env.HeartbeatPath) }
	}
	if s.plan, err = lease.New(ctx, s.db, "scheduler", lease.Options{Log: s.log}); err != nil {
		return err
	}
	s.lc.OnActive("jobs", s.queue.Run)
	s.lc.OnActive("planner", s.sched.Leased(s.plan))
	return nil
}

func touch(path string) {
	_ = os.MkdirAll(filepath.Dir(path), 0o700)
	_ = os.WriteFile(path, []byte(time.Now().UTC().Format(time.RFC3339)), 0o600)
}

// Status is the evidence `-status` prints.
func (s *Service) Status(ctx context.Context) ([]sched.Status, error) {
	if s.sched == nil {
		return nil, nil
	}
	return s.sched.Status(ctx, 10)
}

// Close closes the database.
func (s *Service) Close() error { return s.db.Close() }

// Routes is the API's route list, which is also the whole of its access
// policy. A service with no api capability has none.
func (s *Service) Routes(secret []byte) *router.Router {
	origin := s.env.PublicURL
	if origin == "" {
		origin = "https://generate.invalid"
	}
	log := s.log
	if log == nil {
		log = slog.Default()
	}
	rt := router.New(router.Options{PublicOrigin: origin, App: "readings", Log: log})
	if !s.cfg.Has(CapAPI) {
		return rt
	}
	var hook http.Handler
	if len(secret) > 0 && s.db != nil {
		replay, err := webhook.NewSQLiteReplay(context.Background(), s.db)
		if err != nil {
			panic(err)
		}
		hook = webhook.Handler(webhook.NewStandardWebhooks(secret), replay, webhook.Options{Log: s.log}, s.ingest)
	} else {
		// While the route list is printed there is no database or secret.
		hook = webhook.Handler(webhook.NewStandardWebhooks(make([]byte, webhook.MinSecretBytes)), nopReplay{}, webhook.Options{}, s.ingest)
	}
	rt.Handle("POST /v1/readings", access.Webhook("signed readings from the sensor gateway"), hook)
	return rt
}

// RouteList is the route table for a service.yaml, with no database or
// secret, for the generated files.
func RouteList(cfg Decl) *router.Router { return (&Service{cfg: cfg}).Routes(nil) }

type nopReplay struct{}

func (nopReplay) Claim(context.Context, string, time.Duration) (webhook.Claim, error) {
	return 0, errors.New("no database")
}
func (nopReplay) Complete(context.Context, string, time.Time) error { return nil }
func (nopReplay) Release(context.Context, string) error             { return nil }

type reading struct {
	Sensor string  `json:"sensor"`
	Value  float64 `json:"value"`
}

// ingest stores one verified reading. It runs only after the signature, the
// timestamp and the replay check have passed.
func (s *Service) ingest(w http.ResponseWriter, r *http.Request, body []byte) {
	var in reading
	dec := json.NewDecoder(io.LimitReader(bytesReader(body), 4096))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil || in.Sensor == "" || len(in.Sensor) > 40 {
		http.Error(w, "a reading is {\"sensor\": \"name\", \"value\": number}", http.StatusUnprocessableEntity)
		return
	}
	_, err := s.db.ExecContext(r.Context(), `INSERT INTO readings(sensor, value, created_at) VALUES (?, ?, ?)`,
		in.Sensor, in.Value, wallclock.Stamp(time.Now()))
	if err != nil {
		s.log.Error("could not store a reading", "err", err)
		http.Error(w, "try again", http.StatusServiceUnavailable)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

// digest counts the last 24 hours of readings as at the occurrence's due
// instant. It writes one row for the occurrence, replacing it on a repeat,
// so running it twice has the effect of running it once. A handler that
// called an outside service would send r.Key as its idempotency key.
func (s *Service) digest(ctx context.Context, r sched.Run) error {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM readings WHERE created_at > ? AND created_at <= ?`,
		wallclock.Stamp(r.Due.Add(-24*time.Hour)), wallclock.Stamp(r.Due)).Scan(&n)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO digests(due, readings, written_at) VALUES (?, ?, ?)
		ON CONFLICT(due) DO UPDATE SET readings = excluded.readings, written_at = excluded.written_at`,
		wallclock.Stamp(r.Due), n, wallclock.Stamp(time.Now()))
	return err
}
