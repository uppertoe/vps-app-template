# Deploying the app

The app runs on a server that someone else looks after: the platform owner.
Building the app falls to you; putting it on the server falls to them. This
page sets out what each of you does.

## What you do

1. **Get CI green on `main`.** Every push to `main` builds the image and
   publishes it as `ghcr.io/<owner>/<repo>`, tagged `main` and
   `sha-<commit>`. The app is ready to hand over once the CI run on `main`
   has passed.
2. **Fill in the design docs.** `design-docs/_index.md` says what the app is
   for, who uses it and who decides its rules. If the app holds personal or
   health information, `design-docs/privacy.md` and the `/privacy` page must
   say what it holds and for how long.
3. **Check `app.yaml`.** The data class must be honest, and every outside
   service the app talks to must be listed.
4. **Check who can pull the image.** Run `make image-access`. An image
   from a public repository is public, and the server pulls it without
   signing in. An image from a private repository is private: the server
   must be signed in to GHCR with a token that can read it, as "A private
   image" below describes, and the platform owner's account needs read
   access to the package (on GitHub: Packages, then the image, then Package
   settings) so that the server's update bot can see new builds. An image
   in the same organisation as the server's token needs no extra access.
5. **Write the handover.** In `deploy/handover.yaml`, say who should hold
   each of the app's roles, such as "everyone at example.org" for the user
   role, and list any outside account the app uses with the settings that
   hold its credential. Then run `make handover`, which writes
   `bin/handover.json` and sends nothing anywhere. The file holds the
   published image's digest, the app's declaration and its server bundle
   exactly as they are, the setting names from
   `deploy/apps/<name>/.env.example` (never the values), the address and
   your answers. `make handover` refuses while a `provisional: HARD:`
   decision remains, and when the published image's declaration differs
   from `deploy/declaration.json`, which means CI has not yet published the
   commit you are on. Without Docker, give the digest from the CI run as
   `make handover DIGEST=sha256:...`.
6. **Send `bin/handover.json` to the platform owner** with the repository's
   address. The file holds no secret.

Never send a secret by email or chat. Settings such as API keys are entered
on the server by the platform owner, or handed over in person.

## What the platform owner does

