// Package gateway stands in for the sign-in gateway during make perf, for
// an app that keeps its records apart for each workspace (tenancy in
// app.yaml). Such an app runs only in enforce and refuses any identity the
// gateway has not signed, so k6 cannot reach it with bare identity headers.
//
// make perf builds this test into bin/perf-gateway and runs it in front of
// the app. It makes a throwaway signing key, writes the public half to
// PERF_GATEWAY_KEYS for the app to load, and passes every request on to
// PERF_GATEWAY_APP. A request that names a person in Remote-Email is signed
// for the app named in app.yaml, in the workspace its Remote-Tenant names,
// or tenant-a when it names none, as the gateway and Caddy do on a server.
// Any assertion the request carried is replaced. A request that names
// nobody goes on unsigned, as a visitor's does.
//
// It never runs in make test, because it skips without its three settings.
// Run by hand without them, outside go test, it says which it needs and
// exits 2, rather than passing as an empty test run.
package gateway

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"testing"

	"github.com/uppertoe/vps-app-kit/gateway"
	"github.com/uppertoe/vps-app-kit/testkit"

	app "github.com/uppertoe/vps-app-template"
)

// standIn is the stand-in's handler. A request that names a person in
// Remote-Email is signed, as the gateway signs it, after any assertion it
// carried is dropped. A request that names nobody goes on with every
// Remote-* header removed, so nothing a client sends reaches the app as
// though the gateway had said it.
func standIn(signer *testkit.Signer, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Del(gateway.HeaderAssertion)
		email := r.Header.Get(gateway.HeaderEmail)
		if email == "" {
			for name := range r.Header {
				if n := strings.ToLower(name); strings.HasPrefix(n, "remote-") || strings.HasPrefix(n, "remote_") || strings.HasPrefix(n, "remote.") {
					delete(r.Header, name)
				}
			}
			next.ServeHTTP(w, r)
			return
		}
		if r.Header.Get(gateway.HeaderUser) == "" {
			r.Header.Set(gateway.HeaderUser, email)
		}
		if r.Header.Get(gateway.HeaderTenant) == "" {
			r.Header.Set(gateway.HeaderTenant, testkit.TenantA)
		}
		signer.Sign(r)
		next.ServeHTTP(w, r)
	})
}

// A request that names nobody reaches the app with no Remote-* header at
// all; a named one reaches it signed, in tenant-a unless it names another.
func TestStandInHeaders(t *testing.T) {
	signer := testkit.SignedIdentity(t, "starterapp")
	var got http.Header
	echo := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { got = r.Header.Clone() })
	h := standIn(signer, echo)

	r := httptest.NewRequest(http.MethodGet, "/", nil)
	for _, k := range []string{"Remote-User", "Remote-Roles", "Remote-Groups", "Remote-Tenant", "Remote-Assertion", "Remote-Name", "Remote_User", "remote.roles"} {
		r.Header[k] = []string{"forged"}
	}
	r.Header.Set("Accept", "text/html")
	h.ServeHTTP(httptest.NewRecorder(), r)
	for name := range got {
		if strings.HasPrefix(strings.ToLower(name), "remote") {
			t.Errorf("a request that names nobody reached the app with %s: %q", name, got[name])
		}
	}
	if got.Get("Accept") != "text/html" {
		t.Errorf("the stand-in dropped an ordinary header: %v", got)
	}

	r = httptest.NewRequest(http.MethodGet, "/", nil)
	r.Header.Set(gateway.HeaderEmail, "person1@example.org")
	r.Header.Set(gateway.HeaderRoles, "user")
	r.Header.Set(gateway.HeaderAssertion, "forged")
	h.ServeHTTP(httptest.NewRecorder(), r)
	if a := got.Get(gateway.HeaderAssertion); a == "" || a == "forged" {
		t.Errorf("a named request was not signed afresh: %q", a)
	}
	if got.Get(gateway.HeaderUser) != "person1@example.org" || got.Get(gateway.HeaderTenant) != testkit.TenantA {
		t.Errorf("a named request reached the app as %q in %q", got.Get(gateway.HeaderUser), got.Get(gateway.HeaderTenant))
	}
}

// settings are the three the stand-in needs.
var settings = []string{"PERF_GATEWAY_ADDR", "PERF_GATEWAY_APP", "PERF_GATEWAY_KEYS"}

// TestMain refuses to start the stand-in without its settings when the
// binary is run by hand. go test always passes -test.paniconexit0, so
// under go test the test skips instead.
func TestMain(m *testing.M) {
	underGoTest := false
	for _, a := range os.Args[1:] {
		if a == "-test.paniconexit0" || a == "--test.paniconexit0" {
			underGoTest = true
		}
	}
	if !underGoTest {
		var missing []string
		for _, k := range settings {
			if os.Getenv(k) == "" {
				missing = append(missing, k)
			}
		}
		if len(missing) > 0 {
			fmt.Fprintf(os.Stderr, "perf-gateway: the stand-in for the gateway needs %v; make perf sets them (scripts/perf.sh)\n", missing)
			os.Exit(2)
		}
	}
	os.Exit(m.Run())
}

func TestPerfGateway(t *testing.T) {
	addr, target, keys := os.Getenv("PERF_GATEWAY_ADDR"), os.Getenv("PERF_GATEWAY_APP"), os.Getenv("PERF_GATEWAY_KEYS")
	if addr == "" || target == "" || keys == "" {
		t.Skip("make perf runs this with PERF_GATEWAY_ADDR, PERF_GATEWAY_APP and PERF_GATEWAY_KEYS set")
	}
	m, err := app.Manifest()
	if err != nil {
		t.Fatal(err)
	}
	upstream, err := url.Parse(target)
	if err != nil || upstream.Scheme != "http" || upstream.Host == "" {
		t.Fatalf("PERF_GATEWAY_APP must be the app's http:// address, not %q", target)
	}
	signer := testkit.SignedIdentity(t, m.Name)
	// The app loads the key set from keys, which outlives this test's
	// temporary directory. It is written whole, then renamed, so the app
	// never reads half a file.
	b, err := os.ReadFile(os.Getenv(gateway.EnvSigningKeysFile))
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keys+".tmp", b, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(keys+".tmp", keys); err != nil {
		t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(upstream)
	srv := &http.Server{Handler: standIn(signer, proxy)}
	go srv.Serve(ln)
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGTERM, syscall.SIGINT)
	<-stop
	srv.Close()
}
