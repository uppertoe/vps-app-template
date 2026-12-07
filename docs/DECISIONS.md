# Decisions for your app

Seven decisions shape who can reach your app and what happens to the
information in it. The assistant that builds the app goes through them with
you, one at a time, before it writes the first page, and records each
answer in the "Decisions" section of `design-docs/_index.md`, the app's
decisions log. You can change most of them later. The three marked as hard
to undo are worth settling first.

If the assistant works while you are away, it records a guess for each
decision as `provisional:` in the log. For the three that are hard to undo,
it chooses the most restrictive option, marks the line
`provisional: HARD:`, and does not deploy the app until you have confirmed
them. CI does not publish the app while such a line remains, and a server
refuses an image that was built with one. It marks its guesses about who may read and change each kind of
record in the same way, in `app.yaml` and under the access matrix in
`design-docs/access-matrix.md`. Confirm or change each line, then remove the
marker. CI counts the lines that remain in each place.

Opening a page to more people later is easy, but information that has been
seen or sent cannot be taken back. When you are unsure, choose the narrower
option.

## 1. Decide who can reach each page

Every page has one access level, which the assistant sets in
`internal/web/server.go`.

- A **public** page can be opened by anyone in the world. Anyone can also
  fill in a form on a public page, including automated programs that send
  rubbish.
- A **signed-in** page needs a person who has signed in with the app's User
  role.
- A page for **a named role**, such as Administrator, needs a person who
  holds that role.

Recommended: signed in, unless the page is meant for people outside the
organisation.

## 2. Decide whether the organisation's network may open pages without sign-in

This decision is hard to undo.

The server owner can give the app's User role to the organisation's
network. A page that allows the network then opens without sign-in on any
device connected to that network. If a guest network reaches the app from
the same address as the organisation's own computers, visitors' devices can
open the page too. The app cannot tell who is reading such a page, so the
page cannot show or save anything about the reader.

Recommended: allow the network only on pages that you would be comfortable
for any visitor to the building to read.

## 3. Decide who holds each role

The app lists its roles in `app.yaml`, and the server owner decides who
holds each one on the sign-in service, never in the app. A role can be
given to everyone with one organisation's email address, which is thousands
of people, to a list or to named people. It can also be given to guests who
register themselves, which admits anyone who has an email address.

Tell the server owner who each role is for, such as "the team
leaders" or "the training coordinators".

Recommended: give the Administrator role to named people only.

## 4. Decide who can see each record

A record that belongs to one person, such as their own notes, should be
shown only to that person. A record that everyone with the role shares
should say so on the page, so that nobody writes in it what they would keep
private. Each kind of record is declared under `records` in `app.yaml` with
the author's answer, and `design-docs/access-matrix.md` sets out, action by
action, what the owner, another person, an administrator, a visitor, the
organisation's network and a break-glass card may do.

Recommended: settle this before the first record is saved, because
changing it later means checking every page that shows records.

## 5. Decide what the app keeps about people

This decision is hard to undo.

- An app that holds no information about identifiable people is class
  **none**.
- An app that holds names or email addresses, including its own users', is class
  **personal**, and needs a privacy page that says what it holds and for how
  long.
- An app that holds sensitive information about a person, such as health
  records, is class **health**. Free text about a person counts, even
  without a name, if it could identify them. A `health` app cannot go into
  use until the server owner has recorded the safeguards that sensitive
  information needs.

Recommended: keep sensitive information out of the app unless it is the
app's purpose, and tell the server owner before you start if it is.

## 6. Decide what leaves the server

This decision is hard to undo.

Every outside service the app calls, such as an AI model or an email
service, receives the information the app sends it. The service may keep
that information, and may keep it in another country. The assistant lists
each service in `app.yaml` with what it receives.

Recommended: send each service only what it needs, and never send sensitive
information to one without the server owner's agreement.

## 7. Decide whether anyone needs a page without an account

A break-glass card lets someone without an account, such as a stand-in who
covers for a colleague, open chosen pages by scanning a QR code. A card opens only the pages
the app allows for cards. Whoever holds a card can read everything it
opens, so a card that is lost or photographed works for the finder until
the server owner withdraws it.

Recommended: no card pages, unless a real situation calls for one.
