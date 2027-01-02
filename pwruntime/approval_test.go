package pwruntime

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"
)

// memoryApprovals is an ApprovalStore in memory: Put refuses a key that
// exists, as the shared backends do.
type memoryApprovals struct {
	mu     sync.Mutex
	values map[string][]byte
}

var errExists = errors.New("exists")

func (m *memoryApprovals) Put(_ context.Context, key string, value []byte, _ time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.values[key]; ok {
		return errExists
	}
	m.values[key] = value
	return nil
}

func (m *memoryApprovals) Get(_ context.Context, key string) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if value, ok := m.values[key]; ok {
		return value, nil
	}
	return nil, errors.New("not found")
}

func (m *memoryApprovals) Take(_ context.Context, key string) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	value, ok := m.values[key]
	if !ok {
		return nil, errors.New("not found")
	}
	delete(m.values, key)
	return value, nil
}

func agentCaller(client string, extensions map[string]string) context.Context {
	return WithAuthentication(context.Background(), Authentication{
		Pseudonym: client + "#user-1", Method: "poppy-session",
		Poppy: &PoppySession{ClientID: client, UserID: "user-1", SessionID: "s-1", Extensions: extensions},
	})
}

var declared = map[string]string{OperationsExtension: OperationsExtensionVersion}

func TestApproval(t *testing.T) {
	store := &memoryApprovals{values: map[string][]byte{}}
	SetApprovalStore(store)
	t.Cleanup(func() { SetApprovalStore(nil) })
	tool := Tool{Name: "orders.cancel", Title: "Cancel an order", Approval: true}
	runs := 0
	call := func() (ToolOutcome, error) {
		runs++
		return ToolOutcome{Structured: []byte(`{"cancelled":true}`), Text: "Cancelled."}, nil
	}
	args := []byte(`{"order":7,"reason":"late"}`)
	agent := agentCaller("https://agent.example/a.json", declared)

	// A caller the Operations extension does not reach is asked through
	// Confirm, and never runs unconfirmed: outside a tool call there is no
	// one to ask, so it is refused.
	if _, err := RunWithApproval(context.Background(), tool, args, call); err == nil || runs != 0 {
		t.Fatalf("a caller that is no agent ran unconfirmed: %v %d", err, runs)
	}
	var extension *ExtensionRequiredError
	if _, err := RunWithApproval(agentCaller("https://agent.example/a.json", nil), tool, args, call); !errors.As(err, &extension) {
		t.Errorf("an agent that did not declare the extension: %v", err)
	}

	// The first call is refused with the operation, and nothing runs.
	var required *ApprovalRequiredError
	_, err := RunWithApproval(agent, tool, args, call)
	if !errors.As(err, &required) || runs != 0 {
		t.Fatalf("no approval: %v %d", err, runs)
	}
	operation := required.Operation
	if operation.Summary != "Cancel an order" || string(operation.Terms) != `{"order":7,"reason":"late"}` || operation.Revision == "" {
		t.Errorf("operation: %+v", operation)
	}
	approve := func(ctx context.Context, revision string) context.Context {
		return WithApproval(ctx, Approval{OperationID: operation.OperationID, Revision: revision, Approver: "user"})
	}

	// Another agent cannot use this approval: it is a new operation.
	other := agentCaller("https://other.example/b.json", declared)
	if _, err := RunWithApproval(approve(other, operation.Revision), tool, args, call); !errors.As(err, &required) || required.Operation.OperationID == operation.OperationID || runs != 0 {
		t.Errorf("another agent's approval: %v %d", err, runs)
	}
	// Different arguments are not what was approved: the same operation
	// with a new revision, describing what this request asks for, and
	// nothing runs.
	if _, err := RunWithApproval(approve(agent, operation.Revision), tool, []byte(`{"order":8,"reason":"late"}`), call); !errors.As(err, &required) ||
		required.Operation.OperationID != operation.OperationID || required.Operation.Revision == operation.Revision || runs != 0 {
		t.Fatalf("other arguments: %v %+v %d", err, required, runs)
	}
	operation = required.Operation

	if string(operation.Terms) != `{"order":8,"reason":"late"}` {
		t.Errorf("the new revision's terms: %s", operation.Terms)
	}
	// Approved, with the arguments in another order: it runs, once.
	outcome, err := RunWithApproval(approve(agent, operation.Revision), tool, []byte(`{"reason":"late","order":8}`), call)
	if err != nil || runs != 1 || string(outcome.Structured) != `{"cancelled":true}` {
		t.Fatalf("approved: %v %d", err, runs)
	}
	// A repeat gets the first outcome and runs nothing.
	outcome, err = RunWithApproval(approve(agent, operation.Revision), tool, []byte(`{"order":8,"reason":"late"}`), call)
	if err != nil || runs != 1 || outcome.Text != "Cancelled." {
		t.Errorf("a repeat: %v %d %+v", err, runs, outcome)
	}
}

