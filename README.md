# Noculus

A private backend for the Quest 3 and, later, the Quest 2 (the Go module is still called `meta-backend`).

A production-oriented Go reimplementation of the **server-side HTTP/GraphQL APIs** that Meta's stock HorizonOS system apps expect for an unlocked Quest 3 (`eureka`) running a private backend network.

This service is designed to sit behind a normal HTTPS reverse proxy on your own domain, as the backend for **URL-patched OTA builds** distributed among a private group. The headset OS itself (kernel, HAL, tracking, controllers, compositor) is untouched.

> **Safety boundary:** this repo contains **no controller-pairing logic** and never touches RUBY/Syncboss controller certificates or NVRAM. Device-identity PKI implemented here is for backend/device authentication only. Controller pairing lives on-device in `/persist` and Syncboss firmware and continues to work offline.

## What is implemented

Everything the stock system apps of firmware 53145330037100520 were found to call has an answer. What that means, and what it doesn't:

| Area | Covered |
|---|---|
| Native apps' GraphQL | 524 persisted operations, plus hard-coded doc ids and text queries. Replies follow the shapes recovered from the decompiled readers. 23 of the 524 are shipped but unused by any app. |
| React Native apps' GraphQL (Store, gallery, first-time setup, reporting, avatar editor) | All 513 operations. `TestRelayDocuments` fails if an app reads a field that has neither data nor an entry in `relay_absent.go`. |
| Platform SDK (`graph.oculus.com/...`) | Users, friends, achievements, leaderboards, challenges, purchases, groups, presence, invites, notifications |
| Accounts | Sign-up, encrypted password login, PIN, sign-in by code (`/device`), sign-in by scanning a phone's code, several users per headset |
| Social | Follows, blocks, privacy, groups, parties, messages, presence, reports |
| Files | Gallery, sharing by link, cloud drive, app backups, bug reports, crash logs, resumable uploads |
| Device | Device certificates and remote provisioning, AppSafety, managed-device calls, casting signalling, OS updates and system app updates |
| Admin API | Users, apps, APKs, entitlements, OTA releases, reports, app requests, coverage list (`GET /admin/v1/operations`) |

Not possible or deliberately absent:

- **No payments.** Apps marked `free` can be taken from the headset's Store; all others are handed out by the administrator. Purchases answer with a readable error.
- **Meta-only services** answer "unavailable" instead of pretending: Horizon Worlds, avatar assets (the editor shows a notice), Facebook/Instagram linking, two-factor codes, work accounts, encrypted-message backup, Meta's phone app push.
- **Live updates.** GraphQL subscriptions return one reply, and there is no MQTT push. Clients see changes at their next request.
- **Not yet tried on a physical headset.** Everything was derived from the firmware and tested against this server only. A few mutation argument names couldn't be recovered; when one arrives under an unknown name the server logs it as `unresolved`.

## Quick start

```bash
cp .env.example .env
# edit .env: set META_ADMIN_TOKEN, META_PUBLIC_BASE_URL, etc.
docker compose --env-file .env up --build -d
curl http://localhost:8080/healthz
```

### On a server without Docker

`.github/workflows/deploy.yml` installs the server at `https://noculus.fluxless.net` on every push that changes it. `deploy/remote.sh` puts everything in `~/noculus` and runs it as two user services: `noculus` and `noculus-tunnel` (a Cloudflare tunnel of its own). If a new version does not start, the old one comes back. Everybody can sign up; `META_REGISTRATION_OPEN=false` turns that off. The admin token is in `~/noculus/.env` on the server. All data is in `~/noculus/data`: the database is the file `noculus.db`, uploads are in `blobstore`. `~/noculus/pki` holds the keys that sign every headset's certificate: **keep a copy of it**, there is no way to make them again.


Build/run directly (Go 1.27+):

```bash
go build ./cmd/meta-server
./meta-server   # reads env vars; makes its database at data/noculus.db
```

`GET /pki/root.pem` exposes the automatically generated private root CA. The root/intermediate private keys are stored in `META_PKI_DIR` (mode 0600, directory 0700) — keep that directory encrypted and backed up.

## Website

The server's own address (`META_PUBLIC_BASE_URL`) opens the Noculus site. People use the same account as in the headset.

- **Store, Library, Headsets:** app pages, ratings and reviews, remote install, headset codes
- **People, Messages, Notifications, Photos:** follow each other, start parties, chat, see and share what the headset synced
- **Settings:** profile, privacy, password, signed-in devices
- **Developer:** everybody can upload an app and run it: builds, release channels with testers, store page, who has it, replies to reviews, achievements, leaderboards, add-ons, destinations, statistics, team. An app is visible to its team and testers only until an administrator approves it. After that, new builds on LIVE go out without another review
- **Manage** (administrators): all apps, the review queue, accounts, reports, system updates, requests the server couldn't answer

To run it, sign in, open `/manage` and enter `META_ADMIN_TOKEN` once; your account is an administrator from then on. Package, version and version code are read from the APK. Packages that belong to the system (`com.oculus.*` and so on) can only be uploaded by administrators. Files go up in pieces, so a proxy with a limit per request, such as a Cloudflare tunnel, doesn't get in the way.

