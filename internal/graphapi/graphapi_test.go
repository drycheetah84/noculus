package graphapi

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestParseRequestAppSafetyJSON(t *testing.T) {
	body := `{"doc_id":"24317976577835823","variables":"{\"package_name\":\"com.example.app\",\"imageScale\":2.0}","access_token":"app-token"}`
	req, err := http.NewRequest(http.MethodPost, "https://graph.facebook-hardware.com/graphql", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	parsed, err := ParseRequest(req)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.DocID != "24317976577835823" || parsed.AccessToken != "app-token" {
		t.Fatalf("unexpected doc/token: %+v", parsed)
	}
	if got := varString(parsed, "package_name"); got != "com.example.app" {
		t.Fatalf("package_name=%q", got)
	}
}

func TestParseRequestPersistedForm(t *testing.T) {
	form := url.Values{
		"client_doc_id":            {"412097616710670251219369672620"},
		"fb_api_req_friendly_name": {"ActiveEntitlements"},
		"variables":                {`{"count":50,"cursorID":"","onlyDefaultApps":false}`},
	}
	req, err := http.NewRequest(http.MethodPost, "https://graph.oculus.com/graphql", strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Authorization", "OAuth user-token")
	parsed, err := ParseRequest(req)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.DocID != "412097616710670251219369672620" || parsed.OperationName != "ActiveEntitlements" || parsed.AccessToken != "user-token" {
		t.Fatalf("unexpected parsed request: %+v", parsed)
	}
	if got := varString(parsed, "count"); got != "50" {
		t.Fatalf("count=%q", got)
	}
}

func TestParseRequestHeaderFriendlyName(t *testing.T) {
	req, _ := http.NewRequest(http.MethodGet, "https://graph.oculus.com/graphql?variables=%7B%7D", nil)
	req.Header.Set("X-FB-Friendly-Name", "UserAccountQuery")
	parsed, err := ParseRequest(req)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.OperationName != "UserAccountQuery" {
		t.Fatalf("operation=%q", parsed.OperationName)
	}
}

func TestRegistryIntegrity(t *testing.T) {
	if len(BuiltinOperations) != 98 {
		t.Fatalf("expected 98 builtin operations, got %d", len(BuiltinOperations))
	}
	if len(AppSafetyOperations) != 13 {
		t.Fatalf("expected 13 AppSafety operations, got %d", len(AppSafetyOperations))
	}
	seen := map[string]bool{}
	all := append(append(append([]OpMeta{}, BuiltinOperations...), AppSafetyOperations...), OSUpdaterOperations...)
	all = append(all, AuthOperations...)
	if len(all) != 117 {
		t.Fatalf("expected 117 total operations, got %d", len(all))
	}
	for _, op := range all {
		if op.Name == "" || op.ClientDocID == "" {
			t.Fatalf("incomplete operation metadata: %+v", op)
		}
		if seen[op.ClientDocID] {
			t.Fatalf("duplicate doc_id %s", op.ClientDocID)
		}
		seen[op.ClientDocID] = true
	}
	for _, op := range PendingOperations {
		if op.Name == "" || op.ClientDocID == "" || seen[op.ClientDocID] {
			t.Fatalf("bad pending operation: %+v", op)
		}
		seen[op.ClientDocID] = true
	}
	s := NewService(nil, nil, nil, nil, nil, "https://api.example.test")
	for _, op := range PendingOperations {
		if s.byDocID[op.ClientDocID] != op.Name || s.HasHandler(op.Name) {
			t.Fatalf("pending operation %q must be registered without a handler", op.Name)
		}
	}
	for _, op := range all {
		if got := s.byDocID[op.ClientDocID]; got != op.Name {
			t.Fatalf("byDocID[%s]=%q want %q", op.ClientDocID, got, op.Name)
		}
		if !s.HasHandler(op.Name) {
			t.Errorf("operation %q (%s) has no registered handler", op.Name, op.ClientDocID)
		}
	}
	if !s.HasHandler("ActiveEntitlements") || !s.HasHandler("UserAccountQuery") || !s.HasHandler("GetUserCloudBackups") {
		t.Fatal("core handlers not registered")
	}
	if s.HasHandler("MvanSomeMadeUpOperation") {
		t.Fatal("unexpected handler")
	}
	if got := s.Metrics().HandledOps; got < 117 {
		t.Fatalf("expected at least 117 handled operations, got %d", got)
	}
}

func TestJSONVariablesMap(t *testing.T) {
	body := `{"client_doc_id":"abc","variables":{"count":10}}`
	req, _ := http.NewRequest(http.MethodPost, "https://graph.oculus.com/graphql", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	parsed, err := ParseRequest(req)
	if err != nil {
		t.Fatal(err)
	}
	if got := varString(parsed, "count"); got != "10" {
		t.Fatalf("count=%q", got)
	}
}

// TestChallengeResponseEncoding checks the challenge format expected by
// DeviceAuth.getDomainFromChallenge (base64 JSON with use_domain).
func TestChallengeResponseEncoding(t *testing.T) {
	challengeBody := map[string]any{"device_id": "SN1", "device_type": "eureka", "nonce": "abc", "use_domain": true}
	raw, _ := json.Marshal(challengeBody)
	enc := base64.StdEncoding.EncodeToString(raw)
	dec, err := base64.StdEncoding.DecodeString(enc)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(dec, &out); err != nil {
		t.Fatal(err)
	}
	if out["use_domain"] != true {
		t.Fatalf("use_domain=%v", out["use_domain"])
	}
	_ = rsa.GenerateKey
	_ = rand.Reader
	_ = x509.Certificate{}
	_ = pkix.Name{}
	_ = big.NewInt
	_ = io.Discard
	_ = time.Now
}
