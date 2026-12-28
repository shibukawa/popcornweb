package pwmcp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/shibukawa/popcornweb/pwruntime"
)

type testApprovals struct {
	mu     sync.Mutex
	values map[string][]byte
}

func (m *testApprovals) Put(_ context.Context, key string, value []byte, _ time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.values[key]; ok {
		return errors.New("exists")
	}
	m.values[key] = value
	return nil
}

func (m *testApprovals) Get(_ context.Context, key string) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if value, ok := m.values[key]; ok {
		return value, nil
	}
	return nil, errors.New("not found")
}

func (m *testApprovals) Take(ctx context.Context, key string) ([]byte, error) {
	value, err := m.Get(ctx, key)
	if err == nil {
		m.mu.Lock()
		delete(m.values, key)
		m.mu.Unlock()
	}
	return value, err
}

func approvalSet(runs *int) *pwruntime.CapabilitySet {
	set := &pwruntime.CapabilitySet{}
	set.RegisterTool(pwruntime.Tool{Name: "orders.cancel", Title: "Cancel an order", Approval: true,
		InputSchema: `{"type":"object","properties":{"order":{"type":"integer"}}}`,
		Call: func(context.Context, []byte) (pwruntime.ToolOutcome, error) {
			*runs++
			return pwruntime.ToolOutcome{Structured: []byte(`{"cancelled":true}`)}, nil
		}})
	return set
}

func poppyAgentContext() context.Context {
	return pwruntime.WithAuthentication(context.Background(), pwruntime.Authentication{
		Pseudonym: "https://agent.example/a.json#user-1", Method: "poppy-session",
		Poppy: &pwruntime.PoppySession{ClientID: "https://agent.example/a.json", UserID: "user-1", SessionID: "s-1",
			Extensions: map[string]string{pwruntime.OperationsExtension: pwruntime.OperationsExtensionVersion}},
	})
}

func TestAToolCallAsksAnAgentForApproval(t *testing.T) {
	pwruntime.SetApprovalStore(&testApprovals{values: map[string][]byte{}})
	t.Cleanup(func() { pwruntime.SetApprovalStore(nil) })
	runs := 0
	s := NewServer(Implementation{Name: "shop", Version: "1"}, WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))))
	Mount(s, approvalSet(&runs), MountOptions{ResourceBase: resourceBase})
	call := func(extraMeta string) toolResult {
		body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}` +
			extraMeta + `},"name":"orders.cancel","arguments":{"order":7}}}`
		response := s.Serve(poppyAgentContext(), Request{Method: "POST", Body: []byte(body),
			Header: headers(HeaderProtocolVersion, ProtocolVersion, HeaderMethod, MethodToolsCall, HeaderName, "orders.cancel")})
		var envelope struct {
			Result toolResult `json:"result"`
		}
		if err := json.Unmarshal(response.Body, &envelope); err != nil {
			t.Fatalf("%s", response.Body)
		}
		return envelope.Result
	}
	asked := call("")
	var structured struct {
		Operation pwruntime.Operation `json:"operation"`
	}
	_ = json.Unmarshal(asked.StructuredContent, &structured)
	if !asked.IsError || structured.Operation.OperationID == "" || string(structured.Operation.Terms) != `{"order":7}` || runs != 0 {
		t.Fatalf("the first call: %+v %d", asked, runs)
	}
	approval, _ := json.Marshal(pwruntime.Approval{OperationID: structured.Operation.OperationID, Revision: structured.Operation.Revision, Approver: "user"})
	if done := call(`,"personalagentprotocol.org/approval":` + string(approval)); done.IsError || runs != 1 {
		t.Errorf("the approved call: %+v %d", done, runs)
	}
	if again := call(`,"personalagentprotocol.org/approval":` + string(approval)); again.IsError || runs != 1 {
		t.Errorf("a repeat ran again: %+v %d", again, runs)
	}
}

func TestAToolPostAsksAnAgentForApproval(t *testing.T) {
	pwruntime.SetApprovalStore(&testApprovals{values: map[string][]byte{}})
	t.Cleanup(func() { pwruntime.SetApprovalStore(nil) })
	runs := 0
	endpoint, err := NewEndpoint(EndpointSettings{Path: "/mcp", Origin: "https://app.example.com", Capabilities: approvalSet(&runs),
		Info: Implementation{Name: "shop", Version: "1"}})
	if err != nil {
		t.Fatal(err)
	}
	post := func(approval string) Response {
		pairs := []string{"Content-Type", "application/json"}
		if approval != "" {
			pairs = append(pairs, "Poppy-Approval", approval)
		}
		return endpoint.ServeDirect(poppyAgentContext(), DirectRequest{Method: "POST", Path: "/_tool/orders.cancel",
			Header: headers(pairs...), Body: []byte(`{"order":7}`)})
	}
	asked := post("")
	var body struct {
		Error     string              `json:"error"`
		Operation pwruntime.Operation `json:"operation"`
	}
	_ = json.Unmarshal(asked.Body, &body)
	if asked.Status != 403 || body.Error != "approval_required" || body.Operation.OperationID == "" || runs != 0 {
		t.Fatalf("the first post: %d %s", asked.Status, asked.Body)
	}
	header := `operation_id="` + body.Operation.OperationID + `", revision="` + body.Operation.Revision + `", approver="user", approved_at=1791487260, input_type="tap"`
	if done := post(header); done.Status != 200 || !strings.Contains(string(done.Body), "cancelled") || runs != 1 {
		t.Errorf("the approved post: %d %s %d", done.Status, done.Body, runs)
	}
	if approval, ok := pwruntime.ParseApprovalHeader(header); !ok || approval.ApprovedAt != 1791487260 || approval.InputType != "tap" {
		t.Errorf("parsing Poppy-Approval: %+v", approval)
	}
}
