// Package web holds the app's pages. Routes are registered in one place,
// Routes below, each with its access level; the Caddy snippet in deploy/ is
// generated from the same list (make generate).
package web

import (
	"embed"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"time"

	"github.com/uppertoe/vps-app-kit/access"
	"github.com/uppertoe/vps-app-kit/assets"
	"github.com/uppertoe/vps-app-kit/gateway"
	"github.com/uppertoe/vps-app-kit/jobs"
	"github.com/uppertoe/vps-app-kit/mail"
	"github.com/uppertoe/vps-app-kit/ownership"
	"github.com/uppertoe/vps-app-kit/router"

	"github.com/uppertoe/vps-app-template/brand"
	"github.com/uppertoe/vps-app-template/internal/config"
	"github.com/uppertoe/vps-app-template/internal/store"
)

//go:embed static all:templates
var embedded embed.FS

// AdminRole is the app role that opens the admin pages. It is declared under
// roles in app.yaml, and the gateway's admin pages decide who holds it.
const AdminRole = "admin"

// Deps are what the server is built from. main.go fills every field.
type Deps struct {
	Config config.Config
	Store  *store.Store
	Log    *slog.Logger
	// HTTP is the only client for outside services. It reaches only the
	// hosts listed under outbound in app.yaml (see docs/RECIPES.md).
	HTTP *http.Client
	// Mail sends email: through SES, to the log, or nowhere, as
	// EMAIL_BACKEND says.
	Mail mail.Sender
	// Members reads a group's members from the gateway, for work done when
	// nobody is signed in. It answers ErrMembersNotConfigured until the
	// platform owner has enabled it for the app (see docs/RECIPES.md).
	Members *gateway.MembersClient
	// Jobs is the queue for work done outside a request. Register each
	// kind's handler in New, before the app starts (see docs/RECIPES.md).
	Jobs *jobs.Queue
	Site Site
}

// Server holds what the handlers share.
type Server struct {
	cfg   config.Config
	store *store.Store
	// own checks which records a person may reach within a page, under
	// records in app.yaml (see docs/RECIPES.md).
	own     *ownership.Policy
	log     *slog.Logger
	http    *http.Client
	mail    mail.Sender
	members *gateway.MembersClient
	static  *assets.Set
	brand   *assets.Set
	pages   *pages
	site    Site
	// zone is the app's time zone, TIME_ZONE: dates and times are shown
	// in it and read in it (see "Dates, times and time zones" in
	// docs/RECIPES.md).
	zone *time.Location
}

// Site is what every page shows about the app.
type Site struct {
	// Name is app.yaml's name, which the gateway signs each identity for.
	Name             string
	Title            string
	Organisation     string
	ContactEmail     string
	HealthUnattested bool
	AuthURL          string
	// SignOutURL is the gateway's sign-out page, carrying this app's home
	// page as rd, so that signing in again returns here rather than to the
	// gateway's welcome page. New sets it from AuthURL and PUBLIC_URL.
	SignOutURL string
	AdminRole  string
	// DataClass is app.yaml's data_class: none, personal or health.
	DataClass string
	// Pack is brand.yaml's pack, the organisation's shared brand, or empty
	// when the app uses its own palette.
	Pack string
	// HeadingFont is the heading font's path under the brand files, for the
	// layout's preload; empty when the headings use the body font.
	HeadingFont string

	// Native is true when brand.yaml names a version 2 pack. Only then does
	// the layout load native.css and native.js and draw the native shell
	// (the small title, the tab bar and the account sheet). With a version
	// 1 pack or the app's own palette, every page renders exactly as it did
	// before version 2 packs existed (testdata/v1/ holds that output).
	Native bool
	// BodyFont is the body font's path under the brand files, for the
	// layout's preload, when a version 2 pack chooses the body face. Empty
	// keeps the version 1 preload of Atkinson Hyperlegible Next.
	BodyFont string
	// The version 2 pack's keyword choices, which native.css reads from
	// attributes on <body>: material (layers, glass, paper or sheet),
	// navigation on wide screens (top or sidebar), texture (none or edge),
	// states (symbols or shapes), units (plain or si) and the masthead
	// (plain, or band to keep the pack's header band in the bar).
	Material, Navigation, Texture, States, Units, Masthead string
}

// New builds the server. Store may be nil when only the route list is
// needed (make generate), since no handler runs then.
func New(d Deps) (*Server, error) {
	staticFS, _ := fs.Sub(embedded, "static")
	static, err := assets.New(staticFS, "/static/")
	if err != nil {
		return nil, err
	}
	brandSet, err := assets.New(brand.Files(), "/brand/")
	if err != nil {
		return nil, err
	}
	if d.Log == nil {
		d.Log = slog.Default()
	}
	d.Site.AdminRole = AdminRole
	if d.Site.AuthURL != "" && d.Config.PublicURL != "" {
		d.Site.SignOutURL = d.Site.AuthURL + "/logout?rd=" + url.QueryEscape(d.Config.PublicURL+"/")
	} else if d.Site.AuthURL != "" {
		d.Site.SignOutURL = d.Site.AuthURL + "/logout"
	}
	s := &Server{cfg: d.Config, store: d.Store, log: d.Log, http: d.HTTP, mail: d.Mail, members: d.Members,
		static: static, brand: brandSet, site: d.Site, zone: d.Config.Zone}
	if s.zone == nil {
		s.zone = time.UTC
	}
	if d.Store != nil {
		s.own = d.Store.Records()
	}
	s.pages, err = parsePages(s)
	if err != nil {
		return nil, err
	}
	return s, nil
}

// Routes registers every route. Read it as the app's access policy: each
// line says who may reach a path. Add a route here and run make generate.
func (s *Server) Routes() *router.Router {
	rt := router.New(router.Options{PublicOrigin: s.cfg.PublicURL, App: s.site.Name, Log: s.log, Deny: s.deny,
		AppName: s.site.Title, Busy: s.busy})

	rt.Handle("GET /static/", access.Public("stylesheets, scripts and fonts"), s.static.Handler())
	rt.Handle("GET /brand/", access.Public("logo and icons"), s.brand.Handler())
	rt.HandleFunc("GET /{$}", access.Public("the landing page"), s.home)
	rt.HandleFunc("GET /privacy", access.Public("the privacy policy"), s.privacy)

	rt.HandleFunc("GET /notes", access.Role("user"), s.notes)
	rt.HandleFunc("POST /notes", access.Role("user"), s.addNote)

	rt.HandleFunc("GET /admin", access.Role(AdminRole), s.admin)

	s.devRoutes(rt)

	return rt
}

// Handler is Routes as an http.Handler.
func (s *Server) Handler() http.Handler { return s.Routes() }
