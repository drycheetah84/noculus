# Reverse-Engineered Protocol Notes

Derived from static analysis (JADX + DEX string extraction) of:
`AppSafety`, `DeviceAuthServer`, `Horizon`, `OCMS`, `IdentityManagement`, `RLTrustService`, plus string scans of `OSUpdater`, `NuxOta`, `Q4BService`, and `UserServer2`.

## GraphQL transport

Two client shapes are observed:

1. **AppSafety `com.oculus.graphapi.GraphQLQuery`** (host `graph.facebook-hardware.com`, path `/graphql`)
   - POST JSON body: `{ "doc_id": "<query id>", "variables": "<JSON-encoded string>", "access_token": "<token>" }` (or `doc` when not using persisted ids)
   - GET variant: query params `doc_id`, `variables`, `access_token`
   - Uses `FbCertificatePinnerFactory.create(Build.TIME)` for TLS pinning → pinning/trust must be handled at OTA build time (new host + CA trust).
2. **Horizon/OCMS/Identity/RLTrust persisted queries** (hosts `graph.oculus.com`, `graph-fallback.oculus.com`, `meta.graph.meta.com`, `graph.facebook.com`, `realitylabs-graph.oculus.com`)
   - Path `/graphql`
   - Fields observed in client code: `client_doc_id`, `variables`, `X-FB-Friendly-Name`, `fb_api_req_friendly_name`, `doc_id`
   - Operation maps shipped in APK assets: `assets/<build-config>_client_persist_ids.json`, e.g. `oculus-android-oculus-schema_client_persist_ids.json`.
   - Each entry: `{operation_name, operation_name_hash, operation_text_hash, client_doc_id, schema}` where `client_doc_id = operation_name_hash + operation_text_hash` (decimal string concatenation).
   - `GraphQLQueryConstants` documents GraphQL query snippets: `ITEM_CORE_ATTRIBUTES` with fields like `id, display_name, category, latest_supported_binary {id, package_name, version, version_code, uri, size, obb_binary}`, `cover_square_image`, `cover_landscape_image`, `is_viewer_entitled`, `entitlement {id, last_used, signed_token(machine_id: $machine_id)}`.

### Extracted operation catalogue
524 operations of the native apps, with the response shape their readers expect: `internal/graphapi/catalog.json`. The first 98 are also listed in `registry_gen.go`.
Examples:
- Horizon/Identity: `UserAccountQuery`, `CapabilitiesQuery`, `IsSalsaQuery`, `FetchHorizonProfileIdentitySyncedQuery`, MVAN/age-gate operations
- OCMS: `ActiveEntitlements`, `ExpiredEntitlements`, `AppStoreItems`, `AppsForPackageNames`, `AppBinaryCombinedQuery`, `AssetFilesListQuery`, `AssetListAndBinaryIdQuery`, `GetUserCloudBackups`, `FetchUserCloudBackup`, `DeleteUserCloudBackup`, `RestoreCloudBackupToDevice`, `DeviceManifest`, `SyncDeviceManifest`, `ReleaseChannelsQuery`, `GetQ4bConsentedApps`
- RLTrust: `ConsentPlatform*`, `CheckBlockingConsentFlowsQuery`, `UpdatedConsentDecisionsQuery`
- Facebook schema / Samsung managed (OCMS): `CompanyApps`, `GetAppInstallStatus`, `ItapDeviceConfigQuery`, `OculusACSConfigQuery`, `OculusWpsAnonymous*`
- Hardware schema (OCMS): `DefaultAppsConfig`, `GetDefaultAppsConfig`, `ManagedApps`, `UpdateApplicationInstallState`

