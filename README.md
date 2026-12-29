# Private Horizon / Meta Backend (`meta-backend`)

A production-oriented Go reimplementation of the **server-side HTTP/GraphQL APIs** that Meta's stock HorizonOS system apps expect for an unlocked Quest 3 (`eureka`) running a private backend network.

This service is designed to sit behind a normal HTTPS reverse proxy on your own domain, as the backend for **URL-patched OTA builds** distributed among a private group. The headset OS itself (kernel, HAL, tracking, controllers, compositor) is untouched.

> **Safety boundary:** this repo contains **no controller-pairing logic** and never touches RUBY/Syncboss controller certificates or NVRAM. Device-identity PKI implemented here is for backend/device authentication only. Controller pairing lives on-device in `/persist` and Syncboss firmware and continues to work offline.

## What is implemented

- **GraphQL persisted-query router** (`GET/POST /graphql`)
  - Dispatches by `client_doc_id` / `doc_id` / `doc` + `X-FB-Friendly-Name` / `fb_api_req_friendly_name`
  - Parses AppSafety-style JSON bodies (`doc_id`, JSON-string `variables`, `access_token`) and Horizon/OCMS-style form/JSON bodies (`client_doc_id`, `variables`, headers)
  - Embeds the **98 operations** extracted from persisted-query maps shipped in `AppSafety`, `DeviceAuthServer`, `Horizon`, `OCMS`, `IdentityManagement`, `RLTrustService`
  - Records every unknown/unimplemented operation in Postgres (`unknown_graphql_operations`) with doc id, friendly name, app hint, variables
- **DeviceAuthServer protocol** (`graph.facebook-hardware.com` paths)
  - `POST /ota_request`, `POST /login_request`, `POST /register`, `POST /login`, `GET /ping`
  - RSA-SHA256 challenge/signature verification, chain validation against the private root CA, device registration, opaque device access tokens (`dva_…`)
  - Private device PKI: root CA + intermediate CA creation, device certificate issuance (CSR or generated RSA-3072), CRL signing (`/pki/root.pem`, `/pki/intermediate.pem`, `/pki/crl`)
- **Identity / accounts**
  - `POST /api/v1/auth/register`, `/login`, `/logout`, `GET /api/v1/me`, `GET /api/v1/apps`
  - Argon2id passwords, opaque user tokens (`omu_…`), session management in Postgres
- **Store / catalog / library (OCMS handlers)**
  - Real database-backed handlers for `ActiveEntitlements`, `ExpiredEntitlements`, `AppStoreItems`, `AppsForPackageNames`, `AppBinaryCombinedQuery`, `DefaultApps*`, `DeviceManifest`, `ReleaseChannelsQuery`, `GetQ4bConsentedApps`, cloud backups (`GetUserCloudBackups`, `FetchUserCloudBackup`, `DeleteUserCloudBackup`, `RestoreCloudBackupToDevice`) and more
- **Binary/asset/backup delivery**
  - Content-addressed blob store with atomic writes, path traversal protection, HTTP Range support
  - `GET /binaries/download/{id}`, `GET /assets/download/{sha}`, `GET /backups/download/{id}` (authenticated)
- **OS update delivery (OSUpdater)**
  - `GET /firmware_ota_update` release check (per-device channels, incremental/full selection) and `GET /ota/payload/{id}` ranged payload streaming for `update_engine`
  - Upload an A/B OTA zip once; payload offset/size/properties are derived from the package
- **Admin HTTP API** (Bearer `META_ADMIN_TOKEN`)
  - Create/list users, create/list apps, multipart APK binary upload, grant/revoke entitlements, multipart OTA release upload, feature flags, list unknown GraphQL operations
- **Telemetry sinks** (`/logging_client_events`, Parfait upload paths, package part ingest)
- **Operations**: JSON logs (`slog`), request IDs, timeouts, panic recovery, Prometheus-style `/metrics`, `/healthz`, `/readyz`, graceful shutdown
- **Deployment**: Dockerfile (distroless, non-root), docker-compose with PostgreSQL 17, `.env.example`

## Quick start

```bash
cp .env.example .env
# edit .env: set META_ADMIN_TOKEN, META_PUBLIC_BASE_URL, etc.
docker compose --env-file .env up --build -d
curl http://localhost:8080/healthz
```

Build/run directly (Go 1.27+):

```bash
go build ./cmd/meta-server
./meta-server   # reads env vars; requires a reachable PostgreSQL
```

`GET /pki/root.pem` exposes the automatically generated private root CA. The root/intermediate private keys are stored in `META_PKI_DIR` (mode 0600, directory 0700) — keep that directory encrypted and backed up.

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

# Watch which GraphQL operations the headset calls that are not implemented yet
curl -sS https://api.example.com/admin/v1/unknown-operations \
  -H "Authorization: Bearer $META_ADMIN_TOKEN"
```

## Repository layout

```
cmd/meta-server/          entrypoint, graceful shutdown
internal/config/          env configuration
internal/database/        pgx pool + embedded SQL migrations
internal/store/           PostgreSQL data access (users, sessions, devices, certs, apps, binaries, entitlements, backups, OTA, telemetry)
internal/auth/            Argon2id password hashing, opaque session tokens
internal/pki/             private root/intermediate CA, device cert issuance, CRL, challenge signature verification
internal/blob/            content-addressed blob store
internal/ota/             OSUpdater release-check protocol: fields parser, OTA package inspection, release selection
internal/graphapi/        persisted-query registry (98 ops), request parsing, handlers
internal/httpapi/         HTTP server, middleware, DeviceAuth endpoints, admin/public APIs, metrics
docs/PROTOCOL.md          reverse-engineered protocol notes
docs/ROADMAP.md           completion checklist
```

## Development

```bash
go vet ./...
go test ./...
```

## Protocol extraction provenance

All protocol details in this repository were derived offline from APKs already on the device under `../extracted` and `../reverse` (JADX decompilation of `AppSafety`, `DeviceAuthServer`, `Horizon`, `OCMS`, `IdentityManagement`, `RLTrustService`). Persisted-query doc ids come verbatim from each APK's `assets/*_client_persist_ids.json`.
