# Rules for working in this app

This app runs on a shared, hardened server behind a sign-in gateway. Other
apps, and other people's information, live on the same server, so a few rules
are not negotiable. CI enforces each of them; this file explains them so that
you write code that passes the first time.

Read `docs/CONVENTIONS.md` before adding a feature, `docs/PERFORMANCE.md`
before adding a list, a query or background work, and `docs/COPY.md` before
writing anything a person will read. `docs/RECIPES.md` has worked examples of
the usual changes; follow the nearest one.

When an app is set up, go through `docs/DECISIONS.md` with the author before
writing any page, and again before a change that touches one of its
decisions, such as a page with a new access level, a new role or a new
outside service. Take one decision at a time, explain what each choice means
in the author's terms, wait for the answer, and record it. Never decide one
of them for the author.

The decisions log is the "Decisions" section of `design-docs/_index.md`, one
numbered line for each of the seven decisions in `docs/DECISIONS.md`, and
nowhere else. `app.yaml` holds the setting a decision produces, such as
`data_class`, and its comment points to the log rather than repeating it.

If you are working unattended and the author cannot be asked, do not stop
and do not decide silently. Choose the narrower option that
`docs/DECISIONS.md` recommends, build on it, and write the guess in the log on
a line that starts `provisional:`, followed by the guess and the reason, such
as `provisional: only the person who wrote a suggestion may read it`. kitlint
warns on every such line that remains, so CI reminds the author until they
confirm or change the decision and remove the marker.

The seven decisions are not the only guesses an unattended build makes. Mark
the others in the same way, where they are written:

- the rule you chose for each table under `records` in `app.yaml`, with a
  comment above the table's entry that holds the marker and the guess, such
  as `provisional: a loan is read by its borrower and administrators`;
- the cells you chose for each row of `design-docs/access-matrix.md`, with
  a `provisional:` line under the matrix that names the row's id and the
  reason, such as
  `provisional: loan.create is for administrators only, because the brief's officer records every loan`.

A decision may run over several lines; kitlint reads it to the end of its
comment or paragraph. kitlint also counts the decisions that remain in the
log, in `app.yaml` and in the matrix, so the author can see how much of the
app is still a guess.

Three decisions are hard to undo: whether the organisation's network opens
pages (2), the data class (5) and what leaves the server (6). These are never
settled silently. When the author can be asked, stop and ask. When the author
cannot be asked, take the unattended path:

- Choose the most restrictive option. The network opens no page, the data
  class is the highest the brief could need, and nothing leaves the server
  that the brief does not require.
- Mark the line in the log `provisional: HARD:`, followed by the choice and
  the reason, such as
  `provisional: HARD: personal, because the app keeps each member's name`.
  kitlint warns about these lines more loudly than any other, under the
  rule `provisional-hard`. CI's publish job refuses to publish the image
  while such a line remains, and the declaration lists each one, so a
  server also refuses an image published without that gate.
- Never deploy the app, and never ask for it to be added to a server, while
  a `provisional: HARD:` line remains. Say so plainly in your report to the
  person who will read it.

