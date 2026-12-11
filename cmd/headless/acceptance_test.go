package main

// Black-box acceptance tests. They build the real binary, run it as a
// process, and judge it only by what a sender, an operator and the backup
// can see: HTTP answers, the exit status, the container healthcheck, the
// -status output and the database file. They share no code with the
// service, and they sign deliveries with their own implementation of the
// standard webhooks scheme.

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/uppertoe/vps-app-kit/sqlitex"
)

var secretKey = bytes.Repeat([]byte("k"), 32)

func secretEnv() string { return "whsec_" + base64.StdEncoding.EncodeToString(secretKey) }

func build(t *testing.T, serviceYAML string) string {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "headless")
	args := []string{"build", "-o", bin}
	if serviceYAML != "" {
		real, err := filepath.Abs("../../internal/headless/service.yaml")
		if err != nil {
			t.Fatal(err)
		}
		alt := filepath.Join(dir, "service.yaml")
		if err := os.WriteFile(alt, []byte(serviceYAML), 0o600); err != nil {
			t.Fatal(err)
		}
		overlay := filepath.Join(dir, "overlay.json")
		b, _ := json.Marshal(map[string]map[string]string{"Replace": {real: alt}})
		if err := os.WriteFile(overlay, b, 0o600); err != nil {
			t.Fatal(err)
		}
		args = append(args, "-overlay", overlay)
	}
	if out, err := exec.Command("go", append(args, ".")...).CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	return bin
}

// syncBuf is a buffer a process writes while the test reads it.
type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

type proc struct {
	cmd  *exec.Cmd
	out  *syncBuf
	done chan error
}

func freeAddr(t *testing.T) string {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().String()
}

func envFor(data, addr, heartbeat string) []string {
	return append(os.Environ(),
		"SQLITE_PATH="+filepath.Join(data, "app.db"),
		"SNAPSHOT_PATH="+filepath.Join(data, "snapshot", "app.db"),
		"LISTEN_ADDR="+addr,
		"PUBLIC_URL=http://"+addr,
		"READINGS_WEBHOOK_SECRET="+secretEnv(),
		"HEARTBEAT_PATH="+heartbeat,
	)
}

func start(t *testing.T, bin string, env []string, args ...string) *proc {
	t.Helper()
	p := &proc{cmd: exec.Command(bin, args...), out: &syncBuf{}, done: make(chan error, 1)}
	p.cmd.Env = env
	p.cmd.Stdout, p.cmd.Stderr = p.out, p.out
	if err := p.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() { p.done <- p.cmd.Wait() }()
	t.Cleanup(func() { _ = p.cmd.Process.Kill() })
	return p
}

