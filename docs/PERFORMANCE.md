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

### Query plans

`TestQueryPlans` in `internal/web` opens every page on 10,000 seeded notes
and reads SQLite's plan for each query the pages run. A query that reads
every row of a table with 1,000 rows or more fails the test; a list that
stops at its `LIMIT` is noted. When a query must read the whole table, such
as the admin page's count, say why in the query itself,
`/* scan: the admin page shows the total number of notes */`, and the test
lists it with its reason and the table's size. The findings are written to
`perf/out/query-plans.json`. The test runs with `PERF_HARNESS=1`, as
`make ci` and CI set.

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
people. It writes one record of the run to `perf/out/result.json`, with each
scenario's k6 summary and a processor and memory profile beside it.
`make perf SCENARIO=browse` runs one scenario.

An app that keeps its records apart for each workspace accepts only
identities the gateway has signed, so `make perf` starts `perf/gateway`, a
stand-in for the gateway, in front of it. The stand-in signs each request
k6 sends in the workspace `tenant-a`, or in the one its `Remote-Tenant`
header names, and the app itself listens on a port of its own. The memory
and processor figures are the app's alone. An app without workspaces runs
without the stand-in, with k6 setting the identity headers itself.

k6 is pinned in `tools/perf/go.mod`, and `make perf` builds that version into
`bin/k6` with Go the first time, which takes a few minutes. A k6 installed
elsewhere on the computer is never used. To move to a newer k6, change the
version in `tools/perf/go.mod` and run `go -C tools/perf mod tidy`.

Each scenario starts visits at a fixed rate, whether or not earlier visits
have finished. A slow app therefore shows as slow answers and as visits k6
had to drop, never as a lighter load. Each route's requests carry a `route`
tag, and each route has its own thresholds. A new scenario needs a threshold
on `http_req_duration{route:…}` for every route it requests, and the
`dropped_iterations`, `http_req_failed` and `checks` thresholds that the
existing scenarios declare.

### Seeded data

An empty database hides a missing index, a scan and an unbounded list, so
measure a list on data of a realistic size. `make seed SIZE=10k` builds a
deterministic dataset in `perf/data/` (sizes 100, 10k, 100k and 1m, and
`SEED=1` by default), and `make perf DATA=10k` runs the scenarios on a copy
of it. The same size and seed give the same data on every computer, and the
sidecar file beside each dataset holds its checksum. A dataset whose
checksum, plan or migrations no longer match is rebuilt; a good one is
reused.

Up to 10,000 notes are added through the store, as people add them, by
fifty people of whom the first few own most of the notes. Larger datasets
are written in bulk, and a sample is then read back through the store. When
you add a record type, add it to `cmd/seed` in the same way. In an app with
workspaces, every seeded person acts in the workspace `tenant-a`, which the
stand-in for the gateway signs. A dataset that
cannot be built makes the run inconclusive; the run never falls back to an
empty database.

### The result

The record gives one outcome for the run, with the reason:

| Outcome | Meaning | Exit code of `scripts/perf.sh` |
|---|---|---|
| `pass` | Every scenario ran, made requests, met every threshold its script declares and dropped no visits, and the memory sampler and the profiler worked throughout. | 0 |
| `fail` | A scenario missed a threshold or dropped visits. | 1 |
| `skipped` | Nothing was measured: Go or the pinned k6 is not available, or no scenario matched. | 2 |
| `inconclusive` | Something ran, and the result cannot be trusted: k6 stopped early, the summary lacks a declared threshold, no request was made, the app stopped, the sampler or the profiler failed, or the run was interrupted. | 3 |

`make perf` exits 0 only on a pass. For any other outcome make reports
`Error` with the script's exit code, and the record says which outcome it was.
Read the record rather than the exit code. A run that measured nothing is
never a pass.

