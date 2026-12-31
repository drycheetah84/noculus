# OSUpdater OTA protocol — research notes (WIP for Checkpoint 4)

Source: JADX decompilation of `OSUpdater_OSUpdater.apk` (not committed to this repo) under
`com.oculus.updater.*`.

## Release check endpoint

`com.oculus.updater.net.provider.ApiDispatcher.Methods` (Retrofit GET):

```
GET /firmware_ota_update
  fields=<GraphQL-style field selection>
  access_token=<app access token; default "OC|3733290306686872|" if none supplied>
  device_type=ota.<device type with '-'/'_' replaced by '.'>   e.g. ota.eureka
  device_serial=<Build.getSerial()>
  request_id=<optional>
  device_managed_mode=<int>
  version=<long, current OS version>
  full_update_only=<bool>
  Header: device-access-token: <device access token>
```

Two response models (Gson `@SerializedName`, plain JSON body — NOT wrapped in a GraphQL `data` envelope):

- `OSReleasesResponse`: `{ "update_interval": Long, "ota": [OSReleaseInfo...] }`
- `TrainReleasesResponse`: `{ "update_interval": Long, "app_update": [TrainReleasesInfo...] }`

### `fields` value

```
update_interval,ota.<device_type>.version(<current>)[.requested_version(<v>)][.delay_in_days(<n>)]
  .sdk_version(<sdk>).security_patch_time(<ro.build.version.security_patch>).show_all_paths(<bool>)
  {download_uri,target_version,base_version,extra_install_options,file_checksum,release_channel_id,
   release_channel_name,creation_time,release_tag,formatted_build_number,build_number_display_name,
   controller_fw_version,semantic_version}
```

Train check variants (`OSUpdateProvider.GRAPHQL_POST_OTA_RELEASE_*`):

```
update_interval,app_update.os_build_number(<build>){application_id,application_name,release_channel_id,
  release_channel_name,download_uri,file_size,version_code,version_name,package_name,train_id,
  train_version,reboot_required}

update_interval,app_update.os_build_number(<build>).app_version(<version>){...same fields...}
```

Accessory check (`GRAPHQL_RELEASES_ACCESSORY_FORMAT`, starlet only):
`ota.paired_headset_version(..).paired_headset_model(..).paired_headset_flavor(..).paired_headset_serial(..).paired_headset_challenge(..){...}`

## `OSReleaseInfo` JSON fields

`download_uri`, `target_version`, `base_version`, `extra_install_options`, `file_checksum`,
`release_channel_id`, `release_channel_name`, `creation_time`, `release_tag`,
`formatted_build_number`, `release_cms_id`, `release_notes_cms`, `build_number_display_name`,
`controller_fw_version` (map), `semantic_version`.

`extra_install_options` is `vros.os.update.UpdateInstallOptions` (framework class, not in the
decompiled sources; accessors used: `getOffset()`, `getSize()`, `getHeaders()` (`String[]`),
`getType()`). Constructor order in `OSUpdateManager`: `(offset, size, headers, type)`; JSON field
names are expected to be `offset`, `size`, `headers`, `type` (verify against framework stubs).

`TrainReleasesInfo` JSON fields: `application_id`, `application_name`, `download_uri`,
`file_size`, `version_code`, `version_name`, `package_name`, `train_id`, `train_version`,
`reboot_required`, `release_channel_id`, `release_channel_name`.

## How a release is applied

`OSUpdateManager` passes `download_uri` + `extra_install_options.offset/size/headers` to
UpdateEngine (`mUpdateMonitor.A06(uri, offset, size, headers)`), appending
`TRAFFIC_TRACE_ID=oculus_ota:<uuid>`. Incremental updates must have
`base_version == current version`, otherwise `SOFT_ERROR_INCREMENTAL_UPDATE_MISMATCH`.
Payload download endpoint is therefore a plain ranged HTTP URL (Range requests required);
`download_uri` can point at our server (`/ota/payload/<id>`).

## Separate GraphQL endpoint

`OSUpdateGraphQLModule` (checkpoint events: `OTAClientEventCheckpointMutation`, doc id in
`OSUpdater` persisted-query assets, not yet extracted) posts to
`https://graph.facebook.com/graphql/` with timeout 5000 ms, 6 retries every 4000 ms.
Also `https://graph.oculus.com/graphql/` and `https://graph-fallback.oculus.com/` appear in
strings; `NuxOta` calls `https://graph.oculus.com/pacific_day_zero_update_complete`.