### Known response shapes (from decompiled callers)
`ActiveEntitlements`:
```json
{
  "entitlements": {
    "active_android_entitlements": {
      "edges": [
        { "node": { "item": { "id": "...", "display_name": "...", "package_name": "...", "latest_supported_binary": { "...": "..." } }, "granted_at": 0, "last_used": 0, "active": true } }
      ],
      "page_info": { "end_cursor": "", "has_next_page": false }
    }
  }
}
```
Variables observed from `ActiveEntitlementsFetcher`: `machine_id` (`ServiceContract.EXTRA_MACHINE_ID`), `imageScale`, `skipFetchingRequiredUpdates`, `cursorID`, `count`, `allFields`, `onlyDefaultApps`, `excludePackages`, `fetchAchievementBasedTrialInfo`.

Response parsing behavior in stock clients:
- Missing `data` and non-empty `errors` → exception; GraphQL `errors[].extensions.severity == "CRITICAL"` triggers critical failure.
- Some `extensions`/`error` shapes are also parsed from top-level `error` JSON objects.

## GraphQL inline fragments and `__typename` hashes (OCMS/Q4B)

OCMS validates inline fragments by hashing the `__typename` string with Java's `String.hashCode()` and comparing to a compiled constant (`AnonymousClass000.A09`). Responses MUST carry the exact `__typename` for those objects or the client treats the inline data as absent:

| `__typename` | Java hashCode | Where required |
|---|---|---|
| `HWMOculusDevice` | `-1554565315` | `itap_company.itap_device` (ItapDeviceConfigQuery), `me.hwm_device` (GetDefaultAppsConfig), `itap_device` (GetAppInstallStatus) |
| `HWMRemoteApp` | `25904253` | `itap_company.managed_apps.edges[].node` (CompanyApps), ManagedApps nodes |

Verified Q4B response shapes:

- `ManagedApps` (`xhw_q4b_get_managed_apps`): `{ apps: { nodes: [node] }, available_apps: { nodes: [node] } }`. Node: `id, name, package_name, origin, is_optional, show_user_consent, force_retry, update_action, interaction_modes, images { cover_square_image, medium_landscape_image, thumbnail, icon_image, cover_landscape_image, ... }, main_binary { id, package_name, version_name, version_code, last_updated, download_uri, checksum, total_download_size, headers [{ key, value }], assets_path_by_filename }, expansion_files { nodes [{ id, assets_path_by_filename, download_uri, checksum, headers, total_download_size }] }`.
- `ManagedAppImages` (same root): `apps.nodes[].images` (cover_landscape_image, cover_square_image, icon_image, etc.).
- `ItapDeviceConfigQuery` (var `device_serial`): `itap_company.itap_device.__typename="HWMOculusDevice" -> management_info.device_config.id`.
- `GetDefaultAppsConfig`: `me.hwm_device.__typename="HWMOculusDevice" -> management_info.device_config.default_apps_config[]` with `{ id, is_shown }`.
- `GetAppInstallStatus` (var `serial`): `itap_company.itap_device.__typename="HWMOculusDevice" -> installed_apps[]` with `id, app { package_name, name }, installed_version, status, error_description`.
- `CompanyApps`: `itap_company.managed_apps.edges[].node` with `__typename="HWMRemoteApp", package_name, id, application_binary { __typename="XHWHWMManagedStoreApp", id }`.
- `AssignOptionalApp`: input `{ managed_app_ids: [id] }`; response `xhw_q4b_assign_managed_app.available_apps.nodes[]`.
- `CreateItapApp` / `UpdateItapApp`: input `{ remote_app_id, app_name, app_package_name, app_version_code, download_uri, resource_id, ... }`; response `create_library_app.remote_app.application_binary` / `update_library_app.remote_app.application_binary`.

## AppSafety GraphQL operations (`GraphQLQueryAppSafetyClient`)

AppSafety sends JSON to `graph.oculus.com/graphql` (`GraphQLQuery` class; GET for reads, POST for mutations):
`{"doc_id":"...","variables":"<json string>","access_token":"..."}`. The variables object is serialised as a JSON *string* by Gson. Doc IDs are hard-coded:

