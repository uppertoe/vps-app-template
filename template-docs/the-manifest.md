---
title: The manifest
summary: How app.yaml declares the app's roles, the class of information it holds and every outside service it talks to, and who approves a change to it.
weight: 3
lastmod: 2026-12-06
---

Each app has one manifest, `app.yaml`. The app reads it at start-up, and CI
reads it on every run. The manifest is where the app states, in a form that
can be reviewed, who it serves, what it holds and where information goes.

## What the manifest declares

| Entry | What it declares | What follows from it |
|---|---|---|
| Name, title and subdomain | The app's folder and service name on the server, the name people see, and its address | The proxy snippet and the server files use these names |
| Roles | Each role beyond `user`, which every app has, with a label | The gateway lists the roles on the app's page, where the server's administrator gives them to people |
| Data class | The most sensitive information the app holds: none, personal or health | A personal or health app must fill in its privacy page; a health app shows a prototype banner until its safeguards are recorded |
| Outbound | Each outside HTTPS service, with its purpose and the information it receives | The app's client refuses any host not listed, and the connections page is generated from the list |
| Email | The mail service, its purpose and what each email contains | The app sends email only through the kit's mailer, and the connections page lists the entry |
| Webhooks | Services that send the app signed deliveries | Each needs a route of the webhook kind |
| Members | Gateway groups whose members the app reads when nobody is signed in, such as for a weekly email | The server gives the app a private network to the gateway only when this list is not empty |
| Libraries | Every third-party Go library the app uses, with what it is for | `make lint` fails on a library that is not declared, so one that makes its own connections is seen in review |
| Records | Each table that holds records people add, with who may read and who may change them | The kit's ownership package enforces each rule, the records page is generated from the list, and the access matrix tests it |

The template's `docs/DECISIONS.md` (the decisions checklist) settles most of
these entries with the author before the first page is written.

## Roles

A role names what a person may do in the app, such as `admin` or
`coordinator`. The app never decides who holds a role. The gateway's
administrator gives each role to people on the app's page in the gateway:
for example, the user role to everyone at one organisation's email domain
and the admin role to named people. The
[gateway's pages](../gateway/_index.md) describe how roles are given and
checked.

## Records

Each table that holds records people add is declared with one rule for
reading and one for changing. `private` admits only the person who added the
record. `managed` adds the holders of one role, such as administrators, and
`role` admits every holder of one role on every record. `public` admits
everyone who may open the page, and needs a reason, which the records page
publishes. A break-glass card and a device on the organisation's network
name nobody, so they never pass `private` or `managed`. The app's access
matrix, `design-docs/access-matrix.md`, sets out what each kind of reader may
do, and the app's tests check every row.

## Data class

The class must be honest. An app that holds names or email addresses,
including its own users', is personal. An app that holds sensitive
information about a person, such as health records, is health, and free
text about a person counts even without a name if it could identify them. A personal or health app must describe what it holds,
who sees it, where it is kept and for how long, both on its `/privacy` page
and in its design docs, and `make lint` fails until it does.

A health app shows a banner on every page stating that it is a prototype and
must not hold real sensitive information, and CI gives the same warning,
until the
maker records in `compliance/health-attestation.md` that the server meets
the platform's tripwire: hosting in the jurisdiction the server's compliance pack requires, a second factor for
administrators and encryption at rest. Nothing is blocked, so a prototype can
be built and shown. The record is reviewed by the repository's owner; its
existence is not, by itself, evidence of compliance.

## Outside services

An app reaches the outside world only through the client the kit gives it,
which connects only to the hosts in the manifest, over HTTPS, and never to
an address inside the server. Each entry says what the service is for and
what information it receives, and the generated connections page publishes
that list in the app's design docs. A service such as an AI model may keep
what it receives, possibly in another country, which is why the entry must
name the information.

## Who approves a change

The repository's CODEOWNERS file names a person who must approve any change
to `app.yaml`, to `compliance/` and to the CI workflows. The setup script
asks for that person's GitHub username. A change to the data class, an
outside service or the compliance record therefore cannot merge without
that person seeing it, provided the repository's branch protection requires
their review.