func TestAnExpiredApprovalAndOneInProgress(t *testing.T) {
	store := &memoryApprovals{values: map[string][]byte{}}
	SetApprovalStore(store)
	t.Cleanup(func() { SetApprovalStore(nil); approvalNow = time.Now })
	tool := Tool{Name: "orders.cancel", Approval: true}
	agent := agentCaller("https://agent.example/a.json", declared)
	runs := 0
	call := func() (ToolOutcome, error) { runs++; return ToolOutcome{}, nil }

	var required *ApprovalRequiredError
	_, _ = RunWithApproval(agent, tool, []byte(`{}`), call)
	_, err := RunWithApproval(agent, tool, []byte(`{}`), call)
	if !errors.As(err, &required) {
		t.Fatal(err)
	}
	operation := required.Operation
	approved := WithApproval(agent, Approval{OperationID: operation.OperationID, Revision: operation.Revision, Approver: "user"})

	approvalNow = func() time.Time { return time.Now().Add(operationTTL + time.Minute) }
	if _, err := RunWithApproval(approved, tool, []byte(`{}`), call); !errors.As(err, &required) || runs != 0 {
		t.Errorf("an expired revision: %v %d", err, runs)
	}
	approvalNow = time.Now

	// Another request holds the lock and has recorded no outcome yet.
	operation = required.Operation
	approved = WithApproval(agent, Approval{OperationID: operation.OperationID, Revision: operation.Revision, Approver: "user"})
	_ = store.Put(context.Background(), "performing:"+operation.OperationID, []byte(`{}`), time.Now().Add(time.Hour))
	if _, err := RunWithApproval(approved, tool, []byte(`{}`), call); !errors.Is(err, ErrOperationInProgress) || runs != 0 {
		t.Errorf("in progress: %v %d", err, runs)
	}
}

func TestAFailureIsTheOutcomeARepeatGets(t *testing.T) {
	store := &memoryApprovals{values: map[string][]byte{}}
	SetApprovalStore(store)
	t.Cleanup(func() { SetApprovalStore(nil) })
	tool := Tool{Name: "orders.cancel", Approval: true}
	agent := agentCaller("https://agent.example/a.json", declared)
	runs := 0
	call := func() (ToolOutcome, error) { runs++; return ToolOutcome{}, ToolFailure("order 7 has shipped") }
	var required *ApprovalRequiredError
	_, err := RunWithApproval(agent, tool, []byte(`{}`), call)
	if !errors.As(err, &required) {
		t.Fatal(err)
	}
	approved := WithApproval(agent, Approval{OperationID: required.Operation.OperationID, Revision: required.Operation.Revision, Approver: "agent"})
	for range 2 {
		if _, err := RunWithApproval(approved, tool, []byte(`{}`), call); err == nil || err.Error() != "order 7 has shipped" {
			t.Errorf("%v", err)
		}
	}
	if runs != 1 {
		t.Errorf("ran %d times", runs)
	}
	var record performedRecord
	raw, _ := store.Get(context.Background(), "performed:"+required.Operation.OperationID)
	_ = json.Unmarshal(raw, &record)
	if record.Failure == "" {
		t.Errorf("the failure was not kept: %s", raw)
	}
}