The app is written in Go, keeps its data in SQLite and renders its pages as
HTML on the server, with htmx and Alpine for the parts that change. Never
replace any part of that stack, and never add a front-end framework, a build
step or npm. The kit's page "Why this stack"
(https://github.com/uppertoe/vps-app-kit/blob/main/design-docs/why-this-stack.md)
explains the choice and says what to do when an app needs something else.

The [Backbar charter](https://github.com/uppertoe/vps-base-template/blob/main/docs/charter.md) sets out the principles that every change keeps, and says which changes an agent decides alone, which need an independent review and which need the owner's approval.

## Who may reach a page

- Every route is registered in `internal/web/server.go`, in `Routes`, with an
  access level from `github.com/uppertoe/vps-app-kit/access`. A route without
  a level does not compile.
- Choose the narrowest level that works: `Role("admin")` for administration,
  `Role("user")` for the app's ordinary users, `Public("reason")` only for
  pages anyone in the world may read. A new role is declared under `roles` in
  `app.yaml`, with a label, and named in lower case, such as `coordinator`.
- Keep at least one route registered with `access.Role("user")`. The sign-in
  gateway gives every app the user role, and `make generate` stops with an
  error when the app has role routes but none needs the user role. In the
  starter, the notes pages are that route. When you remove them, give the
  app's main page for signed-in people `Role("user")`, rather than adding a
  page only for this purpose.
- Who holds each role is decided on the sign-in service's admin pages: for
  example, the user role for everyone at one organisation's domain, and the
  admin role for named people. Never store a list of a role's holders in the
  app, its database or its settings.
- One path prefix has one access level: a route such as `/cases/{id}` guards
  everything under `/cases/`. Put an action with a narrower level under its
  own prefix (see `docs/RECIPES.md`).
- After changing routes, run `make generate`. It rewrites
  `deploy/apps/starterapp/starterapp.caddy` from the route list. Never edit
  that file by hand; CI fails if it differs from a fresh generation. An app
  with `site: false` in `app.yaml` has no website, so `make generate` writes
  no snippet and deletes the one the template ships.
- Read who the person is with `gateway.From(r.Context())`. Never read the
  `Remote-*` headers or any cookie directly, and never trust a name, email or
  role sent in a form or query string.
- Never add routes under `/dev/`. That path is reserved for the local sign-in
  stand-in, which exists only in `make run`.

### The same levels as the organisation's static sites

The static sites name their access levels differently. When the author
describes an app's pages in the sites' terms, use this table:

| Static site | Kit level | Who gets in |
|---|---|---|
| public | `Public("reason")` | Anyone. |
| protected | `UserOrNetwork()` | A person with the user role; any device on a network the gateway gives the user role, which includes visitors' devices if a guest network reaches the server from the same address; or a card that holds the user role. |
| signed_in | `Role("user")` | A person who has signed in, even on a computer on the organisation's network. A break-glass card is refused unless the route uses `CardRole`. |
| emergency | `CardRole("name")` | A break-glass card holding that role, and anyone with an ordinary role. |

The app learns what kind of reader it has from `gateway.From`: whether a
person is named, and whether the request came with a card. It needs no
reader header of the kind the static sites use.

Apps do not save pages for offline use. If an app shows a person what they
recently viewed, it keeps that list on the server, against the person's
address, and never for the organisation's network or a card, which name nobody.

## The page

- Templates use `html/template`, which escapes every value. Never use
  `template.HTML`, `safeHTML` or anything else that skips escaping.
- No inline JavaScript: no `<script>` blocks, no `onclick=` or other `on*`
  attributes, no `hx-on`, no `javascript:` links. Behaviour lives in
  `internal/web/static/js/app.js` as `Alpine.data` components, and templates
  refer to them by name: `x-data="counter"`.
- Alpine attributes may name a property or call a method of the component,
  nothing more: `x-text="remaining"`, `x-on:click="toggle"`. Expressions such
  as `x-on:click="open = !open"` do not run under the CSP; add a method.
- Never use `x-html`. Use `x-text`.
- No inline styles: no `style=` attributes and no `<style>` blocks. Build
  pages from the elements in `docs/DESIGN.md`, and add a class to
  `internal/web/static/app.css` only for something they do not cover.
  Colours come from `brand/brand.yaml`: either a shared brand pack or the
  app's own palette. Before choosing, ask the author: "Should the app use a
  shared brand pack? If so, what is the pack's name, which repository holds
  it, and which release should the app use?" Set
  `pack.name`, `pack.module` and `pack.version` from the answer, such as
  `acme`, `github.com/example-org/site-brand` and `v0.1.0`, then run
  `make pack` and `make generate` and commit `brand/`. Without a pack,
  leave `pack.name` empty. Never edit `brand/brand.css` or `brand/pack/` by
  hand. If `make pack` cannot read a private pack repository, ask the
  author to run the two commands it prints.
- Never load anything from another site: no CDN scripts, fonts or images.
  Third-party JavaScript is vendored under `static/js/vendor/` and recorded,
  with its hash, in `static/js/VENDOR.json`.
- Link to static files with `{{asset "app.css"}}` and to brand files with
  `{{brand "logo.svg"}}`, so the URL changes when the file does.

## Data

- Before adding a table that holds records people add, declare it under
  `records` in `app.yaml`, and propose its read and change rules to the
  author in plain words, such as "only the person who wrote a draft can read
  or delete it". Wait for the answer, then record it. A record shared by
  everyone signed in, like the starter's notes, is declared `public` with a
  reason, and the page says so.
- Every store function that reads or changes a declared table takes an
  `ownership.Grant` or an `ownership.Scope`. A handler gets one only from
  `s.own.Check`, `s.own.Create` or `s.own.Visible`, and passes any error to
  `s.refuse`, which shows the same 404 page whether the record is absent or
  belongs to someone else. A new record's owner comes from the grant, never
  from a form. `docs/RECIPES.md` shows the pattern.
- The one exception is a record one person adds for another, such as a loan
  an administrator records for a member. Declare `create: on_behalf:<role>`
  and `recorded_by` on the table, take the grant from
  `s.own.CreateOnBehalf`, and follow "Records added for someone else" in
  `docs/RECIPES.md`. Never give an address from a form to `Unrestricted`'s
  `CreateFor`.
- A list that everyone reads and administrators keep, such as categories,
  is declared `read: public` and `change: role:admin`; follow "A list that
  everyone reads and administrators keep".
- Every handler that reaches a declared table has a row in
  `design-docs/access-matrix.md` and a request in `matrixActions`, added in
  the same change; `TestAccessMatrix` fails when either has no partner.
  The row's Route cell names the route its request uses, such as
  `` `GET /notes` ``. kitgate compares the level that route declares in
  `Routes` with the row's cells, and fails when they disagree.
  Propose each new row's cells to the author in plain words, and record the
  answer.
- The kit's README sets out exactly how each cell passes, under "How a cell
  passes" (https://github.com/uppertoe/vps-app-kit#how-a-cell-passes): how
  testkit seeds records, how it searches every answer for records the reader
  may not see, and which status codes count as a refusal. A table with no
  owner column, such as a list that administrators keep, has only `yes` and
  `no` cells; "Tables with no owner column"
  (https://github.com/uppertoe/vps-app-kit#tables-with-no-owner-column)
  says how such a table is seeded and tested.
- Never turn a `no` cell into `yes` or `own`, or an `own` cell into `yes`,
  to make a test pass. A failing matrix test means the code does something
  the author has not agreed to: fix the code, or ask the author.
- Read across everyone's records only through a package-level
  `ownership.Unrestricted`, with a reason the author has agreed. Run
  `make generate`, which lists the reason in `design-docs/records.md`.
- Only the access matrix may exercise the ownership checks in the mutation
  run. Begin any other test that checks the `ownership` package's answers,
  such as a store test that expects a refusal, with
  `testkit.SkipInMutationRun(t)`; see "Tests outside the access matrix" in
  `docs/RECIPES.md`.
- Records that must never clash, such as two bookings of one room at one
  time, are checked inside the transaction that saves them, refused by a
  trigger or constraint in the database as well, and tested with
  simultaneous requests to two copies of the app; follow "Bookings that
  must not overlap" in `docs/RECIPES.md`.
- Dates and times are stored in UTC, read and shown in the app's time zone
  (`TIME_ZONE`, held in `s.zone`), and never guessed across a change of the
  clocks; follow "Dates, times and time zones" in `docs/RECIPES.md`. Never
  use `time.Local`.
- All data lives in SQLite through `internal/store`. Every query passes its
  values as parameters (`?`). Never build SQL by joining strings.
- A schema change is a new file, `internal/store/migrations/0002_<what>.sql`.
  Never edit a migration that has been merged; the app refuses to start if
  one has changed. To remove the starter's notes, follow "Removing the
  starter's notes" in `docs/RECIPES.md`.
- `TestMigrationsKeepData` runs each migration against a database that
  already holds rows, and fails when one deletes rows, drops a table or a
  column, or empties a column. When a migration must destroy data, add the
  line `-- destroys-data: <the reason>` to it, and add
  `provisional: HARD: destroys-data: <file name>: <the reason>` to the
  Decisions section of `design-docs/_index.md`. This is a hard-to-undo
  decision: never deploy the app while the line is provisional, and never
  remove `provisional: HARD: ` yourself. The one exception is the starter's
  notes, which a new app drops before its first deployment as
  "Removing the starter's notes" in `docs/RECIPES.md` says.
- The server bundle declares `vps-scaffold.deploy.migration: compatible`: the
  previous release must still work on the data a new migration leaves,
  because a failed deploy rolls back to it. Make a schema change in two
  releases: add what the new code needs now, and remove what the old code
  needs in a later release. kitcompat runs the previous release's tests on
  the new migrations. If a release cannot keep the promise, set the label to
  `incompatible` in that release, say so in your report, and set it back in
  the next.
- If the app will hold information about identifiable people, including the
  names or email addresses of its own users, set `data_class` in `app.yaml`
  to `personal`, or to `health` for sensitive information such as health
  records, and tell the owner. Free text that people type about someone can
  identify that person even without a name: if it could, and the text is
  sensitive, the class is `health`. Such an app must fill in
  `design-docs/privacy.md` and the `/privacy` page
  (`templates/privacy.html`) with what it holds, who sees it, where it is
  kept and for how long; `make lint` fails without them. A `health` app
  shows a prototype banner until the safeguards in `compliance/README.md`
  are recorded.

## Talking to other services

- Every outside service must be listed in `app.yaml` under `outbound`, with
  its purpose and the information it receives. Run `make generate` to update
  the design docs.
- Call it only through `s.http`, the server's client, which reaches only the
  hosts in `app.yaml`. Never use `http.Get` and its siblings,
  `http.DefaultClient`, an `http.Client` value or `new(http.Client)`,
  `http.Transport`, `net.Dial`, `httputil` proxies or `net/smtp`: `make lint`
  fails on each. Hold only the `*http.Client` you are given.
- Every third-party library goes under `libraries` in `app.yaml` with what it
  is for, and `make lint` fails on one that is missing. Before adding one,
  check whether the standard library or the kit already does the job. If a
  library makes its own network connections, give it `s.http`; if it cannot
  take one, ask the owner before using it.
- Send email only through `s.mail`, or through the kit's queued `Mailer`
  that "Email through the job queue" sets up, and declare it under `email`
  in `app.yaml`. A service that sends the app deliveries uses an
  `access.Webhook` route and the kit's `webhook` package. `docs/RECIPES.md`
  shows each.
- Secrets live in the server's encrypted settings file, never in code,
  `app.yaml`, the design docs or a commit to this repository. Add the
  setting's name to `deploy/apps/starterapp/.env.example` with the value
  `CHANGE_ME`.
- Never run other programs (`os/exec`, `os.StartProcess`) or load code at run
  time (`plugin`).

## Workspaces, notifications, the noticeboard and the Front desk

The kit has optional capabilities that the starter does not use. Each one
has a recipe in `docs/RECIPES.md`, and each is off until the app wires it
and the server sets its setting. Follow the recipe whenever the brief asks
for one of these:

- Several groups or workspaces that must never see one another's records:
  "Records kept apart for each workspace".
- A coordinator, such as the Front desk, that counts or clears a
  workspace: "Counting and clearing a workspace".
- Notifications by email, or mail to the demonstration's captured inbox:
  "Email through the job queue".
- Lines on the Front desk's noticeboard when something happens:
  "Noticeboard events".
- Being shown inside the Front desk, or a footer link to how the app was
  built: "Shown inside the Front desk".

Never wire one of them that the brief does not ask for. The settings each
one reads are listed, commented out, at the end of
`deploy/apps/starterapp/.env.example`, and `optin_test.go` fails if one is
set. When the app takes up a capability, remove its settings from
`offByDefault` in that test, and its `app.yaml` keys from
`TestAppYAMLDeclaresNoCapability`, in the same change.

## Anything on the server

Setting a value on the server, checking a deploy, or running a command there
follows the scaffold's guide, "Working on a server"
(`scaffold/docs/16-working-on-a-server.md` in the server repo, or
https://github.com/uppertoe/vps-base-template/blob/main/docs/16-working-on-a-server.md). Read it before touching a server. Never edit a `.env` file on the box,
never run `docker compose` there, and never put a password or token in a
command line, because the server's audit log records every command's
arguments.

These rules are for the platform's servers. An app run without the platform,
in the standalone profile, follows `docs/STANDALONE.md` instead.

## Logging

- Log with the `*slog.Logger` the server holds, using named fields. Never log
  a request's headers, body, query string or form, a secret, or a person's
  email address.

## Working with several agents at once

Several agents can build one app at the same time, provided no two of them
change the same thing.

- Give each agent a git worktree of its own, on its own branch from main,
  such as `git worktree add ../myapp-bookings -b bookings main`. Never let
  two agents work in the same folder.
- Split the work by area of the app, such as bookings for one agent and
  members for another, each with its own tables, pages and records. Never
  split it by layer, with one agent on the database and another on the pages,
  because every feature then needs both agents.
- Almost every feature changes `app.yaml`, `Routes` in
  `internal/web/server.go`, `design-docs/access-matrix.md` and
  `matrixActions`. Keep each agent's changes to these files small, and keep
  both sides when a rebase stops on them.
- Write a design note as a file of its own in `design-docs/` rather than
  adding to a shared one. The decisions log in `design-docs/_index.md` stays
  in one place, so only the agent working with the author changes it.
- Each schema change is already a file of its own. Two branches may both add
  a `0002_` migration; both files run, in name order. Never rename a
  migration once it has merged.
- Never merge a generated file by hand. Take either side, run
  `make generate`, and commit the result.
- Merge one branch at a time. Rebase the next branch onto main, run
  `make ci`, and merge it only when `make ci` passes.

## Before you finish

Run `make generate` and commit what it changed, then run `make ci`, which
runs everything CI runs that can run on this computer and lists anything it
skipped. Locally, kitgate (part of `make ci` when Docker is running) is the
stand-in for a deploy: it signs in through the real proxy and gateway. The
server repo's stack run locally keeps its gateway switched off, so its
signed-in pages answer 502 there. If the change affects what the app does, who uses
it or what it holds, update `design-docs/`.

## Files you must not edit

- `deploy/apps/starterapp/starterapp.caddy`, `deploy/declaration.json`,
  `design-docs/connections.md` and `design-docs/records.md`, which are
  generated.
- `internal/web/static/js/vendor/`, which is changed only with its
  `VENDOR.json` entry.
- `Dockerfile`'s build flags: never add `-tags dev`.
- The guards in `deploy/standalone/Caddyfile` and the networks in
  `deploy/standalone/docker-compose.yml`, unless the owner asks:
  `scripts/standalone-check.sh` proves the boundary they make.
- `.github/workflows/`, unless the owner asks.
