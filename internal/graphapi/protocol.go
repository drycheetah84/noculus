package graphapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// Request is the normalized form of every Meta GraphQL HTTP request shape we observed:
//   - AppSafety GraphQLQuery: GET/POST /graphql with doc_id|doc + variables(JSON string) + access_token
//   - Horizon/OCMS/Identity/RLTrust persisted queries: /graphql with client_doc_id + variables + fb_api_req_friendly_name (form or JSON)
//   - header X-FB-Friendly-Name / X-FB-Client-Doc-Id / Authorization: OAuth <token>
type Request struct {
	DocID         string
	OperationName string
	Variables     map[string]any
	AccessToken   string
	AppHint       string
	ContentType   string
	RawKeys       []string
	Text          string // query text sent instead of a doc id
	Legacy        bool   // Text uses the q= syntax
}

const maxGraphQLBody = 16 << 20

func ParseRequest(r *http.Request) (*Request, error) {
	req := &Request{ContentType: r.Header.Get("Content-Type"), Variables: map[string]any{}}
	// Headers first (lowest precedence).
	req.OperationName = firstNonEmpty(r.Header.Get("X-FB-Friendly-Name"), r.Header.Get("FB-API-FRIENDLY-NAME"), r.Header.Get("X-FB-GraphQL-Operation-Name"))
	req.DocID = firstNonEmpty(r.Header.Get("X-FB-Client-Doc-Id"), r.Header.Get("X-FB-Doc-Id"), r.Header.Get("X-FB-DocID"))
	req.AccessToken = bearerToken(r.Header.Get("Authorization"))
	if req.AccessToken == "" {
		req.AccessToken = firstNonEmpty(r.Header.Get("X-FB-Access-Token"), r.Header.Get("X-Oculus-Access-Token"))
	}
	req.AppHint = truncate(firstNonEmpty(r.Header.Get("X-FB-App-Hint"), r.Header.Get("User-Agent")), 160)

	params := map[string]any{}
	for k, vs := range r.URL.Query() {
		if len(vs) > 0 {
			params[k] = vs[len(vs)-1]
		}
	}

	var body []byte
	var err error
	if r.Body != nil {
		body, err = io.ReadAll(io.LimitReader(r.Body, maxGraphQLBody+1))
		if err != nil {
			return nil, err
		}
	}
	if len(body) > maxGraphQLBody {
		return nil, errors.New("request body too large")
	}
	if len(body) > 0 {
		ct := strings.ToLower(req.ContentType)
		switch {
		case strings.Contains(ct, "application/json"), (ct == "" && strings.HasPrefix(strings.TrimSpace(string(body)), "{")):
			var obj map[string]any
			dec := json.NewDecoder(strings.NewReader(string(body)))
			dec.UseNumber()
			if err := dec.Decode(&obj); err != nil {
				return nil, fmt.Errorf("invalid JSON body: %w", err)
			}
			for k, v := range obj {
				params[k] = v
			}
		default:
			// Parse form values without invoking r.ParseForm so we control the already-read body.
			r.Body = io.NopCloser(strings.NewReader(string(body)))
			if strings.Contains(ct, "multipart/form-data") {
				if err := r.ParseMultipartForm(maxGraphQLBody); err == nil {
					for k, vs := range r.MultipartForm.Value {
						if len(vs) > 0 {
							params[k] = vs[len(vs)-1]
						}
					}
				}
			} else {
				r.Body = io.NopCloser(strings.NewReader(string(body)))
				_ = r.ParseForm()
				for k, vs := range r.PostForm {
					if len(vs) > 0 {
						params[k] = vs[len(vs)-1]
					}
				}
				for k, vs := range r.URL.Query() {
					if _, exists := params[k]; !exists && len(vs) > 0 {
						params[k] = vs[len(vs)-1]
					}
				}
			}
		}
	}

	for k := range params {
		req.RawKeys = append(req.RawKeys, k)
	}
	req.DocID = firstNonEmpty(asString(params["client_doc_id"]), asString(params["doc_id"]), asString(params["docId"]), req.DocID)
	for _, k := range []string{"doc", "query", "q"} {
		switch v := strings.TrimSpace(asString(params[k])); {
		case v == "":
		case strings.ContainsAny(v, "{("):
			req.Text, req.Legacy = v, k == "q"
		case req.DocID == "" && k != "query":
			req.DocID = v // AppSafety sends persisted ids as doc=/q=
		}
	}
	req.OperationName = firstNonEmpty(asString(params["fb_api_req_friendly_name"]), asString(params["friendly_name"]), asString(params["operation_name"]), asString(params["operationName"]), req.OperationName)
	req.AccessToken = firstNonEmpty(asString(params["access_token"]), asString(params["accessToken"]), req.AccessToken)

	vars := params["variables"]
	if vars == nil {
		vars = params["query_params"]
	}
	switch v := vars.(type) {
	case string:
		s := strings.TrimSpace(v)
		if s != "" {
			var vars map[string]any
			dec := json.NewDecoder(strings.NewReader(s))
			dec.UseNumber()
			if err := dec.Decode(&vars); err == nil && vars != nil {
				req.Variables = vars
			} else if err != nil {
				return nil, fmt.Errorf("invalid variables JSON: %w", err)
			}
		}
	case map[string]any:
		req.Variables = v
	case nil:
	default:
		return nil, errors.New("variables must be an object or JSON string")
	}
	return req, nil
}

func bearerToken(h string) string {
	h = strings.TrimSpace(h)
	if h == "" {
		return ""
	}
	if len(h) > 6 && strings.EqualFold(h[:6], "OAuth ") {
		return strings.TrimSpace(h[6:])
	}
	if len(h) > 7 && strings.EqualFold(h[:7], "Bearer ") {
		return strings.TrimSpace(h[7:])
	}
	return ""
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

func asString(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case json.Number:
		return x.String()
	case float64:
		return fmt.Sprintf("%.0f", x)
	default:
		return ""
	}
}
