---
title: Steering the assistant
summary: How AGENTS.md and the decisions checklist keep an AI assistant inside the platform's rules, and why CI backs every rule.
weight: 2
lastmod: 2026-12-06
---

The template assumes that much of an app's code will be written by an AI
assistant, directed by a maker who may not read every line. The template
therefore states its rules in a form the assistant follows, and CI enforces
the rules so that an assistant which ignores one is caught before the app
is published.

## AGENTS.md

`AGENTS.md`, at the top of the repository, holds the rules for working in
the app. The repository's `CLAUDE.md` imports it, so Claude Code reads it
at the start of every session, and the README tells the maker to ask any
other assistant to read it first.

| Area | What the rules require |
|---|---|
| Who may reach a page | Every route carries the narrowest access level that works; the person's identity is read only from the gateway, never from a header, cookie or form; who holds a role is decided on the gateway, never stored in the app |
| The page | No inline scripts, inline styles or unescaped HTML; behaviour lives in named Alpine components; nothing is loaded from another site |
| Data | Every query passes its values as parameters; a schema change is a new migration; each table of people's records is declared under `records`, reached only with an ownership grant or scope, and given rows in the access matrix in the same change, and a `no` cell is never changed to make a test pass; the class of information is declared honestly |
| Other services | Every outside service, library and email sender is declared in the manifest, and the app calls out only through the client it is given |
| The server | Settings and one-off commands follow the scaffold's guide to working on a server, and no secret goes in code, the manifest, the docs or a command line |

`AGENTS.md` sends the assistant to three further pages before it writes.
`docs/CONVENTIONS.md` sets out how a feature is put together, `docs/COPY.md`
sets out how text in the app is written, and `docs/RECIPES.md` gives worked
examples of the usual changes, such as a page for one role, records that
belong to one person, an outside service, email, a webhook and a scheduled
job. The template's own CI compiles every recipe, so the examples stay
correct as the kit changes.

## The decisions checklist

Some choices about an app are the author's to make, not the assistant's.
The decisions checklist, `docs/DECISIONS.md` in the template, is the list
the assistant walks the author through, one decision at a time, before it
writes the first page. It records each answer in one place, the decisions
log in the app's design docs, and the manifest holds the settings that
follow from them.

| Decision | Hard to undo |
|---|---|
| Who can reach each page | No |
| Whether the organisation's network may open pages without sign-in | Yes |
| Who holds each role | No |
| Who can see each record | No |
| What the app keeps about people | Yes |
| What leaves the server | Yes |
| Whether anyone needs a page without an account, through a break-glass card | No |

Each decision gives a recommended answer, and the checklist advises the
narrower option when the author is unsure, because a page can be opened to
more people later but information that has been seen or sent cannot be
taken back. The checklist states plainly that a page open to the organisation's
network also opens on visitors' devices if a guest network reaches the
server from the same address as the organisation's own computers.

When the assistant works unattended, it records its guess at each decision
as provisional, and CI lists every provisional line until the author
confirms it. The three decisions that are hard to undo are never guessed
silently: the assistant chooses the most restrictive option, marks it as a
hard decision that CI warns about more loudly than any other, and does not
deploy the app until a person has confirmed it.

## Why CI backs the rules

An assistant can misread or forget a rule, so each rule in `AGENTS.md` that
a machine can check is also checked by CI. The template's self-test keeps a
set of deliberately unsafe variants of the starter, such as one with an
inline script, one that talks to an undeclared host and one with a
hand-edited proxy snippet, and requires the checks to fail on every one. A
weekly run repeats the self-test against the newest kit, so that a kit
release which breaks the template is found before a maker meets it.