| Operation | doc_id | Variables | Response root |
|---|---|---|---|
| `PackageQuery` | `24767173032940064` | `packages: string[]` | `xoc_apps_for_package_names: [Application]`, `viewer` |
| `AppsQuery` | `24994116416935932` | `package_integrity_query: string` (JSON array of `{package_name, package_hash}`) | `xoc_apps_integrity_info_for_package_names: [AppIntegrityInfo]`, `viewer` |
| `ServerAttestationChallenge` | `7677950845590217` | `package_name, trace_id` | `me.hwm_device.device_attestation_challenge_nonce` |
| `getAttestationToken` | `7295135397248539` | `json, trace_id` | `me.hwm_device.device_attestation_jwt` |
| `GetKeyboxPayload` (friendly name `ServerAttestationChallenge`) | `4876850989050295` | `provision_payload_request_jwt` | `me.hwm_device.remote_kb_provision_payload` |
| `GetRemovals` | `4779559412109511` | — | `me.hwm_device.remote_removals[]` |
| `UpdateOnAppUninstalled` | `25113412448305222` | `payload_json` | `xhw_on_app_uninstalled_mutation: bool` |
| `PhaPeriodicScanToken` | `24317976577835823` | `json` | `xhw_pha_periodic_scan: string` (JSON map hash→`{pha_category, pha_verdict, should_upload}`) |
| `UpdateOnPhaPostInstall` | `9137815109679631` | `post_install_request_payload_json` | `xhw_device_app_pha_post_install_mutation: string` (JSON `{is_success}`) |
| `PHAVerdictToken` | `7228901730564765` | `json` | `xhw_device_app_pha_verdict_token_mutation: string` (JSON `{pha_category, pha_verdict, should_upload, verification_nonce}`; verdicts `NOT_CHECKED`/`NOT_PHA`/`PHA`) |
| `MatchAppRemovalMetadata` | `4690783344322401` | `input.spec_id`, `input.app_metadata` | `remote_removal_app_metadata_update.match_result_code` (`0` matched, `1` not matched, `-1` disabled, `-2` failed) |
| `UpdateRemovalStatus` | `6627742153935097` | `input.spec_id`, `input.removal_status_code` | ignored |
| `SafetySignal` | `4518497121595512` | `version` | `me.hwm_device.safety_signal_config: string` (JSON, parsed with lower_case_with_underscores into `signals_settings`) |

AppSafety Gson models (response fields):
- `Application`: `android_binaries { nodes [{ id, signer_certificate_fingerprints[] }] }`, `is_approved`, `is_published`, `is_viewer_entitled`, `latest_binary { signer_certificate_fingerprints[] }`, `organization { id, is_viewer_member }`, `package_name`, `viewer_release_channel { channel_name }`.
- `viewer`: `is_fb_employee`, `is_oculus_developer`, `user.test_user_organization.edges[].node.id`.
- `AppIntegrityInfo`: `application`, `closest_authentic_app_display_name`, `closest_authentic_app_fbid`, `closest_authentic_app_is_viewer_entitled`, `closest_authentic_package_name`, `is_app_allowed_by_devs`, `package_name`, `should_upload_package_manifest`.
- Remote removal spec: `{ id, type: "ANDROID_PACKAGE", package_name }` (any other attribute makes the stock parser drop the spec).

**Attestation limitation:** `PlatformAttestation.isValidAttestationJWTToken` verifies `device_attestation_jwt` with `SHA256withRSA/PSS` (salt 222) against a hard-coded `FRL_ATTESTATION_SERVER_PUB_KEY`. A private backend cannot mint tokens accepted by the stock key; the server returns a structurally valid JWT and the client degrades to PHA `NOT_CHECKED` (non-blocking). For full PHA verdicts, the OTA build must replace that key constant (or the verification) with the private attestation key. The server currently returns no verdict-token signing either (verdict token is plain JSON consumed after attestation).

## DeviceAuthServer protocol (`DeviceAuthServer_DeviceAuthServer.apk`)

Endpoint host: `graph.facebook-hardware.com` (or `graph.<server>.<...>.facebook-hardware.com` in sandbox). All POST are JSON (Gson + Volley `JsonObjectRequest`), 30s timeout, 5 retries.

