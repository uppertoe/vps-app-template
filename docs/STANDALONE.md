# Running the app without the platform

The app can run on any Linux host with Docker, without the platform
and its sign-in gateway. The files in `deploy/standalone/` start three
containers: Caddy, which serves the app over HTTPS; Authelia, which signs
people in; and the app. Caddy reads the same generated routes,
`deploy/apps/starterapp/starterapp.caddy`, that the platform reads, so every
page keeps the access level the code gives it.

An app with workspaces (`tenancy` in `app.yaml`) needs Interlock, the
platform's sign-in gateway, and cannot run in this profile. Interlock signs
the workspace each person works in, and the app takes the workspace only
from that signature. Authelia signs no workspace, so the app refuses to
start here, and `scripts/standalone-check.sh` skips such an app and says why.

`scripts/standalone-check.sh` starts this profile with test people and checks
its boundary. `make standalone` and `make ci` run the check on your computer,
and the template's CI runs it on every change to the template.

## What changes without the platform

| | On the platform | In this profile |
|---|---|---|
| Signing in | The gateway signs people in with a one-time code sent by email. | Authelia signs people in with a password and an authenticator app. Only the people listed in `users.yml` can sign in. |
| Who holds each role | The platform owner sets each role on the gateway's admin pages, by domain, list or named person. | Each person's groups in `users.yml` are their roles. A group gives the same role in every app on the host. |
| Guests, network access and break-glass cards | The gateway offers all three. | None of the three exists. A page that a network or a card could open on the platform needs a signed-in person here. |
| Signed identity | The gateway signs every identity it sends, and an app set to enforce refuses any identity the gateway did not sign. | Signed identity is off. The app trusts the identity headers because Caddy is the only way in, as the next section explains. |
| Workspaces | Interlock signs the workspace each person works in, and an app with workspaces keeps each workspace's records apart. | An app with workspaces cannot run. |
| The host | The platform hardens the host to CIS Level 2, audits it, and applies security updates. | The host's owner hardens and updates the host. |
| Backups | The platform copies the hourly snapshot off the server and checks the copies every week. | The hourly snapshot stays on the host until you copy it off. |
| Deploying | Once push to deploy is on, each push to `main` reaches the server within about fifteen minutes. | You pin the new image and restart the app. |
| Updates | Renovate keeps every image on the server current. | Renovate proposes new Caddy and Authelia images in the app's repository, and you apply them on the host. |
| Alerts and logs | The platform sends alerts, keeps the access log and exports the logs. | Docker keeps each container's log on the host. |
| Health information | The server's compliance pack records the safeguards. | You meet the obligations for health information yourself. |
| The containers | Every container runs as a non-root user, with no capabilities, a read-only file system and memory limits. | The containers carry the same hardening. |
| The app's own checks | The app checks every role, every record rule and every write's origin. | The app makes the same checks. |

## Setting it up

1. **Prepare the host.** Any Linux host with Docker Engine and Compose
   v2.24 or later will do. Point two DNS names at the host:
   `starter.<DOMAIN>` for the app and `auth.<DOMAIN>` for Authelia. Open
   ports 80 and 443.
2. **Copy the files.** Copy `deploy/standalone/` and
   `deploy/apps/starterapp/` from the app's repository to the host, side by
   side under one `deploy/` folder. Run the commands below in
   `deploy/standalone/`.
3. **Fill in the settings.** Copy each example file, then edit the copy:

   ```sh
   cp .env.example .env
   cp authelia.env.example authelia.env
   cp app.env.example app.env
   cp authelia/users.yml.example authelia/users.yml
   ```

   Set `DOMAIN` and `ACME_EMAIL` in `.env`. Replace each value in
   `authelia.env` with the output of `openssl rand -hex 32`, and keep a copy
   in the password manager. Set `PUBLIC_URL` in `app.env` to
   `https://starter.<DOMAIN>`.
4. **Pin the app's image.** In `docker-compose.yml`, replace
   `image: ghcr.io/OWNER/REPO:main` with the image pinned by its digest,
   which `docker buildx imagetools inspect ghcr.io/OWNER/REPO:main` shows. If
   the image is private, sign the host in to GHCR first with
   `docker login ghcr.io` and a token that can read packages.
5. **List the people.** Each person in `authelia/users.yml` needs a password
   hash, an address and their groups; the example file says how to make a
   hash. Everyone who may use the app belongs in the `user` group, and an
   administrator belongs in `admin` as well. Group names must use only
   lower-case letters, digits, hyphens and underscores, because the app
   refuses a request that carries any other role name.
6. **Start the stack** with `docker compose up -d`. Caddy obtains the
   certificates from Let's Encrypt when the stack starts.
