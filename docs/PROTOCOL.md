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
98 unique operations across 8 persisted-query files (no doc id collisions). See `internal/graphapi/registry_gen.go`.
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
