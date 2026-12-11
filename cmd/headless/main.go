// Command headless runs the readings service: only the capabilities that
// internal/headless/service.yaml lists.
//
//	headless               run the service
//	headless -healthcheck  the container's probe (a listener, or the heartbeat)
//	headless -status       print each schedule's recent occurrences as JSON
//	headless -routes       print the API's routes and their access levels
//	headless -caddy        print the Caddy snippet generated from the routes
//	headless -declaration  print the declaration the image carries as a label
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"github.com/uppertoe/vps-app-kit/declaration"
	"github.com/uppertoe/vps-app-kit/router"
	"github.com/uppertoe/vps-app-kit/serve"
	"github.com/uppertoe/vps-app-kit/webhook"

	"github.com/uppertoe/vps-app-template/internal/headless"
)

func main() {
	healthcheck := flag.Bool("healthcheck", false, "probe the service and exit")
	status := flag.Bool("status", false, "print the schedules' evidence and exit")
	routes := flag.Bool("routes", false, "print the routes and exit")
	caddy := flag.Bool("caddy", false, "print the Caddy snippet and exit")
	decl := flag.Bool("declaration", false, "print the declaration and exit")
	flag.Parse()

	cfg, err := headless.Load()
	if err != nil {
		fatal(err)
	}
	m, err := headless.Manifest()
	if err != nil {
		fatal(err)
	}
	env := headless.Env{
		SQLitePath:    envOr("SQLITE_PATH", "/data/app.db"),
		SnapshotPath:  envOr("SNAPSHOT_PATH", "/data/snapshot/app.db"),
		ListenAddr:    envOr("LISTEN_ADDR", ":8080"),
		PublicURL:     envOr("PUBLIC_URL", ""),
		WebhookSecret: envOr("READINGS_WEBHOOK_SECRET", ""),
		HeartbeatPath: envOr("HEARTBEAT_PATH", "/tmp/heartbeat"),
	}
	if *healthcheck {
		os.Exit(headless.Healthcheck(cfg, env))
	}
	log := serve.Logger()

	if *routes || *caddy || *decl {
		rt := headless.RouteList(cfg)
		switch {
		case *routes:
			fmt.Print(rt.Table())
		case *decl:
			d, err := declaration.Build(m, rt)
			if err != nil {
				fatal(err)
			}
			b, err := d.JSON()
			if err != nil {
				fatal(err)
			}
			os.Stdout.Write(b)
		default:
			out, err := rt.Caddy(router.Site{Name: m.Name, Host: m.SiteHost(), Port: m.Port, Label: m.Title})
			if err != nil {
				fatal(err)
			}
			fmt.Print(out)
		}
		return
	}

	var secret []byte
	if cfg.Has(headless.CapAPI) {
		if env.PublicURL == "" {
			fatal(fmt.Errorf("PUBLIC_URL must be set"))
		}
		if secret, err = webhook.DecodeStandardSecret(env.WebhookSecret); err != nil || len(secret) < webhook.MinSecretBytes {
			fatal(headless.ErrNoSecret)
		}
	}
	ctx := context.Background()
	s, err := headless.Build(ctx, cfg, env, log)
	if err != nil {
		fatal(err)
	}
	defer s.Close()
	if *status {
		st, err := s.Status(ctx)
		if err != nil {
			fatal(err)
		}
		b, _ := json.MarshalIndent(st, "", "  ")
		fmt.Println(string(b))
		return
	}
	if err := s.Run(ctx, secret); err != nil {
		fatal(err)
	}
}

func envOr(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "headless:", err)
	os.Exit(1)
}