7. **Add an authenticator for each person.** Each person signs in at
   `https://auth.<DOMAIN>` with their password, and Authelia then asks them
   to add an authenticator app. Before that, Authelia sends the person a
   one-time code by email. Until SMTP is set up under `notifier` in
   `authelia/configuration.yml`, Authelia writes the code to a file instead,
   and you can read it with
   `docker compose exec authelia cat /var/lib/authelia/notification.txt`.

After a change to `users.yml`, restart Authelia with
`docker compose restart authelia`. To update the app, pin the new digest in
`docker-compose.yml`, then run `docker compose up -d`.

## The trust boundary

The app learns who is signed in from three request headers: `Remote-Email`,
`Remote-User` and `Remote-Roles`. On every page that needs a role, Caddy
deletes any identity header the client sent, asks Authelia who is signed in,
and copies Authelia's answer into those three headers. Caddy then refuses a
person who does not hold the page's role, and the app checks the role again
itself. On a public page, Caddy deletes the identity headers and Authelia's
session cookie, and the app ignores any that remain.

Signed identity is off in this profile. On the platform, the gateway also signs
each identity, so an app set to enforce can refuse a request that reached it
by any path other than the gateway. Authelia does not sign identities, so here
the app accepts the headers as they arrive. The headers can be trusted only
because Caddy is the only way to reach the app:

- The app publishes no port.
- The app's network is shared only with Caddy and has no route to the
  internet.

Anyone who can send a request to the app by another path can claim to be
anyone. That includes a container added to the app's network, a port
published on the app, and anyone with root on the host. Keep the app's
network to the app and Caddy, and treat anyone with root on the host as able
to read and change everything the app holds.

A group in `users.yml` gives the role of that name in every app on the host
that declares it. If two apps on one host need different administrators, run
a separate Authelia for each app, or give the roles different names in each
app's `app.yaml`.

## Moving the data

The app keeps everything in one SQLite file, `/data/app.db`, on the
`app_data` volume, and writes a consistent copy to `/data/snapshot/app.db`
every hour. The snapshot is the file to move or back up, because a copy of the
live file taken mid-write may not restore.

### Bringing the data from the platform

Ask the platform owner for the app's latest snapshot. On the server the
snapshot is in
`/var/lib/docker/volumes/deploy_starterapp_data/_data/snapshot/app.db`, and
the platform's backup holds the earlier ones. Put the file in
`deploy/standalone/` on the new host as `app.db`, then stop the app, copy the
file into its volume and start the app again:

```sh
docker compose stop starterapp
docker compose run --rm --no-deps -v "$PWD/app.db:/in/app.db:ro" --entrypoint sh volume-init \
  -c 'rm -f /app-data/app.db-wal /app-data/app.db-shm && cp /in/app.db /app-data/app.db && chown 65532:65532 /app-data/app.db'
docker compose up -d
```

The people who used the app on the platform need an entry each in `users.yml`,
with the same address as before, so that the records they added remain
theirs.

### Backing up

Copy the snapshot off the host every night, for example from cron:

```sh
cd /path/to/deploy/standalone && docker compose cp starterapp:/data/snapshot/app.db "/backup/app-$(date +%F).db"
```

Then copy the backup folder to storage away from the host. Back up Authelia's
database, `/var/lib/authelia/db.sqlite3` on the `authelia_data` volume, in
the same way: it holds each person's authenticator, and without it everyone
adds their authenticator again. Keep `.env`, `authelia.env`, `app.env` and
`users.yml` in the password manager.

The snapshot is an ordinary SQLite file, which any SQLite tool opens, and
`sqlite3 app.db .dump` writes it out as SQL.

## Using oauth2-proxy instead of Authelia

Authelia is the profile's choice because it holds the people, their groups and
their second factor itself, so the profile needs nothing outside the host. An
organisation that already signs its staff in through an OpenID Connect
provider, such as Microsoft Entra ID or Google, may prefer oauth2-proxy in
front of that provider. The template does not test this arrangement. Three
changes adapt the profile:

- Replace the `authelia` service with oauth2-proxy, served at
  `auth.<DOMAIN>` with its cookie set for `.<DOMAIN>`, and started with
  `--reverse-proxy`, `--set-xauthrequest` and the provider's settings.
- In the Caddyfile's `authelia_role` snippet, send `forward_auth` to
  `oauth2-proxy:4180` with `uri /oauth2/auth`, copy
  `X-Auth-Request-Email>Remote-Email`, `X-Auth-Request-User>Remote-User` and
  `X-Auth-Request-Groups>Remote-Roles`, and redirect a 401 answer to
  `https://auth.<DOMAIN>/oauth2/start` with the page's address as `rd`.
- Make sure the provider sends groups named as the app's roles. A provider
  that sends group identifiers, as Entra ID does by default, needs app roles
  or a mapping set up on the provider first.
