package web

import (
	"bytes"
	"fmt"
	"html/template"
	"io/fs"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/uppertoe/vps-app-kit/gateway"
	"github.com/uppertoe/vps-app-kit/secure"
)

// pages holds one parsed template set per page. Files starting with "_" are
// partials: parsed into every page, and renderable on their own for htmx.
type pages struct {
	byName map[string]*template.Template
}

func parsePages(s *Server) (*pages, error) {
	funcs := template.FuncMap{
		"asset": s.static.URL,
		"brand": s.brand.URL,
		"date":  func(t time.Time) string { return t.In(s.zone).Format("2 January 2006, 3:04 pm") },
		"pct":   func(n float64) string { return percent(n, s.site.Units) },
	}
	all, err := fs.Glob(embedded, "templates/*.html")
	if err != nil {
		return nil, err
	}
	var partials []string
	for _, f := range all {
		if strings.HasPrefix(path.Base(f), "_") || path.Base(f) == "layout.html" {
			partials = append(partials, f)
		}
	}
	p := &pages{byName: map[string]*template.Template{}}
	for _, f := range all {
		base := path.Base(f)
		if strings.HasPrefix(base, "_") || base == "layout.html" {
			continue
		}
		t, err := template.New(base).Funcs(funcs).ParseFS(embedded, append([]string{f}, partials...)...)
		if err != nil {
			return nil, fmt.Errorf("template %s: %w", base, err)
		}
		p.byName[base] = t
	}
	partialSet, err := template.New("partials").Funcs(funcs).ParseFS(embedded, partials...)
	if err != nil {
		return nil, err
	}
	p.byName["_partials"] = partialSet
	return p, nil
}

// view is what every page receives.
type view struct {
	Site     Site
	Identity gateway.Identity
	SignedIn bool
	Nonce    string
	// Path is the request's path, so the menu can mark the current page.
	Path  string
	Title string
	Data  any
}

func (s *Server) newView(r *http.Request, title string, data any) view {
	id, ok := gateway.From(r.Context())
	return view{Site: s.site, Identity: id, SignedIn: ok, Nonce: secure.Nonce(r.Context()), Path: r.URL.Path, Title: title, Data: data}
}

// render writes a whole page through layout.html.
func (s *Server) render(w http.ResponseWriter, r *http.Request, status int, page, title string, data any) {
	t, ok := s.pages.byName[page]
	if !ok {
		s.fail(w, r, fmt.Errorf("no page %s", page))
		return
	}
	var buf bytes.Buffer
	if err := t.ExecuteTemplate(&buf, "layout", s.newView(r, title, data)); err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = buf.WriteTo(w)
}

// renderPartial writes one partial, for an htmx response. A refused form
// answers 422: htmx (configured in layout.html) still shows the partial, with
// its error, but reports the request as failed, so the form keeps its text.
// The starter's notes are its only caller; an app that removes them keeps it
// for its own htmx responses (docs/CONVENTIONS.md).
//
//lint:ignore U1000 kept for htmx responses after the starter's notes are removed
func (s *Server) renderPartial(w http.ResponseWriter, r *http.Request, status int, name string, data any) {
	var buf bytes.Buffer
	if err := s.pages.byName["_partials"].ExecuteTemplate(&buf, name, s.newView(r, "", data)); err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = buf.WriteTo(w)
}

// fail logs the error and shows a plain error page. The error itself is
// never shown to the reader.
func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	if s.log != nil {
		s.log.Error("handler failed", "route", r.Pattern, "err", err)
	}
	http.Error(w, "Something went wrong on our side. Please try again in a moment.", http.StatusInternalServerError)
}

// notFound answers a page or record that does not exist, or that the person
// may not reach, with the same 404 page.
func (s *Server) notFound(w http.ResponseWriter, r *http.Request) {
	v := deniedView{
		Heading: "This page could not be found",
		Body:    "If you followed a link, the record it pointed to may have been removed. You can return to the home page.",
	}
	s.render(w, r, http.StatusNotFound, "error.html", v.Heading, v)
}

type deniedView struct {
	Heading string
	Body    string
}

// busy is the router's page for a request it turned away because the app
// was answering as many requests as it can. The router has already set the
// status, Retry-After and no-store. The page must not touch the database.
func (s *Server) busy(w http.ResponseWriter, r *http.Request, message string) {
	v := deniedView{
		Heading: s.site.Title + " is busy at the moment",
		Body:    message,
	}
	s.render(w, r, http.StatusServiceUnavailable, "error.html", v.Heading, v)
}

// deny is the router's refusal page.
func (s *Server) deny(w http.ResponseWriter, r *http.Request, status int) {
	v := deniedView{
		Heading: "You do not have access to this page",
		Body:    "If you need access, you can contact " + s.site.ContactEmail + ".",
	}
	if status == http.StatusUnauthorized {
		v = deniedView{
			Heading: "Sign-in is required",
			Body:    "This page will be available only after you have signed in. Please return to the home page and sign in from there.",
		}
	}
	s.render(w, r, status, "error.html", v.Heading, v)
}

// percent writes a share as the app's pack says: "61%" in member prose,
// and "61 %" with a narrow no-break space (the SI Brochure's spacing) in an
// operator pack (units: si).
func percent(n float64, units string) string {
	v := strconv.FormatFloat(n, 'f', -1, 64)
	if units == "si" {
		return v + "\u202f%"
	}
	return v + "%"
}
