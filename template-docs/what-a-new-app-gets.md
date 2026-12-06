---
title: What a new app gets
summary: The parts the starter already has, the platform's checks it already passes, and what the maker still has to get right.
weight: 1
lastmod: 2026-12-06
---

The maker creates a repository from the template on GitHub and runs one
script, `scripts/init.sh`. The script asks for the app's name, title,
address and class of information, and for the maker's name and contact
address. It then renames everything, removes the files that belong only to
the template, regenerates the files built from the code and runs the tests.
The result is a working app that passes CI on its first push.

## The parts

| Part | What the app has |
|---|---|
| Language | Go, built as one small program with no shell in its container image |
| Pages | Server-rendered templates, with htmx for partial page updates and Alpine for small behaviours in the browser; every form also works without JavaScript |
| Data | SQLite in one file, with numbered migrations and an hourly snapshot that the server's backup copies |
| Sign-in | The platform's [gateway](../gateway/_index.md), which tells the app who the person is and which of the app's roles they hold |
| Look | A brand folder that either names an organisation's shared pack, from the organisation's own repository, or holds the app's own palette, logo and fonts |
| Local sign-in | A stand-in for the gateway that exists only in the local build, so the maker can try the app as different people |
| Design docs | A `design-docs/` starter, with a front page, a privacy page, an access matrix, and connections and records pages generated from the manifest |
| Compliance | A `compliance/` folder where a health app records that the server's safeguards are in place |
| Server files | A `deploy/` folder that the platform owner copies into the server repo |

Every route in the app is registered with an access level, such as public,
signed in, or a named role. A route without a level does not compile. The
reverse proxy's rules for the app are generated from the same list of
routes, so the proxy and the app cannot disagree about who may open a page.

## The checks

The app's CI calls a shared workflow in the app kit, pinned by commit, so an
app cannot choose a weaker or altered set of checks. The workflow runs on
every push.

| Check | What it proves |
|---|---|
| Tests, formatting, staticcheck and govulncheck | The code builds, passes its tests and reaches no known vulnerability in the libraries it uses |
| The platform's checks (`kitlint`) | The code avoids the patterns the platform forbids, such as inline scripts, unescaped HTML, undeclared outside connections, undeclared libraries and a hand-edited proxy snippet |
| A secrets scan | No secret has been committed anywhere in the repository's history |
| A locked-down run | The image starts read-only, without privileges and as a non-root user, and refuses forged identity headers on every gated page |
| The gateway check (`kitgate`) | The app, run behind the real proxy and the published gateway, admits exactly the people each route's level names |

A push to `main` that passes every check publishes the image. The template's own CI also opens the starter's pages in a browser and
requires them to work under the content security policy. The maker can run
most of the checks locally with `make test` and `make lint` before pushing.

## What the app must still get right

The checks catch ordinary code that breaks the platform's rules. They are
not a sandbox, and code written to evade them can do so. The kit also
cannot know which records belong to whom until the app declares them under
`records` in its manifest. Once a table is declared, the kit enforces its
rules, and the app's access matrix tests them for six kinds of reader. The
starter's notes are declared shared with everyone who signs in, which the
page says. The template's `docs/SECURITY.md` lists each safeguard
with the test that proves it.
