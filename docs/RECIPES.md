# Recipes

Worked examples of the changes an app most often needs. Each one follows the
rules in `AGENTS.md`, and each one compiles as written. After any of them,
run `make test`, `make lint` and `make generate`, and commit what changed.

## A page for signed-in people

Register the route with its access level in `Routes`
(`internal/web/server.go`):

```go
rt.HandleFunc("GET /rota", access.Role("user"), s.rota)
```

Write the handler in a file named after the area of the site, such as
`internal/web/rota.go`:

```go
package web

import (
	"net/http"

	"github.com/uppertoe/vps-app-kit/gateway"
)

func (s *Server) rota(w http.ResponseWriter, r *http.Request) {
	id, _ := gateway.From(r.Context()) // who is signed in
	s.render(w, r, http.StatusOK, "rota.html", "Rota", map[string]any{"Name": id.Display()})
}
```

Then add `internal/web/templates/rota.html`:

```html
{{define "content"}}
<h1>Rota</h1>
<p>You are signed in as {{.Data.Name}}.</p>
{{end}}
```

Run `make generate`: the new path appears in the Caddy snippet with the same
guard. Add the page to `PAGES` in `e2e/browser_check.py`, and add a test in
`internal/web/web_test.go` that requests it as someone who should be admitted
and as someone who should not.

## A page for one role

Declare the role under `roles` in `app.yaml`, with the label the sign-in
service's administrator will see:

```yaml
roles:
  - name: reviewer
    label: Reviewer
  - name: coordinator
    label: Coordinator
```

Then name it on the route:

```go
rt.HandleFunc("GET /reports", access.Role("reviewer"), s.reports)
```

The sign-in service's administrator decides who holds each role, on the
app's page there: everyone at one organisation's domain, a list, or named
people. The app never stores who holds a role. To show something only to a
role's holders within a page, test it in the template with
`{{if .Identity.HasRole "reviewer"}}`.

## Pages under one path share one access level

Caddy guards by path prefix. A route with a wildcard, such as
`/cases/{id}`, guards everything under `/cases/`, so a coordinators-only
action cannot live at `/cases/{id}/select` while staff read
`/cases/{id}`; `make generate` stops with an error naming the two routes.
Give actions with a narrower level their own prefix:

```go
rt.HandleFunc("GET /cases/{id}", access.Role("user"), s.showCase)
rt.HandleFunc("POST /selection/{id}", access.Role("coordinator"), s.setSelection)
```

## A change to the database

Add a new numbered file; never edit one that has been merged.
`internal/store/migrations/0002_bookings.sql`:

```sql
CREATE TABLE bookings (
    id         INTEGER PRIMARY KEY,
    starts_on  TEXT NOT NULL, -- YYYY-MM-DD
    room_name  TEXT NOT NULL
);
CREATE INDEX bookings_starts_on ON bookings(starts_on);
```

Then a file for the concern, `internal/store/bookings.go`. Every value is a
parameter:

```go
package store

import "context"

// Booking is one room booking.
type Booking struct {
	ID       int64
	StartsOn string
	RoomName string
}

// BookingsFrom lists the bookings on or after a date, earliest first.
func (s *Store) BookingsFrom(ctx context.Context, day string) ([]Booking, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, starts_on, room_name FROM bookings WHERE starts_on >= ? ORDER BY starts_on`, day)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Booking
	for rows.Next() {
		var b Booking
		if err := rows.Scan(&b.ID, &b.StartsOn, &b.RoomName); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}
