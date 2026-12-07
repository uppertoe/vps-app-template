// Command server runs the app.
//
//	server               serve on LISTEN_ADDR
//	server -healthcheck  probe the running server (the container healthcheck)
//	server -routes       print every route and its access level
//	server -caddy        print the Caddy snippet generated from the routes
//	server -connections  print design-docs/connections.md from app.yaml
//	server -records      print design-docs/records.md from app.yaml and the code
//	server -declaration  print deploy/declaration.json, which the image carries
//	                     as a label for the server's policy check
//	server -members G    print group G's members as the gateway gives them to
//	                     this app (run inside the container to check the wiring)
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"sync/atomic"
	"time"

	"github.com/uppertoe/vps-app-kit/declaration"
	"github.com/uppertoe/vps-app-kit/egress"
	"github.com/uppertoe/vps-app-kit/gateway"
	"github.com/uppertoe/vps-app-kit/jobs"
	"github.com/uppertoe/vps-app-kit/lease"
	"github.com/uppertoe/vps-app-kit/lifecycle"
	"github.com/uppertoe/vps-app-kit/mail"
	"github.com/uppertoe/vps-app-kit/ownership"
	"github.com/uppertoe/vps-app-kit/router"
	"github.com/uppertoe/vps-app-kit/serve"
	"github.com/uppertoe/vps-app-kit/sqlitex"

	app "github.com/uppertoe/vps-app-template"
	"github.com/uppertoe/vps-app-template/brand"
	"github.com/uppertoe/vps-app-template/internal/config"
	"github.com/uppertoe/vps-app-template/internal/store"
	"github.com/uppertoe/vps-app-template/internal/web"
)

// logSQLiteCounters is false in the perf build, whose profiler reads the
// counters instead; a read resets the longest transaction.
var logSQLiteCounters = true

// perfCounters lets the perf build's profiler read the database's counters.
var perfCounters atomic.Pointer[func() sqlitex.CounterSnapshot]

