# Completion Roadmap

Status legend: `[x]` done, `[~]` partial/stub, `[ ]` todo.

## Checkpoint 1 — Server foundation
- [x] Go module, config, structured logging, graceful shutdown
- [x] PostgreSQL schema + embedded migrations
- [x] Argon2id accounts, opaque user/device sessions
- [x] Private root + intermediate CA, device cert issuance (CSR or RSA-3072), CRL
- [x] Content-addressed blob store with safe path resolution
- [x] 98-operation persisted-query registry extracted from APK assets
- [x] GraphQL request parser (AppSafety JSON, persisted form/JSON, headers, GET)
- [x] Core identity/store/consent handlers + unknown/unimplemented op telemetry
- [x] DeviceAuth `/ota_request`, `/login_request`, `/register`, `/login`, `/ping`
- [x] Admin API (users, apps, binaries, entitlements, OTA release upload, flags, unknown ops)
- [x] Binary/asset/backup download endpoints with Range support
- [x] `/healthz`, `/readyz`, `/metrics`, unit tests, Docker/compose

## Checkpoint 2 — Full protocol fidelity
- [ ] Exact response-shape verification for all 98 GraphQL operations against decompiled Java and live captures
- [ ] Implement every OCMS operation (store catalog pagination, app metadata, assets, IAP, cloud backups upload/download, managed apps/config)
- [ ] Implement every IdentityManagement / Horizon operation (profile sync, capabilities, MVAN, age gate, integrity gates)
- [ ] Implement RLTrust consent flows (prompts, handlers, events, decisions)
- [ ] AppSafety PHA verdict / post-install / periodic scan / uninstall handlers + package-part ingest protocol
- [ ] DeviceAuth remote provisioning (`/remote_provisioning_registration_request`, `/remote_provisioning_register`) including DRK/DI3 challenge package formats
- [ ] Device Auth token extension + `/ping` validation semantics
- [ ] Public account-manager (Android `AccountManager`) compatibility layer for `auth.meta.com` / OAuth login flow
- [ ] `UserServer2` profile/avatar sync handlers
- [ ] Cloud backup upload endpoint (currently metadata/list/fetch/delete only; upload path needs capture)
- [ ] OTA delivery: `update_engine`/Omaha XML + payload/properties serving endpoint (pending OSUpdater protocol completion)
- [ ] Cloud profiles / sync, push notifications / MQTT stubs where required to prevent crashes
- [ ] Friends/presence/social platform handlers (for private network)
- [ ] Store/PackageInstaller signature expectations analysis + integration with private-signed system key set

## Checkpoint 3 — OTA build pipeline
- [ ] Linux build script: full OTA → `payload_dumper` → ext4 unpack → patch URLs/CA roots → unified signing key re-sign all system apps → rebuild `vbmeta_system` → `ota_from_target_files` package
- [ ] `otacerts.zip` private OTA key support
- [ ] OTA self-hosting endpoint + client patching validation on sacrificial unit

## Checkpoint 4 — Production hardening
- [ ] Integration tests against PostgreSQL (testcontainers or CI service)
- [ ] Rate limiting, request size quotas per route, structured audit coverage
- [ ] S3/object-storage backend option for large binaries
- [ ] Encrypted PKI-at-rest / external KMS option
- [ ] Backup/restore docs, systemd unit, Caddyfile/nginx samples, CI workflow
- [ ] Metrics dashboards / alerts

## Explicit non-goals / safety boundaries
- Never touch controller pairing certs/NVRAM or instruct users to re-pair/reset controllers
- Never include `abl`, `xbl`, `modem`, `persist`, `secdata`, `connsec`, `keystore`, `storsec` in OTA payloads
- No DRM/license bypass for third-party paid content; private catalog is for homebrew/open-source/user-owned content