| Path | Request fields | Response fields |
|---|---|---|
| `/ota_request` | `access_token`, `device_access_token`, `target_device_serial`, `ota_protocol_version:1` | `challenge`, `signature_algorithm` |
| `/login_request` | `access_token`, `device_certificate` (PEM), `supported_algorithms: [sha256WithRSAEncryption, sha384WithRSAEncryption, sha512WithRSAEncryption]`, `auth_protocol_version:1` | `challenge`, `signature_algorithm` |
| `/register` | `access_token`, `auth_protocol_version:1`, `device_certificates: [PEM, ...]` (up to 2: INSECURE + SECURE certs) | `{ "success": true }` |
| `/login` | `access_token`, `device_certificate`, `challenge`, `signed_challenge` (base64 signature of challenge bytes), `soc_serial`, `existing_device_ent_id` (`"0"` if none), `auth_protocol_version:1` | `access_token`, `device_ent_id`, `session_ttl` (int seconds) |
| `/remote_provisioning_registration_request` | `access_token`, `registration_challenge_request_pkg` | `registration_challenge_pkg` |
| `/remote_provisioning_register` | `access_token`, `registration_pkg`, `drk_cert` / `user_access_token` (variant) | `device_identity_cert_pkg` |
| `/ping?access_token=...` (GET) | — | device access token validity extend ping |
| `/check_approved_machine`, `/auth/login`, `/{user_id}/twofacsms` (Facebook login REST) | `access_token`, `u`, `m`, `method`, `fb_api_req_friendly_name`, ... | Login responses |

Challenge format: DeviceAuth's `getDomainFromChallenge` base64-decodes `challenge` and looks for `use_domain` JSON field; if true it signs with domain `DEVICE_AUTH`. Server returns `signature_algorithm` among `*WithRSAEncryption`, mapped to `SHA256withRSA` etc for signing.

Cert chain validation in DeviceAuthServer uses pinned roots for:
- `DEV_DRK` → FRL Development root (RSA or ECC)
- `PROD_DRK` / `REMOTE_PROVISIONED_PROD_DEVICE_IDENTITY` → DRK Secure root (RSA or ECC 2025)
- `CLASSIC_DEVICE_IDENTITY` → per-device classic roots (Hollywood, Seacliff secure/insecure; Eureka uses DRK/Stinson path)

For the private network, these trust anchors are replaced by the private root CA at OTA build time, and `/register` + `/login_request` + `/login` above issue/accept private-CA device identity certificates.

## Remote provisioning (DRK / DI3) — implemented

From `DeviceAuth.drkRegisterChallengeRequest`, `DeviceCert.createRegistrationChallengeRequestPackage`, `DeviceCert.createRegistrationPackage`, `DeviceCert.validateJWTAndExtractClaims`, `DeviceCert.installAllCertificates`:

1. `POST /remote_provisioning_registration_request`
   - Request: `{access_token, registration_challenge_request_pkg}`
   - `registration_challenge_request_pkg` = JWT with header `{typ:"JWT",alg:"none"}` and claims `{serial, product, registration_nonce}` (URL-safe base64 with padding, empty signature).
   - Response: `{registration_challenge_pkg}` = server-signed RS256 JWT (issuer `FRL_EUREKA_SERVER_KEY`) with claims `{serial, product, registration_nonce, registration_challenge, di3_preferred}`. The device verifies it with the pinned public key for the issuer (`DeviceCertServerConstants.FRL_EUREKA_SERVER_KEY`) and checks `serial`; `registration_nonce` must be the device nonce it generated via `IDeviceCert.createNonce(REGISTRATION, 3600, true, 32)`.
