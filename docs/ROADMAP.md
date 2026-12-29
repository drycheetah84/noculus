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
- [x] 111/111 persisted operations have registered handlers (98 from persisted-query assets + 13 AppSafety hard-coded doc ids)
- [x] Q4B/ITAP managed store handlers (`ManagedApps`, `ManagedAppImages`, `CompanyApps`, `ItapDeviceConfigQuery`, `GetAppInstallStatus`, `GetDefaultAppsConfig`, `DefaultAppsConfig`, `AssignOptionalApp`, `CreateItapApp`, `UpdateItapApp`, ACS/WPS/battery ops) with inline-fragment `__typename` values
- [x] AppSafety PHA verdict / post-install / periodic scan / uninstall / remote-removal / safety-signal / attestation handlers + package-part ingest
- [~] Exact response-shape verification for every GraphQL operation against decompiled Java and live captures (root fields verified from callers for Q4B/AppSafety; granular fields for legacy oculus-schema store ops remain best-effort)
- [~] OCMS operation detail: store catalog pagination, IAP, cloud backup upload path still needs live capture
- [~] IdentityManagement / Horizon operations: profile/capabilities/MVAN/age-gate/integrity handlers present; exact field names need capture
- [~] RLTrust consent flows: permissive empty handlers present; events/decisions persistence pending
- [x] DeviceAuth remote provisioning (`/remote_provisioning_registration_request`, `/remote_provisioning_register`) including DRK/DI3 challenge package formats (server-side JWT flow; private OTA must pin `ServerPubPEM` as `FRL_EUREKA_SERVER_KEY` and DI3 evidence is accepted structurally)
- [~] Device Auth token extension + `/ping` validation semantics (ping responds ok; token extension/TTL refresh not yet enforced)
- [~] Account login compatibility layer (REST + auth doc ids done; see Checkpoint 4)
- [ ] `UserServer2` profile/avatar sync handlers
- [ ] Cloud backup upload endpoint (currently metadata/list/fetch/delete only; upload path needs capture)
- [x] OTA delivery: `/firmware_ota_update` release check + ranged payload serving (see Checkpoint 4)
- [ ] Cloud profiles / sync, push notifications / MQTT stubs where required to prevent crashes
- [ ] Friends/presence/social platform handlers (for private network)
- [ ] Store/PackageInstaller signature expectations analysis + integration with private-signed system key set

## Checkpoint 4 — OTA delivery endpoint
- [x] Reverse `OSUpdater` `/firmware_ota_update` protocol (research notes in `docs/RESEARCH_OTA.md`)
- [x] Implement `GET /firmware_ota_update` (fields parser, per-device release channel, incremental/full selection, `ota`/`app_update` JSON responses)
- [x] OTA payload download endpoint with Range support + `extra_install_options` (offset/size/headers derived from the uploaded A/B OTA zip)
- [x] Admin: streamed OTA upload, list/publish/unpublish/delete releases, channels, per-device channel assignment
- [x] Serve NuxOta `pacific_day_zero_update_complete` (200 OK)
- [x] Verified against `OSUpdater.apk` / `hzos-framework.jar` from firmware 53145330037100520 (`update_interval` minutes, `creation_time` format, `release_cms_id`, `UpdateInstallOptions.type` string, selector without device type/version) — table in `docs/RESEARCH_OTA.md`
- [x] `OTAClientEventCheckpoint` mutation (doc id `5188153195714931914814705011`)
- [x] Registry cross-check against firmware 53145330037100520: all 99 asset-derived doc ids unchanged
- [~] 9 further persisted operations found in `Store.apk` / `HorizonPlatformProviders.apk` (notification targets, quick promotions, app attestation) are registered by name only (`PendingOperations`); response shapes not yet reversed
- [ ] Train (`app_update`) releases and accessory (`paired_headset_*`) checks
- [ ] On-device validation of the OTA flow
- [x] Horizon account REST layer: `/login`, `/logout`, `/authenticate_application`, `/device_scoped_user_access_token`, `/accounts_logout`, `/user_heartbeat` + 5 hard-coded auth doc ids (see `docs/PROTOCOL.md`)
- [ ] Remaining account calls: PIN (`/verify_pin`, `/change_pin`), two-factor, linked accounts, legacy `q=` text queries; `/oauth2/v4/token` is Google account linking only and is out of scope
- [ ] Android `AccountManager`-side behaviour not yet validated on a headset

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
