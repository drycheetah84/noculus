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