// stop sends SIGTERM and requires a clean exit within the container's
// stop grace period.
func (p *proc) stop(t *testing.T) {
	t.Helper()
	_ = p.cmd.Process.Signal(syscall.SIGTERM)
	select {
	case err := <-p.done:
		if err != nil {
			t.Fatalf("did not exit cleanly: %v\n%s", err, p.out)
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("still running 10 seconds after SIGTERM\n%s", p.out)
	}
}

func eventually(t *testing.T, what string, within time.Duration, f func() bool) {
	t.Helper()
	deadline := time.Now().Add(within)
	for !f() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func openDB(t *testing.T, data string) *sql.DB {
	t.Helper()
	db, err := sqlitex.Open(filepath.Join(data, "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func count(t *testing.T, db *sql.DB, q string, args ...any) int {
	t.Helper()
	var n int
	if err := db.QueryRow(q, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func sign(id string, ts time.Time, body []byte) http.Header {
	stamp := strconv.FormatInt(ts.Unix(), 10)
	m := hmac.New(sha256.New, secretKey)
	m.Write([]byte(id + "." + stamp + "."))
	m.Write(body)
	h := http.Header{}
	h.Set("webhook-id", id)
	h.Set("webhook-timestamp", stamp)
	h.Set("webhook-signature", "v1,"+base64.StdEncoding.EncodeToString(m.Sum(nil)))
	h.Set("Content-Type", "application/json")
	return h
}

func post(t *testing.T, base, path string, h http.Header, body []byte) int {
	t.Helper()
	req, _ := http.NewRequest("POST", base+path, bytes.NewReader(body))
	for k, v := range h {
		req.Header[k] = v
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	return resp.StatusCode
}

func TestAPIAdmitsOnlySignedFreshDeliveries(t *testing.T) {
	if testing.Short() {
		t.Skip("builds and starts the service")
	}
	bin := build(t, "")
	data := t.TempDir()
	addr := freeAddr(t)
	p := start(t, bin, envFor(data, addr, filepath.Join(data, "hb")))
	base := "http://" + addr
	eventually(t, "/readyz", 20*time.Second, func() bool {
		r, err := http.Get(base + "/readyz")
		if err != nil {
			return false
		}
		r.Body.Close()
		return r.StatusCode == 200
	})
	db := openDB(t, data)
	good := []byte(`{"sensor":"s1","value":21.5}`)
	rows := func() int { return count(t, db, `SELECT count(*) FROM readings`) }

	if st := post(t, base, "/v1/readings", http.Header{}, good); st < 400 || rows() != 0 {
		t.Errorf("an unsigned delivery got %d and left %d rows", st, rows())
	}
	bad := sign("m1", time.Now(), good)
	bad.Set("webhook-signature", "v1,"+base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32)))
	if st := post(t, base, "/v1/readings", bad, good); st < 400 || rows() != 0 {
		t.Errorf("a badly signed delivery got %d and left %d rows", st, rows())
	}
	if st := post(t, base, "/v1/readings", sign("m2", time.Now().Add(-time.Hour), good), good); st < 400 || rows() != 0 {
		t.Errorf("a stale delivery got %d and left %d rows", st, rows())
	}
	// Signed for one body, sent with another.
	if st := post(t, base, "/v1/readings", sign("m3", time.Now(), good), []byte(`{"sensor":"s1","value":99}`)); st < 400 || rows() != 0 {
		t.Errorf("a tampered body got %d and left %d rows", st, rows())
	}
	if st := post(t, base, "/v1/readings", sign("m4", time.Now(), good), good); st != 202 || rows() != 1 {
		t.Fatalf("a good delivery got %d and left %d rows", st, rows())
	}
	// A replay is answered, and stores nothing.
	if st := post(t, base, "/v1/readings", sign("m4", time.Now(), good), good); st != 200 || rows() != 1 {
		t.Errorf("a replay got %d and left %d rows", st, rows())
	}
	// A signed delivery that is not a reading is refused, and can be sent
	// again once corrected.
	junk := []byte(`{"sensor":"s1","value":"hot","extra":1}`)
	if st := post(t, base, "/v1/readings", sign("m5", time.Now(), junk), junk); st != 422 || rows() != 1 {
		t.Errorf("a malformed reading got %d and left %d rows", st, rows())
	}
	// The API has no other doors.
	for _, path := range []string{"/", "/admin", "/notes", "/static/app.css", "/v1/readings/1"} {
		r, err := http.Get(base + path)
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		if r.StatusCode != 404 && r.StatusCode != 405 {
			t.Errorf("GET %s answered %d", path, r.StatusCode)
		}
	}
	if r, err := http.Get(base + "/healthz"); err != nil || r.StatusCode != 200 {
		t.Errorf("/healthz: %v", err)
	}
	hc := exec.Command(bin, "-healthcheck")
	hc.Env = append(os.Environ(), "LISTEN_ADDR="+addr)
	if out, err := hc.CombinedOutput(); err != nil {
		t.Errorf("the healthcheck failed against the running service: %v %s", err, out)
	}
	p.stop(t)
}

const schedulerOnly = "capabilities: [schedule]\nschedules:\n  - name: digest\n    at: \"02:30\"\n    zone: Australia/Melbourne\n    missed: coalesce\n    max_catch_up: 36h\n    overlap: skip\n    attempts: 3\n"

func TestSchedulerOnlyServiceHasNoListenerAndReportsHealthByHeartbeat(t *testing.T) {
	if testing.Short() {
		t.Skip("builds and starts the service")
	}
	bin := build(t, schedulerOnly)
	data := t.TempDir()
	addr := freeAddr(t)
	hb := filepath.Join(data, "hb")
	env := envFor(data, addr, hb)
	check := func() error {
		c := exec.Command(bin, "-healthcheck")
		c.Env = env
		out, err := c.CombinedOutput()
		if err != nil {
			return fmt.Errorf("%v: %s", err, out)
		}
		return nil
	}
	if check() == nil {
		t.Fatal("the healthcheck passed before the service had ever run")
	}
	p := start(t, bin, env)
	eventually(t, "the heartbeat", 20*time.Second, func() bool { return check() == nil })
	if c, err := net.DialTimeout("tcp", addr, 300*time.Millisecond); err == nil {
		c.Close()
		t.Error("a scheduler-only service is listening")
	}
	if !strings.Contains(p.out.String(), "no listener") {
		t.Errorf("the log does not say the service has no listener:\n%s", p.out)
	}
	// A planner that stops ticking turns the container unhealthy.
	old := time.Now().Add(-10 * time.Minute)
	if err := os.Chtimes(hb, old, old); err != nil {
		t.Fatal(err)
	}
	if check() == nil {
		t.Error("a stale heartbeat passed the healthcheck")
	}
	p.stop(t)
}

func TestMissedOccurrenceRunsOnceAfterDowntimeAndOnceAfterRestore(t *testing.T) {
	if testing.Short() {
		t.Skip("builds and starts the service")
	}
	bin := build(t, schedulerOnly)
	data := t.TempDir()
	env := envFor(data, freeAddr(t), filepath.Join(data, "hb"))
	succeeded := func(db *sql.DB) int {
		return count(t, db, `SELECT count(*) FROM sched_run WHERE status = 'succeeded'`)
	}

	// First start: nothing is owed for the time before the schedule existed.
	p := start(t, bin, env)
	db := openDB(t, data)
	eventually(t, "the schedule's first tick", 20*time.Second, func() bool {
		var n int
		return db.QueryRow(`SELECT count(*) FROM sched_state`).Scan(&n) == nil && n == 1
	})
	p.stop(t)
	if n := count(t, db, `SELECT count(*) FROM sched_run`); n != 0 {
		t.Fatalf("%d occurrences on the first start", n)
	}
	db.Close()
	before := copyDir(t, data) // a backup taken now

	// The box was down for three days: the watermark is 78 hours old.
	db = openDB(t, data)
	back := time.Now().UTC().Add(-78 * time.Hour).Truncate(time.Second).Format("2006-01-02T15:04:05Z")
	if _, err := db.Exec(`UPDATE sched_state SET watermark = ?`, back); err != nil {
		t.Fatal(err)
	}
	db.Close()
	p = start(t, bin, env)
	db = openDB(t, data)
	eventually(t, "the newest missed occurrence to run", 20*time.Second, func() bool {
		var n int
		return db.QueryRow(`SELECT count(*) FROM sched_run WHERE status = 'succeeded'`).Scan(&n) == nil && n == 1
	})
	if n := count(t, db, `SELECT count(*) FROM sched_run WHERE status = 'skipped'`); n < 2 {
		t.Errorf("only %d older occurrences were recorded as skipped", n)
	}
	if n := count(t, db, `SELECT count(*) FROM digests`); n != 1 {
		t.Errorf("%d digests written", n)
	}
	var due string
	if err := db.QueryRow(`SELECT due FROM sched_run WHERE status = 'succeeded'`).Scan(&due); err != nil {
		t.Fatal(err)
	}
	p.stop(t)
	db.Close()

	// A restart owes nothing more.
	p = start(t, bin, env)
	time.Sleep(2 * time.Second)
	p.stop(t)
	db = openDB(t, data)
	if succeeded(db) != 1 {
		t.Fatalf("a restart ran something again: %d succeeded", succeeded(db))
	}
	// The operator's evidence.
	st := exec.Command(bin, "-status")
	st.Env = env
	b, err := st.Output()
	if err != nil || !strings.Contains(string(b), `"status": "succeeded"`) || !strings.Contains(string(b), due) {
		t.Errorf("-status does not show the run: %v\n%s", err, b)
	}
	db.Close()

	// Restore the backup taken before the run, with its old watermark made
	// old enough to owe the same occurrence. The occurrence runs again, once.
	restoreDir(t, before, data)
	db = openDB(t, data)
	if _, err := db.Exec(`UPDATE sched_state SET watermark = ?`, back); err != nil {
		t.Fatal(err)
	}
	db.Close()
	p = start(t, bin, env)
	db = openDB(t, data)
	eventually(t, "the restored database to run the occurrence", 20*time.Second, func() bool {
		var n int
		return db.QueryRow(`SELECT count(*) FROM sched_run WHERE status = 'succeeded'`).Scan(&n) == nil && n == 1
	})
	var due2 string
	_ = db.QueryRow(`SELECT due FROM sched_run WHERE status = 'succeeded'`).Scan(&due2)
	if due2 != due {
		t.Errorf("the occurrence after a restore is %s, not %s", due2, due)
	}
	p.stop(t)
}

func copyDir(t *testing.T, src string) string {
	t.Helper()
	dst := t.TempDir()
	ents, _ := os.ReadDir(src)
	for _, e := range ents {
		if e.IsDir() || !strings.HasPrefix(e.Name(), "app.db") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(src, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dst, e.Name()), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dst
}

func restoreDir(t *testing.T, from, to string) {
	t.Helper()
	ents, _ := os.ReadDir(to)
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), "app.db") {
			os.Remove(filepath.Join(to, e.Name()))
		}
	}
	ents, _ = os.ReadDir(from)
	for _, e := range ents {
		b, _ := os.ReadFile(filepath.Join(from, e.Name()))
		if err := os.WriteFile(filepath.Join(to, e.Name()), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}
