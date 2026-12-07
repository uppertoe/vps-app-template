package main

import (
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/uppertoe/vps-app-kit/sqlitex"
)

// During a blue/green deploy the old and the new container run for a while
// against one database file. This test starts the built app twice on one
// data directory and checks what a deploy relies on: both processes become
// ready, a note saved through one is read through the other, one process
// alone holds the snapshot lease, and both stop cleanly.
func TestTwoInstancesShareOneDataDirectory(t *testing.T) {
	if testing.Short() {
		t.Skip("builds and starts the app")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "server")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	data := filepath.Join(dir, "data")
	blue, blueURL := startInstance(t, bin, data)
	waitReady(t, blueURL) // blue migrates first, as the old container has
	green, greenURL := startInstance(t, bin, data)
	waitReady(t, greenURL)

	addNote(t, blueURL, "Saved through blue")
	addNote(t, greenURL, "Saved through green")
	for _, base := range []string{blueURL, greenURL} {
		page := get(t, base+"/notes")
		for _, want := range []string{"Saved through blue", "Saved through green"} {
			if !strings.Contains(page, want) {
				t.Errorf("%s/notes does not show %q", base, want)
			}
		}
	}

	// Both are active now that traffic has reached them, and only one may
	// hold the snapshot lease.
	db, err := sqlitex.Open(filepath.Join(data, "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	holder := ""
	deadline := time.Now().Add(10 * time.Second)
	for {
		err := db.QueryRow(`SELECT holder FROM kit_leases WHERE name = 'snapshot' AND expires_at > ?`, time.Now().UnixMilli()).Scan(&holder)
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("nobody took the snapshot lease: %v", err)
		}
		time.Sleep(50 * time.Millisecond)
	}
	for range 10 {
		var now string
		if err := db.QueryRow(`SELECT holder FROM kit_leases WHERE name = 'snapshot'`).Scan(&now); err != nil {
			t.Fatal(err)
		}
		if now != holder {
			t.Fatalf("the snapshot lease moved from %s to %s while both were running", holder, now)
		}
		time.Sleep(100 * time.Millisecond)
	}
	if _, err := os.Stat(filepath.Join(data, "snapshot", "app.db")); err != nil {
		t.Errorf("the lease holder wrote no snapshot: %v", err)
	}

	for name, cmd := range map[string]*exec.Cmd{"blue": blue, "green": green} {
		if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
			t.Fatal(err)
		}
		if err := cmd.Wait(); err != nil {
			t.Errorf("%s did not stop cleanly: %v", name, err)
		}
	}
}

// startInstance runs the app on a free port with its database in data.
func startInstance(t *testing.T, bin, data string) (*exec.Cmd, string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	base := "http://" + addr
	cmd := exec.Command(bin)
	cmd.Env = append(os.Environ(),
		"LISTEN_ADDR="+addr, "PUBLIC_URL="+base,
		"SQLITE_PATH="+filepath.Join(data, "app.db"),
		"SNAPSHOT_PATH="+filepath.Join(data, "snapshot", "app.db"),
		"EMAIL_BACKEND=off", "TIME_ZONE=UTC")
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	})
	return cmd, base
}

func waitReady(t *testing.T, base string) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		res, err := http.Get(base + "/readyz")
		if err == nil {
			res.Body.Close()
			if res.StatusCode == http.StatusOK {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s did not become ready: %v", base, err)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// identify sets the headers the gateway would, for a person with the user
// role.
func identify(r *http.Request) {
	r.Header.Set("Remote-Email", "person@example.org")
	r.Header.Set("Remote-User", "person@example.org")
	r.Header.Set("Remote-Roles", "user")
}

func addNote(t *testing.T, base, body string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, base+"/notes", strings.NewReader(url.Values{"body": {body}}.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	identify(req)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", base)
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.Header.Set("HX-Request", "true")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(res.Body)
		t.Fatalf("saving a note through %s: %d %s", base, res.StatusCode, b)
	}
}

func get(t *testing.T, u string) string {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		t.Fatal(err)
	}
	identify(req)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("GET %s: %d", u, res.StatusCode)
	}
	return string(b)
}