```

The store holds one connection, so read every row into a slice, as above,
before issuing another query.

## Removing the starter's notes

The shared notes show the patterns and pass every check, so keep them until
the app has its own first page. Then remove them in one change:

1. In `internal/web/server.go`, delete the two `/notes` routes, and make sure
   another route still uses `access.Role("user")`, as `AGENTS.md` requires.
   Delete the notes handlers from `internal/web/handlers.go`, and the
   templates `notes.html` and `_note_list.html`. Keep `renderPartial` in
   `render.go` for the app's own htmx responses.
2. Delete `internal/store/notes.go` and the notes tests in
   `internal/store/store_test.go` and `internal/web/web_test.go`.
3. Remove the `notes` entry under `records` in `app.yaml`, the `note.*` rows
   in `design-docs/access-matrix.md`, and their requests in `matrixActions`
   in `internal/web/access_matrix_test.go`.
4. Remove the links to `/notes` from `layout.html` and `home.html`, and the
   note count from `admin.html` and from the `admin` handler.
   Point the requests in `perf/k6/browse.js` and `perf/k6/write.js` at the
   app's own pages, or delete `write.js` until the app has a form to test.
5. Add a migration, such as `internal/store/migrations/0002_drop_notes.sql`,
   whose one statement is `DROP TABLE notes;`. Never edit or delete
   `0001_init.sql`: once it has run anywhere, the app refuses to start on a
   changed migration, and CI fails on one.
6. Run `make generate`, commit what it changed, and run `make ci`.

`e2e/browser_check.py` skips its notes steps once `/notes` answers 404. Add
the app's own pages to its `PAGES` list. The made-up notes in
`elements.html` only illustrate the design elements, and may stay.

## Records that belong to one person

The starter's notes are shared: everyone who can sign in reads them all, and
`app.yaml` declares them `public` under `records`. When a record belongs to
one person, declare its table there as well, with who may read it and who may
change it, and agree both rules with the author first:

```yaml
records:
  - table: drafts
    label: Drafts
    owner: owner_email
    read: private
    change: private
```

`private` admits only the person who added the record. `managed:admin` would
also admit everyone who holds the admin role, and `role:reviewer` every holder
of the reviewer role, on every record. A break-glass card and a device on the
organisation's network name nobody, so they never pass `private` or
`managed`.

`internal/store/migrations/0003_drafts.sql`:

```sql
CREATE TABLE drafts (
    id          INTEGER PRIMARY KEY,
    owner_email TEXT NOT NULL, -- from ownership's Create grant, never from a form
    body        TEXT NOT NULL CHECK (length(body) BETWEEN 1 AND 2000),
    created_at  TEXT NOT NULL
);
CREATE INDEX drafts_owner ON drafts(owner_email);
```

`internal/store/drafts.go`. Every function that reads or changes a draft
takes an `ownership.Scope` or an `ownership.Grant`, which a handler gets only
by checking, so a handler that forgets to check does not compile:

```go
package store

import (
	"context"
	"errors"
	"strings"

	"github.com/uppertoe/vps-app-kit/ownership"
)

// Draft is one person's draft.
type Draft struct {
	ID   int64
	Body string
}

// ErrDraftEmpty is returned for an empty draft.
var ErrDraftEmpty = errors.New("a draft must not be empty")

