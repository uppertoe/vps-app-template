# Conventions

## How a feature is put together

A feature usually touches four places, in this order.

1. **The store.** Add a file under `internal/store/` for the new concern,
   with a migration if the schema changes. Functions take a `context.Context`
   and return plain structs. Write a test in `store_test.go` style, against a
   temporary database.
2. **The route.** Register it in `Routes` in `internal/web/server.go` with
   its access level, then run `make generate`.
3. **The handler.** Add it to `internal/web/handlers.go`, or to a new file
   named after the area of the site. A handler reads the identity with
   `gateway.From`, calls the store, and renders a page with `s.render` or a
   partial with `s.renderPartial`.
4. **The template.** A page is `templates/<name>.html` defining `content`.
   A piece that htmx replaces is a partial, `templates/_<name>.html`, defining
   a named template that both the page and the handler use.

## htmx and plain forms

Every form works without JavaScript: give it `method` and `action` as well as
`hx-post`. Follow `addNote`:

- A saved htmx request (`HX-Request: true`) gets the refreshed partial with
  200; a saved plain post gets a redirect (303).
- A refused submission gets 422 with the error, as the partial for htmx and
  as the whole page, with the typed values, for a plain post. htmx is set up
  in `layout.html` to show a 422's content while treating the request as
  failed, so a form that clears itself on success keeps the person's text.
- The server decides what is valid. Browser checks such as `required` only
  save a round trip; never rely on them.

## Times and text

- Store times as RFC 3339 strings in UTC. Show them in the app's time zone
  with the `date` template function. The time zone is the `TIME_ZONE`
  setting, which `scripts/init.sh` writes into the server bundle's
  `.env.example` and `make run` reads from there; see "Dates, times and time
  zones" in `docs/RECIPES.md`.
- Store text as the person typed it, trimmed. Escaping happens in the
  template, never before saving.

## Two copies of the app at once

During a deploy, the old and the new container serve from one database for a
few seconds, and a container that crashes can restart beside its
replacement. Write every feature so that it still works with two copies of
the app running.

- Keep nothing a later request needs in memory. The gateway names the person
  on every request, and a device cookie holds what the app must remember
  about a device.
- Write files only to the database under `/data`. The rest of the
  container's file system is read-only.
- Put work done outside a request on the job queue, never in a goroutine of
  its own. A job must be safe to run twice, because the queue runs a job
  again when its container stops part-way.
- Make a check and the write it protects in one transaction. The database
  keeps the record correct; a lock in the process cannot.
- Treat a value held in memory as a copy that may be out of date, and read
  anything that decides an outcome from the database.
- Take a lease for work that must run in one place at a time, as
  `cmd/server/main.go` does for the snapshot.
- Write each migration so that the previous release still runs against it,
  because the previous release keeps serving while the new one starts.
- Where a rule can be stated as a `UNIQUE` or `CHECK` constraint, add the
  constraint in the migration as well as the check in the store. The
  constraint holds even where a check has been missed.

## Tests

- Store tests use a temporary SQLite file.
- Web tests build the server with a temporary store and send requests with
  the `Remote-*` headers set, as `web_test.go` does. Test each route as
  someone who should be admitted and as someone who should not.
- `cmd/server/twoinstance_test.go` starts the app twice on one data
  directory, as a deploy does. `go test -tags kittest -short` skips it.
- `e2e/browser_check.py` opens every page in a real browser and fails on
  anything the CSP blocks. Add each new page to its `PAGES` list.
- A `scan:` comment marks a query that must read the whole table, and its
  reason must say why. The query-plan check lists every declared scan for
  review. Never add one to make a failing check pass.

## Layout

Pages are a single column, readable at phone width. The masthead menu folds
behind a Menu button below 640 pixels. Check a new page at 390 pixels wide;
the browser check fails on any page that scrolls sideways.