These steps run in the server repo, as the scaffold's
`docs/04-server-repo.md` describes. The scaffold's
`docs/16-working-on-a-server.md` covers settings and one-off commands on the
server in detail (https://github.com/uppertoe/vps-base-template/blob/main/docs/16-working-on-a-server.md).

1. **Add the app.** With the author's `handover.json`, run
   `python3 scaffold/scripts/server/register-app.py handover.json`, which
   checks the file, writes `apps/<name>/` with the image pinned by digest,
   and lists the remaining steps; review what it wrote before committing.
   Without a handover, copy `deploy/apps/<name>/` from the app's repository to
   `apps/<name>/`. Pin the image by digest:
   `image: ghcr.io/<owner>/<repo>:main@sha256:<digest>`, where
   `docker buildx imagetools inspect ghcr.io/<owner>/<repo>:main` shows the
   digest. Add `- apps/<name>/docker-compose.yml` to the `include:` list in
   the root `docker-compose.yml`. If the image is private, the server must
   be signed in to GHCR before the first deploy, as "A private image" below
   describes.
2. **Render the routes.** Run
   `bash scaffold/docker/render-caddy-routes.sh && git add .generated`. The
   app's `.caddy` file is generated from its routes, so it is copied as it
   is and never edited in the server repo.
3. **Let Renovate follow it.** If the image is outside the namespaces in
   `renovate.json5`'s first-party list, add it there. Renovate then proposes
   each new digest of the `main` tag, CI in the server repo checks it, and
   Renovate merges it.
4. **Turn on push to deploy.** Add the repository secret
   `RENOVATE_DISPATCH_TOKEN` to the app's repository
   (`gh secret set RENOVATE_DISPATCH_TOKEN -R <owner>/<repo>`); the scaffold's
   `docs/04-server-repo.md`, "Push to deploy for a first-party app",
   describes the token. Each push to `main` then reaches every server that
   runs the app in about fifteen minutes. Without it, new images wait for
   Renovate's daily run.
5. **Settings.** Set each name from `.env.example` in the server repo's
   encrypted file, `secrets/apps/<name>/.env.sops`, one at a time:
   `printf '%s' "$VALUE" | bash scripts/set-app-secret.sh <name> <KEY>`, or
   `--prompt` to type it unseen. `PUBLIC_URL` is the app's address. Nothing
   is edited on the server: the deploy renders the file there.
6. **Roles.** Once the app is deployed, the sign-in service's admin pages
   list it with the roles from its snippet. Give each role to the people the
   author named: a domain group, a list or named people.
7. **Group members.** If `app.yaml` lists groups under `members`, the
   app's snippet carries a `scaffold-members` line, and the route renderer
   adds the app to the gateway's list of readers by itself. The only secret
   is a token shared by the app and the gateway (the name upper-cased, with
   `-` as `_`):

   ```bash
   T=$(openssl rand -hex 32)
   printf '%s' "$T" | bash scripts/set-app-secret.sh auth MEMBER_READER_TOKEN_<NAME>
   printf '%s' "$T" | bash scripts/set-app-secret.sh <name> GATEWAY_MEMBERS_TOKEN
   unset T
   ```

   Set `GATEWAY_MEMBERS_URL=http://auth-members:8081` in the app's settings
   the same way. The renderer also gives the app a private network to the
   gateway; never add the app to `auth_proxy`, and never publish port 8081.
   After deploying,
   `sudo docker exec deploy-<name>-1 /app -members <group>` on the server's
   admin alias shows what the app receives.
8. **Backups.** If the app holds anything worth keeping, set the names from
   `backup.env.example` with `set-app-secret.sh --backup <name> <KEY>`, which
   writes `secrets/backup/services/<name>.env.sops`. The deploy installs it
   for restic. The backup copies the hourly snapshot in `/data/snapshot`,
   never the live database.
9. **DNS and deploy.** Point `<subdomain>.<domain>` at the server, then
   commit signed and push. The server deploys the push by itself; the guide
   says how to tell the deploy has finished.

### A private image

The server pulls each image when it deploys. For a private image it must
already be signed in to GHCR, or the deploy fails with "unauthorized".
`make image-access` in the app's repository says whether the image is
private. The sign-in is made once per server and covers every private image
the token can read.

1. Create a classic GitHub token with only the `read:packages` scope (GHCR
   does not accept fine-grained tokens), from an account that can read the
   app's package, and note its expiry date.
2. From your own computer, sign the server in, and store the same token as
   the server repo's `GHCR_READ_TOKEN` repository secret, which its CI uses
   to check the image's provenance. The token is typed unseen and passed on
   stdin, so it appears in no command line on either machine:

   ```bash
   printf 'GHCR token: '; read -rs GHCR_TOKEN; echo
   printf '%s' "$GHCR_TOKEN" | ssh <admin-alias> 'sudo -n docker login ghcr.io -u <github-user> --password-stdin'
   printf '%s' "$GHCR_TOKEN" | gh secret set GHCR_READ_TOKEN -R <owner>/<server-repo>
   unset GHCR_TOKEN
   ```

   `<admin-alias>` is the server's admin SSH alias, and `<github-user>` is
   the account that owns the token. On a server in restricted mode the
   deploy pulls as root, so the sign-in is root's. On a server that is not
   in restricted mode, sign in as the deploy user instead: drop `sudo -n`
   and use the deploy user's alias.

Before the token expires, repeat step 2 with a new one.

### Checking the image's provenance

An image from a public repository carries a signed record of the commit and
workflow that built it. GitHub does not sign one for a private repository on
most plans; such an image still carries its source repository and commit as
labels, which the server repo's provenance check reads. For a signed record,
the signer is the kit's shared CI workflow, so name it when verifying:

```
gh attestation verify oci://ghcr.io/<owner>/<repo>:main --owner <owner> \
  --signer-workflow uppertoe/vps-app-kit/.github/workflows/app-ci.yml
```

### An app with sensitive information

If `app.yaml` says `data_class: health`, the app shows a prototype banner on
every page until `compliance/health-attestation.md` exists in its
repository. Before real sensitive information goes in, the server must
meet the tripwire in its compliance pack: hosting in the jurisdiction the server's compliance pack requires, TOTP for
administrators and encryption at rest. The attestation records that it does.