// Drafts lists the drafts in the scope, newest first. The scope from
// ownership's Visible holds only the signed-in person's drafts.
func (s *Store) Drafts(ctx context.Context, scope ownership.Scope) ([]Draft, error) {
	cond, args, err := scope.Where("drafts")
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, body FROM drafts WHERE `+cond+` ORDER BY id DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Draft
	for rows.Next() {
		var d Draft
		if err := rows.Scan(&d.ID, &d.Body); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// AddDraft saves a draft owned by the person the grant names.
func (s *Store) AddDraft(ctx context.Context, g ownership.Grant, body string) (int64, error) {
	owner, err := g.Owner("drafts")
	if err != nil {
		return 0, err
	}
	if body = strings.TrimSpace(body); body == "" {
		return 0, ErrDraftEmpty
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO drafts(owner_email, body, created_at) VALUES (?, ?, ?)`, owner, body, now())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// DeleteDraft deletes the draft the grant names.
func (s *Store) DeleteDraft(ctx context.Context, g ownership.Grant) error {
	id, err := g.Record("drafts", ownership.Edit)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `DELETE FROM drafts WHERE id = ?`, id)
	return err
}
```

The routes, in `Routes`:

```go
rt.HandleFunc("GET /drafts", access.Role("user"), s.drafts)
rt.HandleFunc("POST /drafts", access.Role("user"), s.addDraft)
rt.HandleFunc("POST /drafts/{id}/delete", access.Role("user"), s.deleteDraft)
```

The handlers ask `s.own` before each call. `s.refuse` answers a draft that
does not exist and one that belongs to someone else with the same 404 page:

```go
package web

import (
	"net/http"

	"github.com/uppertoe/vps-app-kit/ownership"
)

func (s *Server) drafts(w http.ResponseWriter, r *http.Request) {
	scope, err := s.own.Visible(r.Context(), "drafts")
	if err != nil {
		s.refuse(w, r, err)
		return
	}
	list, err := s.store.Drafts(r.Context(), scope)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.render(w, r, http.StatusOK, "drafts.html", "Your drafts", list)
}

func (s *Server) addDraft(w http.ResponseWriter, r *http.Request) {
	grant, err := s.own.Create(r.Context(), "drafts")
	if err != nil {
		s.refuse(w, r, err)
		return
	}
	if _, err := s.store.AddDraft(r.Context(), grant, r.FormValue("body")); err != nil {
		s.fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/drafts", http.StatusSeeOther)
}

func (s *Server) deleteDraft(w http.ResponseWriter, r *http.Request) {
	grant, err := s.own.Check(r.Context(), "drafts", r.PathValue("id"), ownership.Edit)
	if err != nil {
		s.refuse(w, r, err)
		return
	}
	if err := s.store.DeleteDraft(r.Context(), grant); err != nil {
		s.fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/drafts", http.StatusSeeOther)
}
```

`internal/web/templates/drafts.html`:

```html
{{/* internal/web/templates/drafts.html */}}
{{define "content"}}
<h1>Your drafts</h1>
<form class="panel" method="post" action="/drafts">
  <label class="panel-title" for="draft-body">New draft</label>
  <textarea id="draft-body" name="body" rows="3" required></textarea>
  <div class="actions"><button type="submit" class="button button--primary">Save the draft</button></div>
</form>
<ol class="notes">
  {{range .Data}}
  <li><div><p class="note-body">{{.Body}}</p>
    <form method="post" action="/drafts/{{.ID}}/delete"><button type="submit" class="button">Delete the draft</button></form></div></li>
  {{end}}
</ol>
{{end}}
```

Add a row to `design-docs/access-matrix.md` for each action, in the same
change, and propose the cells to the author in plain words. "Own" means the
reader may act on their own draft, and the app answers as though anyone
else's did not exist:

```markdown
| See your own drafts `draft.list` | own | own | own | no | no | no |
| Save a draft `draft.add` | yes | yes | yes | no | no | no |
| Delete a draft `draft.delete` | own | own | own | no | no | no |
```

Then register each row's request, and how to add a draft for the tests, in
`internal/web/drafts_test.go`. `TestAccessMatrix` fails until every row has
a request and every request has a row. It then tries each action as each of
the six readers, on their own draft and on someone else's, with a draft that
does not exist, with form fields that name someone else as the owner, and as
an htmx request, and searches every answer for a draft its reader may not
see:

```go
package web

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/uppertoe/vps-app-kit/testkit"

	"github.com/uppertoe/vps-app-template/internal/store"
)

func init() {
	matrixActions["draft.list"] = testkit.List("drafts", func() *http.Request {
		return httptest.NewRequest(http.MethodGet, "/drafts", nil)
	})
	matrixActions["draft.add"] = testkit.Create("drafts", func(marker string) *http.Request {
		r := httptest.NewRequest(http.MethodPost, "/drafts", strings.NewReader(url.Values{"body": {"Draft " + marker}}.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		return r
	})
	matrixActions["draft.delete"] = testkit.OnRecord("drafts", func(key string) *http.Request {
		return httptest.NewRequest(http.MethodPost, "/drafts/"+key+"/delete", nil)
	})
	matrixSeeds["drafts"] = func(t *testing.T, st *store.Store, owner testkit.Identity, marker string) string {
		ctx := owner.Context(context.Background())
		g, err := st.Records().Create(ctx, "drafts")
		if err != nil {
			t.Fatal(err)
		}
		id, err := st.AddDraft(ctx, g, "Draft "+marker)
		if err != nil {
			t.Fatal(err)
		}
		return fmt.Sprint(id)
	}
}
```

Run `make generate`, which adds the drafts to `design-docs/records.md`.
Storing who owns a record stores their email address, so set `data_class` to
`personal` and fill in the privacy pages.

Work that genuinely reads across everyone's records, such as a count on the
administration page, declares that once, as a package-level variable whose
reason the records page publishes:

```go
var everyonesDrafts = ownership.Unrestricted("drafts", "The administration page counts every draft, without names")
```

`everyonesDrafts.Scope()` then stands in for the scope from `Visible`. Never
use it to answer a request for one person's records.

## Calling an outside service

Declare the service in `app.yaml`, with what it is for and what it receives:

```yaml
outbound:
  - host: api.example.org
    purpose: Looks up the opening hours of each library branch
    data: The branch names, without any details of who asked
```

Then call it through the server's client, `s.http`, which refuses any host
not in `app.yaml`:

```go
package web

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

type interaction struct {
	Drugs   []string `json:"drugs"`
	Summary string   `json:"summary"`
}

func (s *Server) interactions(ctx context.Context, names []string) ([]interaction, error) {
	// A slow service must not hold up the page.
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	u := "https://api.example.org/v1/interactions?" + url.Values{"drug": names}.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	resp, err := s.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("interactions: status %d", resp.StatusCode)
	}
	var out []interaction
	err = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out)
	return out, err
}
```

An API key goes in the server's `.env`, never in code: add
`EXAMPLE_API_KEY=CHANGE_ME` to `deploy/apps/starterapp/.env.example`, read
it in `internal/config/config.go`, and send it as a header on the request.
Run `make generate` to update the connections page in the design docs.

If a library wants an `*http.Client`, give it `s.http`. Declare every
third-party library under `libraries` in `app.yaml`, with what it is for;
`make lint` fails on an undeclared one. A library that makes its own
connections and cannot take `s.http` is a question for the platform owner.

To test code that calls an outside service, hide the call behind a function
or interface field on the server, set from `Deps`, and give tests a fake.
Tests never reach the real service, and the egress client refuses the
loopback address a test server would use.

## Sending email

Declare it in `app.yaml`:

```yaml
email:
  smtp_host: email-smtp.ap-southeast-2.amazonaws.com
  purpose: Tells the rota coordinator when a swap is requested
  data: The names on the swap and a link to it
```

Then send through `s.mail`:

```go
package web

import (
	"context"
	netmail "net/mail"

	"github.com/uppertoe/vps-app-kit/mail"
)

func (s *Server) tellCoordinator(ctx context.Context, to, link string) error {
	return s.mail.Send(ctx, mail.Message{
		From:    s.cfg.EmailFrom,
		To:      []netmail.Address{{Address: to}},
		Subject: "A swap has been requested",
		Text:    "A swap has been requested on the rota. You can review it here:\n\n" + link,
	})
}
```

Locally, `make run` prints each email to the log. On the server, set
`EMAIL_BACKEND=smtp` and the SMTP settings in `.env`; the platform owner
mints the SES credentials. Build links from `s.cfg.PublicURL`, never from
the request.

## Emailing the members of a group

Group membership is set in the sign-in service, and the app never keeps a
copy. For work done when nobody is signed in, such as a weekly email to a
group, the app reads the group's members from the sign-in service at the
moment it needs them. List the group in `app.yaml`:

```yaml
members:
  - starterapp_coordinators
```

Then read the members through `s.members` and send each person their own
message, so that no one sees the others' addresses:

```go
package web

import (
	"context"
	"fmt"
	netmail "net/mail"

	"github.com/uppertoe/vps-app-kit/mail"
)

// emailCoordinators sends one message to each member of the group, read
// from the sign-in service at the moment of sending.
func (s *Server) emailCoordinators(ctx context.Context, subject, text string) error {
	addrs, err := s.members.Members(ctx, "starterapp_coordinators")
	if err != nil {
		return fmt.Errorf("reading the coordinators: %w", err)
	}
	for _, a := range addrs {
		err := s.mail.Send(ctx, mail.Message{
			From:    s.cfg.EmailFrom,
			To:      []netmail.Address{{Address: a}},
			Subject: subject,
			Text:    text,
		})
		if err != nil {
			return err
		}
	}
	return nil
}
```

Read the members each time; never store them. An error such as
`gateway.ErrMembersRefused` means the app has not been given that group or
the group does not exist yet, not that the group is empty, so report it
rather than sending to nobody. Never fall back to a list of addresses kept
anywhere else.

Run `make generate` after changing `members`, and tell the platform owner:
the gateway must be told which groups the app may read, and the app needs a
token, as `docs/DEPLOYING.md` describes. Until then, `s.members` answers
`gateway.ErrMembersNotConfigured`. Locally, it always does.

## Receiving a webhook

Declare the sender in `app.yaml`:

```yaml
webhooks:
  - path: /hooks/github
    from: GitHub
    purpose: Rebuilds the handbook when its source changes
```

The handler needs the database and the secret, which do not exist while
`make generate` lists the routes, so build it in `New` and register whatever
was built. In `internal/web/hooks.go`:

```go
package web

import (
	"context"
	"errors"
	"net/http"
	"os"

	"github.com/uppertoe/vps-app-kit/webhook"
)

// newGitHubHook builds the verified handler. The secret is at least 32
// characters, set in the server's .env and in GitHub's webhook settings.
func (s *Server) newGitHubHook(ctx context.Context) (*webhook.Endpoint, error) {
	secret := os.Getenv("GITHUB_WEBHOOK_SECRET")
	if len(secret) < webhook.MinSecretBytes {
		return nil, errors.New("GITHUB_WEBHOOK_SECRET must be at least 32 characters")
	}
	replay, err := s.store.WebhookReplay(ctx)
	if err != nil {
		return nil, err
	}
	return webhook.Handler(webhook.NewGitHub([]byte(secret)), replay, webhook.Options{Log: s.log},
		func(w http.ResponseWriter, r *http.Request, body []byte) {
			// body is the verified delivery. Act on it, then answer 2xx.
			w.WriteHeader(http.StatusAccepted)
		}), nil
}

```

Add a field `github *webhook.Endpoint` to `Server`, build it at the end of
`New`, before `return s, nil`, so the app refuses to start without the
secret:

```go
	if d.Store != nil {
		if s.github, err = s.newGitHubHook(context.Background()); err != nil {
			return nil, err
		}
	}
```

and register it in `Routes`:

```go
rt.Handle("POST /hooks/github", access.Webhook("GitHub pushes"), s.github)
```

The router accepts only a handler from `webhook.Handler` on a webhook route,
so a webhook cannot be served without verification. While `make generate`
lists the routes, `s.github` is nil and answers 404. A delivery that is
unsigned, badly signed, stale, replayed or too large never reaches the
function, and a delivery whose function answers anything but 2xx is offered
again on the sender's retry. Add `GITHUB_WEBHOOK_SECRET=CHANGE_ME` to
`.env.example`.

## Something that runs on a schedule

Add the work to the store, `internal/store/notes.go` for this example:

```go
// DeleteNotesBefore deletes notes saved before the cutoff and says how many.
func (s *Store) DeleteNotesBefore(ctx context.Context, cutoff time.Time) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM notes WHERE created_at < ?`,
		cutoff.UTC().Format(time.RFC3339Nano))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
```

Then start it from `main` in `cmd/server/main.go`, after the snapshot loop
starts, with the same context so it stops when the app stops:

```go
	go func() {
		t := time.NewTicker(24 * time.Hour)
		defer t.Stop()
		for {
			select {
			case <-snapCtx.Done():
				return
			case <-t.C:
				n, err := st.DeleteNotesBefore(snapCtx, time.Now().AddDate(0, -6, 0))
				if err != nil {
					log.Error("delete old notes", "err", err)
					continue
				}
				log.Info("deleted old notes", "count", n)
			}
		}
	}()
```

Keep scheduled work short and safe to repeat: the app may restart at any
time, and an interrupted run should do no harm when it runs again.

## Who is signed in

In a handler, `gateway.From(r.Context())` returns the identity on any route
that is not public. Its fields are `Email`, `Name` and `Roles`, with
`HasRole`, `AtDomain` and `Display()` to ask about them. In a
template, the same identity is `.Identity`, and `.SignedIn` says whether
there is one. Never read a name, an email address or a role from a form or a
query string.