func main() {
	healthcheck := flag.Bool("healthcheck", false, "probe the running server and exit")
	routes := flag.Bool("routes", false, "print the routes and exit")
	caddy := flag.Bool("caddy", false, "print the generated Caddy snippet and exit")
	connections := flag.Bool("connections", false, "print the connections page and exit")
	records := flag.Bool("records", false, "print the records page and exit")
	decl := flag.Bool("declaration", false, "print the app's declaration and exit")
	members := flag.String("members", "", "print a group's members as the gateway gives them to this app, and exit")
	checkZone := flag.String("check-zone", "", "check that a time zone's name is known, such as Australia/Melbourne, and exit")
	flag.Parse()

	if *checkZone != "" {
		if _, err := config.Zone(*checkZone); err != nil {
			fatal(err)
		}
		return
	}

	if *healthcheck {
		serve.Healthcheck(envOr("LISTEN_ADDR", ":8080"))
	}
	m, err := app.Manifest()
	if err != nil {
		fatal(err)
	}
	if *connections {
		fmt.Print(m.ConnectionsPage())
		return
	}
	if *records {
		// Every ownership.Unrestricted reason is registered when the
		// program starts, from the store's and the handlers' package-level
		// variables, so the page lists them all without a database.
		fmt.Print(ownership.Page(m))
		return
	}
	if *members != "" {
		mc, err := gateway.NewMembersClient(envOr("GATEWAY_MEMBERS_URL", ""), envOr("GATEWAY_MEMBERS_TOKEN", ""))
		if err != nil {
			fatal(err)
		}
		list, err := mc.Members(context.Background(), *members)
		if err != nil {
			fatal(err)
		}
		fmt.Printf("%d members of %s\n", len(list), *members)
		for _, a := range list {
			fmt.Println(a)
		}
		return
	}
	b, err := brand.Load()
	if err != nil {
		fatal(err)
	}
	site := web.Site{Name: m.Name, Title: m.Title, Organisation: b.Organisation, ContactEmail: b.ContactEmail,
		HealthUnattested: app.HealthUnattested(m), DataClass: string(m.DataClass),
		Pack: b.Pack.Name, HeadingFont: b.HeadingFont()}
	if v, ok := b.PackV2(); ok {
		site.Native, site.BodyFont = true, b.BodyFont()
		site.Material, site.Navigation, site.Texture, site.States, site.Units = v.Material, v.Navigation, v.Texture, v.States, v.Units
		site.Masthead = v.Masthead
		if site.Masthead == "" {
			site.Masthead = "plain"
		}
	}

	if *routes || *caddy || *decl {
		// The route list needs no database or settings.
		srv, err := web.New(web.Deps{Config: config.Config{PublicURL: "https://generate.invalid"}, Site: site})
		if err != nil {
			fatal(err)
		}
		rt := srv.Routes()
		if *routes {
			fmt.Print(rt.Table())
			return
		}
		if *decl {
			d, err := declaration.Build(m, rt)
			if err != nil {
				fatal(err)
			}
			b, err := d.JSON()
			if err != nil {
				fatal(err)
			}
			os.Stdout.Write(b)
			return
		}
		roles := make([]router.RoleDecl, 0, len(m.Roles))
		for _, r := range m.Roles {
			roles = append(roles, router.RoleDecl{Name: r.Name, Label: r.Label})
		}
		out, err := rt.Caddy(router.Site{Name: m.Name, Host: m.SiteHost(), Port: m.Port,
			MemberGroups: m.Members, Label: m.Title, Roles: roles})
		if err != nil {
			fatal(err)
		}
		fmt.Print(out)
		return
	}

	log := serve.Logger()
	cfg, err := config.Load()
	if err != nil {
		fatal(err)
	}
	site.AuthURL = cfg.AuthURL
	for _, w := range cfg.Warnings() {
		log.Warn(w)
	}
	if site.HealthUnattested {
		log.Warn("this app holds health information and no attestation is recorded; every page shows the prototype banner", "attestation", m.HealthAttestation)
	}
	ctx := context.Background()
	// The app's stages, from starting to stopped (the kit's lifecycle
	// package). Background work starts only once the app is active, so a
	// new container that a deploy removes after a failed check never ran a
	// job.
	lc := lifecycle.New(lifecycle.Options{Log: log})
	st, err := store.Open(ctx, cfg.SQLitePath)
	if err != nil {
		fatal(err)
	}
	defer st.Close()
	lc.Check("database", st.Ready)
	// The database's waits, retries, slow transactions and a large WAL, in
	// the log once a minute when there is something to report. The perf
	// build reads the same counters itself, so it leaves this off.
	if logSQLiteCounters {
		go st.LogCounters(ctx, time.Minute, log)
	}
	counters := st.Counters
	perfCounters.Store(&counters)

	// The hourly snapshot the backup reads. During a deploy two containers
	// share the database, so the snapshot takes a lease and only one of
	// them writes it.
	snapLease, err := st.Lease(ctx, "snapshot", lease.Options{Log: log})
	if err != nil {
		fatal(err)
	}
	lc.OnActive("snapshot", func(ctx context.Context) error {
		return snapLease.Run(ctx, func(ctx context.Context) error {
			snapshotLoop(ctx, log, st.Path(), cfg.SnapshotPath)
			return nil
		})
	})

	// Work done outside a request goes on the job queue (docs/RECIPES.md).
	queue, err := st.Jobs(ctx, jobs.Options{Log: log})
	if err != nil {
		fatal(err)
	}

	membersClient, err := gateway.NewMembersClient(cfg.MembersURL, cfg.MembersToken)
	if err != nil {
		fatal(err)
	}
	srv, err := web.New(web.Deps{
		Members: membersClient,
		Config:  cfg,
		Store:   st,
		Jobs:    queue,
		Log:     log,
		HTTP:    egress.New(m.Hosts()),
		Mail:    mailer(cfg, log),
		Site:    site,
	})
	if err != nil {
		fatal(err)
	}
	lc.OnActive("jobs", queue.Run)
	lc.Started()
	if err := serve.RunWith(ctx, serve.Options{
		Addr:          cfg.ListenAddr,
		Handler:       lc.Track(srv.Handler()),
		Log:           log,
		Ready:         lc.Ready,
		OnDrain:       lc.Drain,
		AfterShutdown: lc.Wait,
	}); err != nil {
		fatal(err)
	}
}

// snapshotLoop writes the hourly copy the backup reads.
func snapshotLoop(ctx context.Context, log *slog.Logger, dbPath, dest string) {
	sqlitex.SnapshotEvery(ctx, dbPath, dest, time.Hour, func(err error) {
		log.Error("snapshot failed", "err", err)
	})
}

// mailer picks the email back end from EMAIL_BACKEND.
func mailer(cfg config.Config, log *slog.Logger) mail.Sender {
	switch cfg.EmailBackend {
	case "smtp":
		return mail.SMTP{Host: cfg.SMTPHost, Port: 587, Username: cfg.SMTPUser, Password: cfg.SMTPPass}
	case "log":
		return mail.Log{Logger: log}
	}
	return noMail{}
}

// noMail refuses to send, so a feature that sends email fails visibly when
// EMAIL_BACKEND is off rather than dropping the message.
type noMail struct{}

func (noMail) Send(context.Context, mail.Message) error {
	return errors.New("email is off (EMAIL_BACKEND=off)")
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "starterapp:", err)
	os.Exit(1)
}