Check persisted-query map assets in `OSUpdater` APK for `client_doc_id`s before implementing
GraphQL handlers for OTA.

## Server implementation status

Implemented in `internal/ota` (pure protocol logic) and `internal/httpapi/ota.go`:

- `GET /firmware_ota_update` — parses `fields`, resolves the device from the `device-access-token`
  header (`META_OTA_REQUIRE_DEVICE_TOKEN`, default on: without one the answer is an empty list, because setup stops at an error), picks the device's release channel
  (`devices.ota_channel`, default `stable`) and returns `{update_interval, ota:[...]}`.
  Train checks list the apps with `system_update` in their metadata.
- Selection: same device type; strictly newer `target_version` (or exactly `requested_version`);
  an incremental only when `base_version == version` and `full_update_only` is unset;
  `delay_in_days` hides younger releases; highest target wins, incremental before full;
  `show_all_paths(true)` returns every candidate.
- `GET|HEAD /ota/payload/{id}` — ranged download of the stored package. `download_uri` points
  here; `extra_install_options.offset/size` address `payload.bin` inside the (stored, uncompressed)
  zip entry and `headers` are the lines of `payload_properties.txt`.
- `POST /admin/v1/ota/releases` — streamed multipart upload of an A/B OTA zip (or bare
  `payload.bin` + `properties`). Device type and target/base versions default to
  `META-INF/com/android/metadata` (`pre-device`, `post-build-incremental`,
  `pre-build-incremental`).

### Verified against firmware build 53145330037100520 (Quest 3 full OTA)

Checked against `OSUpdater.apk` (dex + Gson/Retrofit annotations) and `hzos-framework.jar`
extracted from the `system_ext` image of the full OTA:

| Item | Finding | Server behaviour |
|---|---|---|
| `fields` | `update_interval,ota.sdk_version(%d).security_patch_time(%s).show_all_paths(%b)[.requested_version(%d)][.delay_in_days(%d)]{...}` — **no device type and no `version()`** in the selector | device type from `device_type` (`ota.eureka`), current version from `version`; the older inlined form is still parsed |
| Query params | Retrofit: `fields, access_token, device_type, device_serial, request_id, device_managed_mode, version, full_update_only` + header `device-access-token` | as implemented |
| `update_interval` | `Long`, **minutes**; ignored and reported (`server_check_interval_outside_range`) unless `0 < v <= 4320` (3 days); unboxed without a null check | `META_OTA_UPDATE_INTERVAL_MINUTES` (default 1440), clamped to 1..4320, always present |
| `target_version`, `base_version` | Java `long` | decimal strings (Gson parses quoted longs; values exceed 2^53) |
| `creation_time` | `String`, parsed with `yyyy-MM-dd'T'HH:mm:ssZ` on device-owner (managed) headsets | `2026-12-09T00:02:11+0000` form |
| `release_cms_id` | `Long`, unboxed without a null check although not in the requested selection | always sent (`0`) |
| `build_number_display_name` / `release_notes_cms` | map to `releaseName` / `releaseNotes` | sent |
| `file_checksum` | only stored in `OTAPackageInfo` and passed along in a bundle; OSUpdater does not verify it (update_engine verifies `FILE_HASH`/`METADATA_HASH` from `headers`) | hex SHA-256 of the stored file |
| `extra_install_options` | `vros.os.update.UpdateInstallOptions { long offset; long size; String[] headers; String type; }` | `type` is a **string**, omitted unless `install_type` is set on the release |
| Package metadata | `pre-device=eureka`, `post-build-incremental=53145330037100520`, no `pre-build-incremental` (full) | upload defaults confirmed; computed payload offset 5765 equals the package's own `ota-streaming-property-files` entry |
| `OTAClientEventCheckpoint` | `client_doc_id` `5188153195714931914814705011` (facebook schema); variables `input{device_serial,event,session_id,build_product,build_type,base_number,release_number,manage_mode,is_lockscreen_pin_set,boot_slot,release_channel_name,update_result_on_reboot,device_auth_token}`; requires `data.xfb_ota_client_event_checkpoint.success == true` | implemented; events stored as telemetry without the token |

End-to-end check performed: the real 1.35 GB OTA zip was uploaded to a local server, the stock
client's request was replayed, and a `Range` download of `[offset, offset+size)` hashed to the
package's `FILE_HASH`.

### Still open

1. The accessory check is answered from releases uploaded for its `device_type`; no accessory
   package was available to try it with, and `paired_headset_challenge` is ignored.
2. Not yet exercised on a physical headset.
