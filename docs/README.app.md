# Starter app

Replace this paragraph with one sentence on what the app helps people do.

The app was started from
[vps-app-template](https://github.com/uppertoe/vps-app-template) and runs on
Backbar behind its sign-in service. The shared parts come
from [vps-app-kit](https://github.com/uppertoe/vps-app-kit), which Renovate
keeps up to date.

## Working on the app

You need Git, Go 1.21 or later and `make`. The `toolchain` line in `go.mod`
names one exact Go release, which Go downloads the first time it runs; every
`make` target, every checking tool and the Dockerfile's build stage use that
release. Docker is needed only to build the image and run `make ci` in full,
and Python with Playwright only to run the browser check.

- Run the app with `make run`, then open
  `http://127.0.0.1:8080/dev/identity` and choose who you are signed in as.
  Enter the roles that person holds in the app, separated by commas, such as
  `user` or `user,admin`. This stand-in for the sign-in service exists only
  in the local build.
- If you work with an AI assistant such as Claude Code, ask it to read
  `AGENTS.md` first; the rules there are the ones CI enforces.
  `docs/RECIPES.md` has worked examples of the usual changes, and
  `docs/SECURITY.md` sets out what keeps the app safe.
- Before each push, run `make generate` and commit what changed, then run
  `make ci`, which runs everything CI runs and lists anything it skipped.

## Keeping the app up to date

Renovate proposes each new version of `vps-app-kit` as a pull request. Patch
releases merge on their own once CI passes; minor and major releases, and the
CI workflow, wait for you to merge them. If such a pull request fails because
a generated file changed, run `make generate`, commit, and push to its
branch. If the repository is under your own account rather than the
organisation that holds the server's apps, install the Renovate GitHub app
(github.com/apps/renovate) on it; otherwise ask the platform owner to add it
to the update bot.

## Commands

| Command | Does |
|---|---|
| `make run` | Runs the app locally with the dev sign-in stand-in |
| `make test` | Vets and tests the code, with `go test -tags kittest ./...` |
| `make lint` | Runs formatting, staticcheck, govulncheck and the platform's checks |
| `make ci` | Runs everything CI runs: lint, the race tests and `make check-generated`, then gitleaks, the image, the locked-down probe, kitgate and the standalone profile when Docker is running, and kitmutate |
| `make generate` | Regenerates the stylesheet, the Caddy snippet, the connections page and the records page |
| `make check-generated` | Fails when `make generate` would change a committed file, as CI does; if it fails, check the diff it prints and commit it |
| `make pack` | Copies the brand pack that `brand/brand.yaml` names into `brand/pack/`; run `make generate` after it |
| `make image` | Builds the container image |
| `make standalone` | Runs the app behind Caddy and Authelia without the platform, and checks who can reach it (`docs/STANDALONE.md`) |

## Deploying

CI publishes the image on every push to `main`. The platform owner puts it
on the server; `docs/DEPLOYING.md` sets out what you send them and what they
do with it.

## Portability

The app does not need the platform to run. `deploy/standalone/` runs it on
any Linux host with Docker, behind Caddy and Authelia, with the same generated
routes that the platform uses. `docs/STANDALONE.md` sets out the steps, what
the platform no longer does for you, where the trust boundary lies, and how to
bring the data across. `make standalone` checks the profile on your computer,
and `make ci` runs the same check.