2. `POST /remote_provisioning_register`
   - Request: `{access_token, registration_pkg, drk_cert | user_access_token}` or DI3 without those fields.
   - `registration_pkg` = JWT with claims `{serial, product, challenge, challenge_sig, sig_algorithm, device_identity_pubkey, soc_serial?, pairing_identity_pubkey?}`, plus either `iss:"DRK"` (signed with the device DRK, alg RS256 in header, signature over `header.payload`) or DI3 evidence `bcc_chain`, `cbor_receipt`, `cbor_receipt_sig` (alg `none`). An unlocked headset sends neither: `createRegistrationPackage` skips the DRK and DI3 unless the secure state is `SECURE`, seen on a real Quest 3. The server accepts that.
   - `challenge_sig` is base64 (std, no wrap) over the UTF-8 `challenge` string, signed with the identity key: RSA PKCS#1 v1.5 or ECDSA ASN.1 with SHA-256 (`getSigningAlgorithm()` returns `SHA256withECDSA` on ECC devices).
   - `drk_cert` is URL-safe base64 of the DRK X.509 DER certificate (Java `Base64.encodeToString(encoded, 8)`), not PEM.
   - Response: `{device_identity_cert_pkg}` = server-signed RS256 JWT with claims `{serial, device_identity_cert, pairing_identity_cert?}`; this server never sends the pairing certificate, and only answers a signed-in user who owns the serial number (or claims it first). `installAllCertificates` validates the server signature, checks `serial`, parses the certificate(s) and requires the public key to equal the device's existing keystore key.
3. Private trust anchor requirement: a private server cannot sign with Meta's FRL keys. The OTA build must replace the `FRL_EUREKA_SERVER_KEY` public key constant in `DeviceCertServerConstants` with the key served at `GET /pki/server-signing.pub.pem`. No private key material ever leaves `META_PKI_DIR`. DI3/DICE chains are rooted in vendor provisioning roots not controlled by a private server, so DI3 evidence is checked for presence/shape only (server logs it and issues the cert).

## Other endpoints observed in strings

- AppSafety: `https://rupload.facebook.com/oculus_package_parts` (package-part upload), GraphQL host `graph.facebook-hardware.com`, `https://graph.facebook-hardware.com`, safety signal sync.
- AppSafety GraphQL path prefixes: `GRAPH_QL_REQUEST_PHA_VERDICT_PAYLOAD_VERSION`, `...PHA_POST_INSTALL...`, `...PHA_PERIODIC_SCAN...`, `...ON_APP_UNINSTALLED...` (Package Integrity / PHA verdict queries).
- OTA/OSUpdater: `GRAPHQL_POST_OTA_RELEASE_ALL_FORMAT`, `GRAPHQL_POST_OTA_RELEASE_ONDEMAND_FORMAT`, `/ota_package`, `/force_localota_package`, `/firmware_ota_update`, `https://graph.oculus.com/graphql/`, `https://graph-fallback.oculus.com/`, `https://graph.facebook.com/graphql/`.
- NuxOta: `https://graph.oculus.com/pacific_day_zero_update_complete`.
- Telemetry: `https://b-www.facebook.com/mobile/parfait_telemetry_report`, `.../parfait_trace_upload`.
- Auth: `/auth/login`, `/login_request`, `/oauth2/v4/token`, `/device_scoped_user_access_token`, `/accounts_logout`, `/user_heartbeat`, `/presence`.
- CDN: `https://securecdn.oculus.com/binaries/download/?id=...&hash=...`.

## Client certificate pinning notes

