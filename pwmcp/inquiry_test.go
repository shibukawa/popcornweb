package pwmcp

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/shibukawa/popcornweb/pwruntime"
)

func inquiryEndpoint(t *testing.T, runs *int) *Endpoint {
	t.Helper()
	pwruntime.SetApprovalStore(&testApprovals{values: map[string][]byte{}})
	t.Cleanup(func() { pwruntime.SetApprovalStore(nil) })
	endpoint, err := NewEndpoint(EndpointSettings{Path: "/mcp", Origin: "https://app.example.com", Capabilities: approvalSet(runs)})
	if err != nil {
		t.Fatal(err)
	}
	return endpoint
}

func signedInPerson() context.Context {
	return pwruntime.WithAuthentication(context.Background(), pwruntime.Authentication{Authenticated: true, Subject: "acct-1", Method: "session"})
}

// callWith sends tools/call with the client capabilities given and any
// retry members (inputResponses, requestState).
func callWith(t *testing.T, endpoint *Endpoint, capabilities, retry string) map[string]json.RawMessage {
	t.Helper()
	body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28",` +
		`"io.modelcontextprotocol/clientCapabilities":` + capabilities + `},"name":"orders.cancel","arguments":{"order":7}` + retry + `}}`
	response := endpoint.Serve(signedInPerson(), Request{Method: "POST", Body: []byte(body),
		Header: headers(HeaderProtocolVersion, ProtocolVersion, HeaderMethod, MethodToolsCall, HeaderName, "orders.cancel")})
	var envelope struct {
		Result map[string]json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(response.Body, &envelope); err != nil || envelope.Result == nil {
		t.Fatalf("tools/call: %d %s", response.Status, response.Body)
	}
	return envelope.Result
}

// A client that declared form elicitation is asked in the reply, and its
// retry with the answer and the state performs the operation once.
func TestApprovalIsElicitedFromAClientThatCanAsk(t *testing.T) {
	runs := 0
	endpoint := inquiryEndpoint(t, &runs)
	result := callWith(t, endpoint, `{"elicitation":{}}`, "")
	var request struct {
		Method string `json:"method"`
		Params struct {
			Mode    string `json:"mode"`
			Message string `json:"message"`
		} `json:"params"`
	}
	var requests map[string]json.RawMessage
	_ = json.Unmarshal(result["inputRequests"], &requests)
	_ = json.Unmarshal(requests["q0"], &request)
	var state string
	_ = json.Unmarshal(result["requestState"], &state)
	if string(result["resultType"]) != `"input_required"` || request.Method != "elicitation/create" || request.Params.Mode != "form" ||
		!strings.Contains(request.Params.Message, "Cancel an order") || state == "" || runs != 0 {
		t.Fatalf("first call: %v runs=%d", result, runs)
	}
	result = callWith(t, endpoint, `{"elicitation":{}}`, `,"inputResponses":{"q0":{"action":"accept"}},"requestState":"`+state+`"`)
	if string(result["resultType"]) != `"complete"` || string(result["isError"]) == "true" || runs != 1 {
		t.Fatalf("retry: %v runs=%d", result, runs)
	}
}

// A client that cannot ask is sent to the confirmation page; the person
// answers there, and the same call again goes ahead.
func TestApprovalSendsAClientThatCannotAskToThePage(t *testing.T) {
	runs := 0
	endpoint := inquiryEndpoint(t, &runs)
	result := callWith(t, endpoint, `{}`, "")
	var structured struct {
		Inquiry struct {
			URL string `json:"url"`
		} `json:"inquiry"`
	}
	_ = json.Unmarshal(result["structuredContent"], &structured)
	if string(result["isError"]) != "true" || !strings.HasPrefix(structured.Inquiry.URL, "https://app.example.com/_inquiry/") || runs != 0 {
		t.Fatalf("first call: %v runs=%d", result, runs)
	}
	path := strings.TrimPrefix(structured.Inquiry.URL, "https://app.example.com")

	page := endpoint.ServeDirect(signedInPerson(), DirectRequest{Method: http.MethodGet, Path: path})
	if page.Status != http.StatusOK || !strings.Contains(string(page.Body), "Cancel an order") {
		t.Fatalf("page: %d %s", page.Status, page.Body)
	}
	if stranger := endpoint.ServeDirect(context.Background(), DirectRequest{Method: http.MethodGet, Path: path}); stranger.Status != http.StatusUnauthorized {
		t.Errorf("signed out: %d", stranger.Status)
	}
	answer := func(origin string) Response {
		return endpoint.ServeDirect(signedInPerson(), DirectRequest{Method: http.MethodPost, Path: path,
			Header: headers("Origin", origin, "Content-Type", "application/x-www-form-urlencoded"), Body: []byte("key=q0&answer=accept")})
	}
	if forged := answer("https://evil.example"); forged.Status != http.StatusForbidden {
		t.Fatalf("an answer from another site: %d", forged.Status)
	}
	if answered := answer("https://app.example.com"); answered.Status != http.StatusOK || !strings.Contains(string(answered.Body), "Confirmed") || runs != 0 {
		t.Fatalf("answer: %d %s runs=%d", answered.Status, answered.Body, runs)
	}
	if result := callWith(t, endpoint, `{}`, ""); string(result["isError"]) == "true" || runs != 1 {
		t.Fatalf("the next call: %v runs=%d", result, runs)
	}
}

// A script is told where the person answers, with 428.
func TestApprovalOnADirectCallIs428(t *testing.T) {
	runs := 0
	endpoint := inquiryEndpoint(t, &runs)
	response := endpoint.ServeDirect(signedInPerson(), DirectRequest{Method: http.MethodPost, Path: "/_tool/orders.cancel",
		Header: headers("Content-Type", "application/json"), Body: []byte(`{"order":7}`)})
	if response.Status != http.StatusPreconditionRequired || !strings.Contains(string(response.Body), `"confirmation_required"`) ||
		!strings.Contains(string(response.Body), "https://app.example.com/_inquiry/") || runs != 0 {
		t.Fatalf("direct: %d %s runs=%d", response.Status, response.Body, runs)
	}
}
