---
title: From the repository to a server
summary: How an app goes from its repository to the department's server, what the maker and the platform owner each do, and how the app is kept up to date.
weight: 4
lastmod: 2026-12-05
---

The maker builds the app, and the platform owner puts it on the server. The
template's `docs/DEPLOYING.md` sets out each side's steps in full. This page
describes the path in outline.

```mermaid
flowchart LR
  A[Push to main] --> B[CI checks]
  B --> C[Image published]
  C --> D[Server repo pins the image]
  D --> E[Signed push to the server repo]
  E --> F[The server deploys the push]
```

## What the maker does

Every push to `main` that passes CI publishes the app's container image to
GitHub's registry. The maker hands the app over once CI is green on `main`,
the design docs say what the app is for and who decides its rules, and the
manifest is honest. The maker then sends the platform owner the
repository's address, the address the app should be served at, the names
of any settings it needs, and who should hold each of its roles. A setting's
value, such as an API key, is never sent by email or chat.

## What the platform owner does

The platform owner copies the app's `deploy/` folder into the server repo
and pins the image by its digest, so that the server runs exactly the image
CI checked. The owner then renders the proxy routes, enters each setting in
the server repo's encrypted settings, and gives the app's roles to the
people the maker named. If the app holds anything worth keeping, the owner
also turns on its backup, which copies the app's hourly snapshot rather than
the live database. A signed push to the server repo then reaches the
server, which deploys it by itself. The
[platform's pages](../platform/building-a-tool.md) describe the server side
of this path.

## Keeping the app up to date

Once the app is on a server, the update bot proposes each new digest of the
app's image to the server repo, and CI there checks it before it merges.
When the platform owner has also given the app's repository a token that can
ask the bot for an early run, each push to `main` reaches the server in
about fifteen minutes with no one merging by hand. Without the token, a new
image waits for the bot's daily run.

The app's shared parts come from the app kit, pinned to a version in the
app's `go.mod` and CI workflow. The update bot proposes each new kit version
to the app's repository. A patch release merges on its own once CI passes,
and a minor or major release, or a change to the CI workflow, waits for the
maker to merge it. The rules and guides the app shares with the template,
such as `AGENTS.md` and the docs, are brought up to date with
`make template-sync`, which updates each one the app has not changed and
shows the template's change to each one it has. The starter code is the
app's own once the app is created, and is never updated.

## An app with sensitive information

An app whose manifest says `data_class: health` may be deployed and shown as
a prototype. Before real sensitive information goes in, the server
must meet the platform's tripwire, and the app's compliance record must say
so, as [the manifest](the-manifest.md) describes.
