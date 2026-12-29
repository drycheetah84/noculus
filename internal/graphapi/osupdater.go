package graphapi

import (
	"context"
	"encoding/json"
)

// OSUpdaterOperations come from OSUpdater.apk's
// assets/oculus-android-facebook-schema_client_persist_ids.json
// (build 53145330037100520). OSUpdateGraphQLModule posts them to
// https://graph.facebook.com/graphql/.
var OSUpdaterOperations = []OpMeta{
	{Name: "OTAClientEventCheckpoint", ClientDocID: "5188153195714931914814705011", Schema: "facebook", SourceApps: []string{"OSUpdater.OSUpdater"}},
}

// hOTAClientEventCheckpoint records an OS-update progress event.
//
// Variables: input{device_serial, event, session_id, build_product,
// build_type, base_number, release_number, manage_mode,
// is_lockscreen_pin_set, boot_slot, release_channel_name,
// update_result_on_reboot, device_auth_token}.
// The client requires data.xfb_ota_client_event_checkpoint.success == true,
// otherwise it retries (6 attempts, 4 s apart).
func hOTAClientEventCheckpoint(ctx context.Context, s *Service, req *Request) (any, error) {
	input, _ := req.Variables["input"].(map[string]any)
	if s.Store != nil {
		event := map[string]any{}
		for k, v := range input {
			if k == "device_auth_token" { // credential: never persisted
				continue
			}
			event[k] = v
		}
		if payload, err := json.Marshal(event); err == nil {
			if err := s.Store.InsertTelemetry(ctx, "osupdater", "ota_checkpoint:"+asString(input["event"]), payload); err != nil && s.Log != nil {
				s.Log.Warn("ota checkpoint not recorded", "err", err)
			}
		}
	}
	return map[string]any{"xfb_ota_client_event_checkpoint": map[string]any{"success": true}}, nil
}
