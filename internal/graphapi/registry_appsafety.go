package graphapi

// AppSafetyOperations are the hard-coded persisted-query document ids used by
// AppSafety's com.oculus.appsafety.common.GraphQLQueryAppSafetyClient (reverse
// engineered from AppSafety_AppSafety.apk). These are not part of the
// persisted-query JSON assets shipped by the other apps, so they are kept in a
// separate table. All of them use the POST/GET JSON transport:
//
//	POST /graphql {"doc_id":"...","variables":"<json>","access_token":"..."}
//
// OperationName values mirror the friendly name argument passed by the client
// where one exists; a couple of calls reuse "ServerAttestationChallenge" with
// different doc ids, so the server relies on the doc id for dispatch.
var AppSafetyOperations = []OpMeta{
	{Name: "PackageQuery", ClientDocID: "24767173032940064", Schema: "oculus", SourceApps: []string{"AppSafety.AppSafety"}},
	{Name: "AppsQuery", ClientDocID: "24994116416935932", Schema: "oculus", SourceApps: []string{"AppSafety.AppSafety"}},
	{Name: "ServerAttestationChallenge", ClientDocID: "7677950845590217", Schema: "oculus", SourceApps: []string{"AppSafety.AppSafety"}},
	{Name: "getAttestationToken", ClientDocID: "7295135397248539", Schema: "oculus", SourceApps: []string{"AppSafety.AppSafety"}},
	{Name: "GetKeyboxPayload", ClientDocID: "4876850989050295", Schema: "oculus", SourceApps: []string{"AppSafety.AppSafety"}},
	{Name: "GetRemovals", ClientDocID: "4779559412109511", Schema: "oculus", SourceApps: []string{"AppSafety.AppSafety"}},
	{Name: "UpdateOnAppUninstalled", ClientDocID: "25113412448305222", Schema: "oculus", SourceApps: []string{"AppSafety.AppSafety"}},
	{Name: "PhaPeriodicScanToken", ClientDocID: "24317976577835823", Schema: "oculus", SourceApps: []string{"AppSafety.AppSafety"}},
	{Name: "UpdateOnPhaPostInstall", ClientDocID: "9137815109679631", Schema: "oculus", SourceApps: []string{"AppSafety.AppSafety"}},
	{Name: "PHAVerdictToken", ClientDocID: "7228901730564765", Schema: "oculus", SourceApps: []string{"AppSafety.AppSafety"}},
	{Name: "MatchAppRemovalMetadata", ClientDocID: "4690783344322401", Schema: "oculus", SourceApps: []string{"AppSafety.AppSafety"}},
	{Name: "UpdateRemovalStatus", ClientDocID: "6627742153935097", Schema: "oculus", SourceApps: []string{"AppSafety.AppSafety"}},
	{Name: "SafetySignal", ClientDocID: "4518497121595512", Schema: "oculus", SourceApps: []string{"AppSafety.AppSafety"}},
}