The record holds the commit and whether the working tree had changes, the k6
and Go versions, the computer's operating system, architecture and processor
count, the dataset (`empty`, or the seeded dataset's size, seed, method and checksum), the app's memory
at rest, and for each scenario the requests made, the visits dropped, the
p50, p95 and p99 response times of each route, each threshold and whether it
was met, the peak memory from a sample every quarter of a second, and the
app's goroutines before and after, the processor time and queries for each
request, and what the database did: queries
that waited for the connection, transactions retried after `SQLITE_BUSY`,
transactions over 100 ms, the longest transaction and how much the WAL
grew. It holds no header, identity, setting or SQL.

### Baselines

A baseline is the median of several `make perf DATA=10k` runs of one release
on one kind of computer, kept in `perf/baselines/<dataset>/<hardware>.json`.
The record names the computer's hardware class, such as
`linux-amd64-4cpu-16gib`; set `PERF_HARDWARE` to name it yourself. After each
run, `make perf` compares the record with the baseline for the same dataset
and hardware class, and lists every figure more than 20% worse: the p95 of
each route, the peak memory, the processor time per request and the queries
per request. Set `PERF_FLAG_PCT` to change the 20%. A listed figure is for
investigation and never changes the outcome, because the figures are not yet
known to repeat closely enough to refuse a change on them. The record says
why when there was nothing to compare.

The `Performance baseline` workflow makes the baseline on GitHub's runners,
when started by hand or when a `v` tag is pushed. It runs `make perf
DATA=10k` five times, reports how much the runs vary (`go run
./perf/baseline variance`), and uploads a baseline file, which is committed
in a pull request.

To make a baseline by hand, run `go run ./perf/baseline make -out FILE
[-release R] result1.json result2.json result3.json …`. To see how much the
runs vary, run `go run ./perf/baseline variance result1.json result2.json
result3.json …`, which prints each metric's median, minimum, maximum and
coefficient of variation and writes `perf/out/variance.json`. Both need at
least three records that passed on the same seeded dataset, hardware class,
commit, scenarios and routes, and write nothing when the records cannot be
combined.

The first baseline, `perf/baselines/10k/linux-amd64-4cpu-15gib.json`, was
measured at `main@2571152ec125` on GitHub's standard Linux runner (workflow
run 47880866438). Across its five runs, no figure varied by more than 3.2%
(coefficient of variation). Browsing, which opens the landing page and the
notes list, cost 0.71 ms of processor time per request, and adding a note
1.30 ms. The app's memory peaked at 30 to 33 MiB. The 95th percentile was 0.8
to 1.0 ms for the two pages and 1.69 ms for adding a note. The queries per
request, 0.5 and 2.01, did not vary at all. The 20% threshold is therefore
well clear of ordinary variation on that runner.

### The estate on one small server

`make estate` answers how the app fares beside others on one small server.
It runs six copies of the app (`APPS=` up to 12), each with the 10k dataset,
with Caddy and the gateway, inside one Docker container held to 512 MiB and
one processor (`BOX=large` gives 2 GiB). The limit covers that container's
own Docker as well, as a real server's memory does. k6 runs beside it in a
container of its own. The run measures the footprint at rest, a mixed load
of reading and adding notes, and a noisy neighbour, in which one app is
driven ten times harder while the others keep their pace, and writes
`estate/out/result.json` with the same outcomes as `make perf`.

The estate's load (`estate/k6/estate.js`) has each app visited `RATE_PER_APP`
times a second (5 by default) by signed-in people browsing the notes list
and, one visit in five, adding a note. With `NOISY_FACTOR` above 1, app-1
alone is driven that many times harder. The script's thresholds never fail;
they exist so that k6 reports each app's figures, and `estate/result` applies
the pass rules. `scripts/estate.sh` runs it in a container of its own.

`make estate-fit` tries 2, 4, 6, 8, 10 and 12 apps until one fails, and
reports three answers: how many fit in the box, how many would fit on a
real 512 MB server once its host takes its measured 77 MiB at rest, and how
many while the host's nightly maintenance takes a further 111 MiB. The two
host figures come from Machine's measurement (`docs/03` in Machine, "The 512
MB floor, measured"), and the record cites them.

The box needs a privileged container, which rootless Docker refuses, so the
run is then skipped. Load reaches the apps through Caddy without the gateway
for now, because the gateway's demonstration build that serves synthetic
people is not complete, and the record says so. Whether the apps fit is
decided by the box's working set, its memory less the file cache the kernel
can take back, sampled several times a second during each phase, and by the
kernel's out-of-memory kills. The box's lifetime peak, which counts its
start-up and its cache, is recorded for information only.

On 8 December 2026, on a Mac with Docker Desktop, six apps on the small box
had a working set of 149 MiB at rest with two apps and about 294 MiB under
mixed load with six (p95 9 ms), and the other apps kept their pace beside a
saturated neighbour. The fit run found that all 12 apps it tries fit in the
box (a working set of 470 MiB at 12, p95 14 ms), 10 on a real 512 MB server,
and 6 while its nightly maintenance runs. Each app added about 30 MiB to the
working set under load.

To see where the time went, run `go tool pprof -top perf/out/browse.cpu.pprof`.
For memory, use `perf/out/browse.heap.pprof`. Add `-http=:0` in place of
`-top` to browse either profile.

The scenarios are stubs. `browse.js` reads the landing page and the notes
list, and `write.js` adds notes. Add a scenario for each page that lists
records or does heavy work. Run `make perf` before and after a change that
adds a list, a query or a job, and compare the two records.

The profiler exists only in a binary built with `-tags perf`, and it listens
only on 127.0.0.1. Neither the Dockerfile nor CI builds with that tag, and
a test fails if the ordinary build contains the profiler.

## When the budget is not enough

Measure before raising a limit. Raise `mem_limit` only after `make perf` and
the server's own figures show that the app needs more, and record the reason
in the commit.