The page and its files are in `internal/httpapi/site/` and are built into the binary; there is no build step. Its session cookie can't be read by scripts and only counts together with a header that other websites can't send. The store pages follow the layout of Meta's web store, under the Noculus name and logo. The typeface is Figtree, icons are Lucide; see `licenses.txt`.

## Phone app

`mobile/` is the Android and iOS app. It has the store with installs on the headset, your headsets, messages, photos with uploads, people, parties and settings, and it sets a headset up over Bluetooth in place of Meta's app: Wi-Fi, device certificate and account. Setup worked on a real Quest 3 and needs a system built for your server. See [docs/PHONE_APP.md](docs/PHONE_APP.md).

## Admin examples

```bash
# Create a friend account
curl -sS -X POST https://api.example.com/admin/v1/users \
  -H "Authorization: Bearer $META_ADMIN_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"email":"friend@example.com","username":"friend","display_name":"Friend","password":"changeme-long-password"}'

# Create an app in the catalog
curl -sS -X POST https://api.example.com/admin/v1/apps \
  -H "Authorization: Bearer $META_ADMIN_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"package_name":"com.example.homebrew","display_name":"Homebrew Demo","category":"Games","version":"1.0.0","version_code":1}'

# Let everybody take it from the headset's Store. Metadata keys are merged; null removes one.
curl -sS -X PATCH https://api.example.com/admin/v1/apps/APP_ID \
  -H "Authorization: Bearer $META_ADMIN_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"description":"A demo","metadata":{"free":true,"screenshots":["https://..."]}}'

# Upload its APK (app id from response)
curl -sS -X POST https://api.example.com/admin/v1/apps/APP_ID/binaries \
  -H "Authorization: Bearer $META_ADMIN_TOKEN" \
  -F version=1.0.0 -F version_code=1 -F file=@app.apk

# Grant entitlement
curl -sS -X POST https://api.example.com/admin/v1/users/USER_ID/entitlements/APP_ID \
  -H "Authorization: Bearer $META_ADMIN_TOKEN"

# Publish an OS update (A/B OTA zip) to the stable channel
curl -sS -X POST https://api.example.com/admin/v1/ota/releases \
  -H "Authorization: Bearer $META_ADMIN_TOKEN" \
  -F channel=stable -F payload=@ota.zip

# Reports from users, requests for apps, and which operations are served
curl -sS https://api.example.com/admin/v1/reports -H "Authorization: Bearer $META_ADMIN_TOKEN"
curl -sS https://api.example.com/admin/v1/app-requests -H "Authorization: Bearer $META_ADMIN_TOKEN"
curl -sS https://api.example.com/admin/v1/operations -H "Authorization: Bearer $META_ADMIN_TOKEN"

# Watch which GraphQL operations the headset calls that are not implemented yet
curl -sS https://api.example.com/admin/v1/unknown-operations \
  -H "Authorization: Bearer $META_ADMIN_TOKEN"
```

### App metadata

| Key | Effect |
|---|---|
| `free` | anybody can take the app from the Store |
| `coming_soon`, `early_access` | shown in the Store; a coming app can't be taken yet |
| `short_description`, `screenshots`, `trailer_url`, `trailer_thumbnail`, `languages`, `headsets` | Store page |
| `website_url`, `privacy_policy_url`, `terms_url` | links on the Store page |
| `system_update` | the headset's updater installs this APK between OS updates, also when it isn't installed yet. The APK needs the signature the headset expects. |
| `update_channel`, `reboot_required` | limit a system update to one OTA channel; restart after it |

### Signing a headset in

- The headset shows a code; the user opens `https://<server>/device` on any browser, signs in and types it.
- The phone app does it over Bluetooth with two sessions from `POST /api/v1/me/headset-tokens`.
- Or an app calls `POST /api/v1/me/headset-codes` and shows the result as a QR code. The headset then shows six digits, which the app sends to `POST /api/v1/me/headset-codes/{code}` as `confirmation_code`.

## Repository layout

```
cmd/meta-server/          entrypoint, graceful shutdown
internal/config/          env configuration
internal/database/        the SQLite file, its tables and how Go values are stored
internal/store/           data access (users, sessions, devices, certs, apps, binaries, entitlements, backups, OTA, telemetry)
internal/auth/            Argon2id password hashing, opaque session tokens
internal/pki/             private root/intermediate CA, device cert issuance, CRL, challenge signature verification
internal/blob/            content-addressed blob store
internal/ota/             OSUpdater release-check protocol: fields parser, OTA package inspection, release selection
internal/graphapi/        GraphQL for native and React Native apps, text queries, Platform SDK
internal/httpapi/         HTTP server, website, middleware, DeviceAuth endpoints, admin/public APIs, metrics
docs/PROTOCOL.md          reverse-engineered protocol notes
docs/ROADMAP.md           what is left
mobile/                   phone app (Android and iOS)
tools/firmware/           scripts that extract the React Native documents from the OTA
```

## Development

```bash
go vet ./...
go test ./...
```

The tests need nothing installed. Each makes its own database file.

To copy the database while the server runs, use `sqlite3 data/noculus.db ".backup copy.db"`: the newest changes can still be in `noculus.db-wal`.

## Protocol extraction provenance

Everything here was derived offline from the Quest 3 OTA (firmware 53145330037100520): JADX decompilation of the system apps, their `*_client_persist_ids.json` assets, and the Hermes bytecode of the React Native bundles. No Meta code or assets are included.
