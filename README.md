# vps-app-template

vps-app-template is Gas, the component of Backbar that gives an author the
starting point for an app. Backbar is a platform that lets small organisations run small, secure and inexpensive apps built largely with AI help;
[How it fits together](https://github.com/uppertoe/vps-base-template/blob/main/design-docs/how-it-fits-together.md) describes the whole platform. An app made from Gas
belongs to the Backbar instance that runs it.

Gas is a starting point for a small web app on Backbar: Go, htmx
and Alpine, SQLite, sign-in through the platform's gateway, design docs, and
the platform's checks already passing. The shared parts come from
[vps-app-kit](https://github.com/uppertoe/vps-app-kit), which Renovate keeps
up to date.

The template is meant to be safe to build on with an AI assistant. The kit
makes the risky things hard to write, and CI fails on the rest; `AGENTS.md`
sets out the rules in the form an assistant follows.

Before you start, read `docs/DECISIONS.md`. It sets out the seven decisions
that decide who can reach the app and what happens to the information in
it, with what each choice means, and the assistant goes through them with
you.

## Starting an app

You need Git, Go 1.21 or later, `make`, and a GitHub account. The app's
`go.mod` names one exact Go release on its `toolchain` line, and Go
downloads that release the first time it runs; every `make` target and
every checking tool then uses it, as CI does. Docker is needed only to build
the image and run `make ci` in full, and Python with Playwright only to run
the browser check.

1. On GitHub, choose **Use this template**, then **Create a new
   repository**. A private repository suits most apps. Create it in the
   GitHub organisation that holds the server's other apps, if there is one
   (ask the platform owner to add you): the server's update bot then keeps
   the app's shared parts current, as "Keeping the app up to date" below
   describes. A repository under your own account works too, but you set up
   those updates yourself.
2. Clone your repository and run `scripts/init.sh` from its root. The script
   asks for the app's name, title, address and data class, and for your name
   and contact address, renames everything, and runs the tests. Commit and
   push the result; CI runs on every push. To try the template on your own
   computer before there is a repository, run `scripts/init.sh --offline`
   instead: it asks nothing about GitHub, names `example-owner`, and leaves
   a TODO in `.github/CODEOWNERS` in place of an approver.

   You can also start without **Use this template**, such as on a computer
   that has Git but no GitHub account. Take a fresh copy of the template and
   set it up offline:

   ```sh
   git clone --depth 1 https://github.com/uppertoe/vps-app-template.git myapp
   cd myapp
   scripts/init.sh --offline
   ```

   The copy's remote points at the template, so `init.sh` removes it once
   the copy is set up, and nothing can be pushed back to the template. A
   copy set up with `--offline` names `example-owner` throughout, so it suits
   a trial. When you know the app's GitHub owner, repository and approver,
   take another fresh copy and run `scripts/init.sh` without `--offline`,
   which names them throughout, then add the repository with
   `git remote add origin <its address>`.
3. Run the app with `make run`, then open
   `http://127.0.0.1:8080/dev/identity` and choose who you are signed in as.
   Enter the roles that person holds in the app, separated by commas, such
   as `user` or `user,admin`. This stand-in for the sign-in service exists
   only in the local build.
4. Build the app. If you work with an AI assistant such as Claude Code, ask
   it to read `AGENTS.md` first; the rules there are the ones CI enforces.
   `docs/RECIPES.md` has worked examples of the usual changes: a new page,
   a database change, an outside service, email, a webhook and a scheduled
   job.
5. Before each push, run `make generate` and commit what changed, then run
   `make ci`, which runs everything CI runs.
6. When the app is ready to go on the server, follow `docs/DEPLOYING.md`.

## What you get

| Path | Holds |
|---|---|
| `app.yaml` | The app's name, address, data class and every outside connection |
| `internal/web/server.go` | Every route, each with its access level |
| `internal/web/templates/`, `static/` | Pages, styles and Alpine components |
| `internal/store/` | SQLite access and numbered migrations |
| `brand/` | Logo, icons, the palette or an organisation's pack, and fonts; a default brand fills every slot (see docs/DESIGN.md) |
| `deploy/apps/<name>/` | The folder to copy into the server repo; the `.caddy` file is generated |
| `deploy/standalone/` | Caddy, Authelia and the app for an ordinary Docker host, without the platform (`docs/STANDALONE.md`) |
| `deploy/declaration.json` | What the app holds, whom it sends information to and which pages it opens, generated for the image's label, which the server's policy check reads |
| `design-docs/` | Pages for the design docs site; `connections.md` and `records.md` are generated, and `access-matrix.md` says what each kind of reader may do with the app's records |
| `template-docs/` | Pages that explain the template itself on the docs sites; `scripts/init.sh` removes them from a new app |
| `compliance/` | Where a `health` app records that its safeguards are in place |
| `docs/SECURITY.md` | The app's security invariants and the tests that prove each |

## Keeping the app up to date

The shared parts of the app come from `vps-app-kit`, pinned to a version in
`go.mod` and in `.github/workflows/ci.yml`. Renovate proposes each new
version as a pull request. Patch releases merge on their own once CI passes;
minor and major releases, and the CI workflow, wait for you to merge them.
If such a pull request fails because a generated file changed, run
`make generate`, commit, and push to its branch.

- **In the organisation that holds the server's apps:** ask the platform
  owner to add the repository to the update bot. Nothing else is needed.
- **Under your own account:** install the Renovate GitHub app
  (github.com/apps/renovate) on the repository. The repository's
  `renovate.json` already holds the right settings.

Files copied from the template when the repository was created, such as
`AGENTS.md`, the docs and the starter code, are never updated: later
improvements to the template do not reach an existing app.

## Everyday commands

| Command | Does |
|---|---|
| `make run` | Runs the app locally with the dev sign-in stand-in |
| `make test` | Vets and tests the code, with `go test -tags kittest ./...` |
| `make lint` | Runs formatting, staticcheck, govulncheck and the platform's checks |
| `make ci` | Runs everything CI runs: lint, the race tests and `make check-generated`, then gitleaks, the image, the locked-down probe, kitgate and the standalone profile when Docker is running, and kitmutate; it lists anything it skipped |
| `make doctor` | Checks that this computer has the tools the project pins in `mise.toml`, and Docker, says how to fix anything missing, and writes `doctor.json` |
| `make perf` | Load-tests a local build with k6 and profiles it (`docs/PERFORMANCE.md`) |
| `make seed SIZE=10k` | Builds a deterministic dataset for `make perf DATA=10k` (`docs/PERFORMANCE.md`) |
| `make generate` | Regenerates the stylesheet, the Caddy snippet, the connections page and the records page |
| `make check-generated` | Fails when `make generate` would change a committed file, as CI does; if it fails, check the diff it prints and commit it |
| `make pack` | Copies the brand pack that `brand/brand.yaml` names into `brand/pack/`; run `make generate` after it |
| `make image` | Builds the container image |
| `make standalone` | Runs the app behind Caddy and Authelia without the platform, and checks who can reach it (`docs/STANDALONE.md`) |

## Deploying

Locally, `make ci` runs kitgate, which signs in through the production proxy
and the published sign-in gateway as several kinds of person and checks
every route. It is the nearest thing to a deploy that runs on your computer.
The server repo's own stack, run locally, serves the public pages, but its
gateway ships switched off and needs the server's encrypted settings, so
signed-in pages answer 502 there.

CI publishes the image on every push to `main`. The platform owner puts it
on the server; `docs/DEPLOYING.md` sets out what you send them and what they
do with it. Once the app is on the server and push to deploy is turned on,
each push to `main` reaches the server in about fifteen minutes, with no one
merging by hand.

## Portability

An app made from the template does not need the platform to run.
`deploy/standalone/` runs it on any Linux host with Docker, behind Caddy and
Authelia, with the same generated routes that the platform uses.
`docs/STANDALONE.md` sets out the steps, what the platform no longer does for
you, where the trust boundary lies, and how to bring the data across. The
template's CI checks the profile on every change, and `make standalone` checks
it on your computer.

## Data class

Set `data_class` in `app.yaml` honestly. A `personal` app holds information
about identifiable people and needs a privacy page. A `health` app holds
sensitive information about identifiable people, such as health records.
Until its safeguards are recorded in `compliance/`, every page carries a
banner stating that it is a prototype and must not hold real sensitive
information, and CI warns on every run. Nothing is
blocked, so prototypes can be built and shown.
