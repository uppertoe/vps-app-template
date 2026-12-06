# Performance

The app shares a small server with other apps. Memory, processor time, disk
and the database's single connection are all shared, so an app that takes
more than its share slows every app on the server. Resource use is therefore
part of correctness: a change that makes a page ten times slower, or that
doubles the app's memory, is a fault even when every test passes.

## The budget

The container may use 128 MB of memory (`mem_limit` in
`deploy/apps/starterapp/docker-compose.yml`), and the container never swaps.
At rest the app should use less than a third of that, and under load less
than two thirds.

Each page should answer within 200 ms at the 95th percentile while twenty
people use the app at once. `make perf` checks that threshold on your own
computer. Your computer is faster than the server, so a page that is close to
the limit there will be over it on the server.

A page runs the same number of queries however many records it shows.

## Conventions

### Queries

- Fetch a list with one query, joining what each row needs. A query for each
  row of a list is the most common cause of a slow page.
  The access-matrix test counts queries, and fails a list that runs more
  queries when it holds more records.
- Give every list a limit, and page a long one. The starter's notes page
  shows the latest 50 notes.
- A query that filters or sorts a table that grows needs an index, added in a
  migration. If `EXPLAIN QUERY PLAN` reports `SCAN` on such a table, add the
  index.
- Read the rows into a slice before running the next query. The database has
  one connection, and a query run while another query's rows are still open
  waits for ever.
- Keep each transaction short, and never call an outside service inside one.

### Work outside the request

- A request does only the work the person is waiting for. Sending an email,
  calling a slow outside service and rebuilding a summary belong on the
  kit's job queue, enqueued in the same transaction as the write that calls
  for them (`docs/RECIPES.md`, "Work outside the request").
- A scheduled job takes a lease, so that only one container runs it while a
  deploy has two running (`docs/RECIPES.md`, "Something that runs on a
  schedule").
- Every goroutine stops when its request or the app stops. Pass it the
  request's context or the app's, and return when that context is done.

### Memory

- Never read a whole table, or a whole export, into memory. Write an export
  to the response row by row.
- A cache has a size limit and an expiry. A map that grows with each person
  or each request, and is never trimmed, is a leak.

### Outside services

- Every call to an outside service has a deadline, taken from the request's
  context or set with `context.WithTimeout`. The kit's `egress` client is the
  only client the app uses.

### Pages

- Link every static file through `{{asset}}`, which gives it a content-hashed
  address that browsers keep for a year.
- Let htmx replace the part of the page that changed, rather than reloading
  the whole page.
- Prefer a button the person presses over polling. A page that does poll
  states why in a `poll:` comment and marks the element with `data-poll`,
  so that the poll pauses while the tab is hidden (see the kit's README).

## Measuring

`make perf` builds the app with the profiler, starts it on a temporary
database and runs each k6 scenario in `perf/k6/` against it as signed-in
people. It reports the app's memory at rest and after each scenario, and
writes the results and a processor and memory profile for each scenario to
`perf/out/`. It fails when a scenario misses its thresholds.

You need k6 installed (on a Mac, `brew install k6`). `make perf
SCENARIO=browse` runs one scenario.

To see where the time went, run `go tool pprof -top perf/out/browse.cpu.pprof`.
For memory, use `perf/out/browse.heap.pprof`. Add `-http=:0` in place of
`-top` to browse either profile.

The scenarios are stubs. `browse.js` reads the landing page and the notes
list, and `write.js` adds notes. Add a scenario for each page that lists
records or does heavy work, with the same thresholds. Run `make perf` before
and after a change that adds a list, a query or a job, and compare the two.

The profiler exists only in a binary built with `-tags perf`, and it listens
only on 127.0.0.1. Neither the Dockerfile nor CI builds with that tag, and
a test fails if the ordinary build contains the profiler.

## When the budget is not enough

Measure before raising a limit. Raise `mem_limit` only after `make perf` and
the server's own figures show that the app needs more, and record the reason
in the commit.
