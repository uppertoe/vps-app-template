---
title: The app template
summary: A starting point for a small web app on the platform, built to be safe for a maker who writes the app with an AI assistant.
status: live
contact: Eamonn Upperton
decided-by: Eamonn Upperton, for the department's data lab
weight: 5
lastmod: 2026-12-05
---

The app template, `vps-app-template`, is a GitHub template repository from
which a new web app for the platform is started. It is meant for makers who
are not developers by trade and who build their app with an AI assistant
such as Claude Code. A new app starts with sign-in through the gateway, a
database, a page style and the platform's checks already passing, so that
the maker's work begins with what the app is for.

The template carries a small working app, the starter, with a page of shared
notes and an administration page. A script renames the starter to the new
app, and the maker and the assistant then replace it piece by piece. The
shared parts, such as the router that enforces access levels and the checks
that CI runs, come from [the app kit](../app-kit/_index.md), which the update
bot keeps current in every app. The rules and guides the assistant follows,
such as `AGENTS.md` and the docs, follow the template through
`make template-sync`. Everything else is copied once when the app is
created, and later improvements to the template do not reach it.

[Building a tool](../platform/building-a-tool.md) explains when to choose an
app over a static site, and how the template relates to the kit.

## The pages

[What a new app gets](what-a-new-app-gets.md) lists the parts the starter
already has and the checks it already passes.
[Steering the assistant](steering-the-assistant.md) explains how `AGENTS.md`
and the decisions checklist keep the assistant inside the platform's rules.
[The manifest](the-manifest.md) covers `app.yaml`, where the app declares its
roles, the class of information it holds and every outside service it
talks to. [From the repository to a server](from-the-repository-to-a-server.md)
follows an app from its first push to the department's server, and covers
how it is kept up to date there.

## This folder

These pages live in the template's `template-docs/` folder. The
template's `design-docs/` folder is the starter for each new app's own
pages, so the two are kept apart. A new app may delete `template-docs/`.