- Standard OkHttp pin string `sha256/...` not found in scanned JARs/APKs/native libs.
- `CertificatePinner` classes and native `verify_pin` symbols exist across many apps (Horizon, OCMS, AppSafety, DeviceAuthServer, etc.).
- Implementation strategy: patch base URLs in an OTA to a domain with a valid public CA certificate (Let's Encrypt); OkHttp `CertificatePinner` is host-specific so a new hostname with no configured pins is normally unpinned. Custom native pin checks must be verified/patched per build. The stock DeviceAuthServer/AppSafety pinning factories (`FbCertificatePinnerFactory.create(Build.TIME)`) require URL/CA/pin analysis during OTA build; device trust anchors can be replaced with the private root CA.

## Horizon account login (`Horizon.apk`, firmware 53145330037100520) — implemented

Read from `com.oculus.horizon.api.ApiServiceInterface`, `com.oculus.auth.api.AuthMethods`,
`com.oculus.auth.control.net.{OcMethods,MtMethods}` and `com.oculus.horizon.platform.PresenceManager`
(Retrofit 1 + Gson). `Authorization` is `OAuth <token>`; the logged-out token is `OC|<app id>|<login token>`
(optionally `OC|<app id>|<login token>|{"device_access_token":"..."}`).

| Call | Request | Response |
|---|---|---|
| `POST /login` | JSON `{email, password, fb_access_token}` | `LoginResponse {access_token, uid}` |
| `POST /logout` | JSON `{device_id}` | `{success: bool}` |
| `POST /authenticate_application` | form `app_id, package_name, push_token, app_signer, app_installer, app_version, device_scoped` | `LoginResponse` |
| `POST /device_scoped_user_access_token` | form `device_access_token, device_serial` | `LoginResponse` |
| `POST /accounts_logout` | — | `{success: "true"}` (String) |
| `POST /user_heartbeat?current_status=ONLINE` | form `app_id_override, launch_type, push_token, ...` | `{seconds_until_next_call_due: long, users_to_ping: []}` |

`POST /login` is shared with DeviceAuthServer's certificate login (different stock host); the server
dispatches on the presence of `device_certificate`/`signed_challenge`.

Hard-coded GraphQL doc ids (`POST /graphql?doc_id=<id>`, form field `variables`):

| doc_id | Purpose | Variables | Response (`data.`) |
|---|---|---|---|
| `5475470739195385` | ping session | `data{is_primary_user, version_name, device_serial}` | `xoc_ping_session{was_session_terminated}` |
| `7425457234211071` | uplevel profile token | — | `xoc_uplevel_profile_token_to_frl_token{frl_account_id, frl_token, frl_user_id}` |
| `5770661926333638` | get app id | — | `viewer{app_id}` |
| `6404102409618114` | profile access token | `data{profile_id, app_id}` | `xfr_create_profile_token{profile_tokens:[{access_token}]}` (exactly one) |
| `8761145840604822` | set device owner | `input{}` | ignored by the client |

Tokens minted by these calls are ordinary opaque user sessions (`omu_…`). A device token can read as
its owner but cannot be exchanged for a user token.

## React Native apps — implemented

The bundles of AvatarEditor, FirstTimeNux, HzOSGallery, Integrity, Store are Hermes bytecode with compiled Relay documents. `tools/firmware/relay_extract.py` and `relay_compile.py` turn them into `internal/graphapi/relay.json.gz` (513 operations).

- Request: `POST /graphql`, form fields `doc_id`, `variables`, `access_token`. Reply: `{"data": ..., "extensions": {"is_final": true}}`.
- Relay needs `__typename` on every object behind an abstract type, and `__isX` markers for interfaces.
- The Store draws a tile or shelf only if its `rendering_strategy` has a `__typename` it knows, such as `XOCExploreModularStoryRenderingStrategy`.
- `offer:<app>`, `section:<name>`, `shelf:<kind>:<query>`, `wish:<app>`, `review:<app>:<user>` and `order:<app>` are ids made up by this server and accepted by `node`.

## First sign-in of a headset — implemented

| Call | Purpose |
|---|---|
| `POST /device/login` | returns `user_code`, `device_code`, `verification_uri` |
| `POST /device/login_status` | polled with `device_code` until the user approved |
| `oculus_device_fetch_login_nonce_detail`, `hw_device_accept_login_nonce`, `hw_device_verify_login_nonce` | sign-in with a scanned code; the token is given out once, to the headset that scanned it, after the phone confirmed the number |

## System app updates — implemented

`GET /firmware_ota_update?fields=update_interval,app_update.os_build_number(..){..}` lists plain APKs. The updater compares `version_code` with the installed package and also installs packages that are missing. `train_id` and `train_version` are read as numbers. A paired accessory uses the `ota` edge with `paired_headset_*` arguments and its own `device_type`; upload its package with that device type.
