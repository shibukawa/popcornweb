package pwruntime

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func browserCaller(client string) context.Context {
	return WithAuthentication(context.Background(), Authentication{
		Pseudonym: client + "#user-1", Method: "poppy-session",
		Poppy: &PoppySession{ClientID: client, UserID: "user-1", SessionID: "s-1", Extensions: declared, Browser: true},
	})
}

// A joined browser is refused with a reference; the agent fetches the
// operation with it and approves it at the operations endpoint; the
// browser's repeat then performs it once.
func TestApprovalOnTheWebsite(t *testing.T) {
	store := &memoryApprovals{values: map[string][]byte{}}
	SetApprovalStore(store)
	t.Cleanup(func() { SetApprovalStore(nil) })
	tool := Tool{Name: "orders.cancel", Title: "Cancel an order", Approval: true}
	runs := 0
	call := func() (ToolOutcome, error) { runs++; return ToolOutcome{Next: "/orders"}, nil }
	args := []byte(`{"order":7}`)
	client := "https://agent.example/a.json"
	browser := browserCaller(client)
	agent := agentCaller(client, declared)

	_, err := RunWithApproval(browser, tool, args, call)
	var refusal *ApprovalRequiredError
	if !errors.As(err, &refusal) || runs != 0 {
		t.Fatalf("first request: %v", err)
	}
	header := refusal.PoppyOperationHeader()
	if !strings.HasPrefix(header, `sid="s-1", ref="`+refusal.Operation.OperationID+".") {
		t.Errorf("Poppy-Operation: %s", header)
	}
	reference := refusal.Reference

	// Repeating before approval is the same operation.
	_, err = RunWithApproval(browser, tool, args, call)
	var again *ApprovalRequiredError
	if !errors.As(err, &again) || again.Reference != reference {
		t.Errorf("a repeat before approval: %v", err)
	}

	// The agent fetches the operation.
	_, err = WebsiteOperation(agent, reference, nil)
	var fetched *ApprovalRequiredError
	if !errors.As(err, &fetched) || fetched.Operation.Revision != refusal.Operation.Revision || string(fetched.Operation.Terms) != `{"order":7}` {
		t.Fatalf("fetching: %v", err)
	}
	// Another agent cannot.
	if _, err := WebsiteOperation(agentCaller("https://other.example/a.json", declared), reference, nil); !errors.Is(err, ErrUnknownOperation) {
		t.Errorf("another agent: %v", err)
	}
	// A stale revision is not recorded.
	stale := Approval{OperationID: refusal.Operation.OperationID, Revision: "1-r_old", Approver: "user"}
	if _, err := WebsiteOperation(agent, reference, &stale); !errors.As(err, &fetched) {
		t.Errorf("a stale revision: %v", err)
	}
	approval := Approval{OperationID: refusal.Operation.OperationID, Revision: refusal.Operation.Revision, Approver: "user"}
	if status, err := WebsiteOperation(agent, reference, &approval); err != nil || status != "" {
		t.Fatalf("approving: %q %v", status, err)
	}
	if status, _ := WebsiteOperation(agent, reference, nil); status != OperationApproved {
		t.Errorf("after approval: %q", status)
	}

	// A different request from the browser is not what was approved.
	if _, err := RunWithApproval(browser, tool, []byte(`{"order":8}`), call); !errors.As(err, &again) || runs != 0 {
		t.Errorf("other arguments: %v %d", err, runs)
	}
	if outcome, err := RunWithApproval(browser, tool, args, call); err != nil || runs != 1 || outcome.Next != "/orders" {
		t.Fatalf("the approved repeat: %v %d", err, runs)
	}
	if status, _ := WebsiteOperation(agent, reference, nil); status != OperationPerformed {
		t.Errorf("after performing: %q", status)
	}
	// The approval is used up: doing it again is a new operation.
	if _, err := RunWithApproval(browser, tool, args, call); !errors.As(err, &again) || again.Reference == reference || runs != 1 {
		t.Errorf("a third request: %v %d", err, runs)
	}
}

// An account's operation is approved with its account.
func TestApprovalOnTheWebsiteOfAnAccount(t *testing.T) {
	store := &memoryApprovals{values: map[string][]byte{}}
	SetApprovalStore(store)
	t.Cleanup(func() { SetApprovalStore(nil) })
	tool := Tool{Name: "orders.cancel", Approval: true}
	client := "https://agent.example/a.json"
	signedIn := func(subject string, browser bool) context.Context {
		return WithAuthentication(context.Background(), Authentication{Authenticated: true, Subject: subject, Method: "session",
			Pseudonym: client + "#user-1", Poppy: &PoppySession{ClientID: client, UserID: "user-1", SessionID: "s-1", Extensions: declared, Browser: browser}})
	}
	_, err := RunWithApproval(signedIn("alice", true), tool, []byte(`{}`), func() (ToolOutcome, error) { return ToolOutcome{}, nil })
	var refusal *ApprovalRequiredError
	if !errors.As(err, &refusal) {
		t.Fatal(err)
	}
	var denied *AuthorizationError
	if _, err := WebsiteOperation(agentCaller(client, declared), refusal.Reference, nil); !errors.As(err, &denied) || denied.Reason != DenialSignIn {
		t.Errorf("a signed-out Session: %v", err)
	}
	if _, err := WebsiteOperation(signedIn("bob", false), refusal.Reference, nil); !errors.Is(err, ErrUnknownOperation) {
		t.Errorf("another account: %v", err)
	}
	if _, err := WebsiteOperation(signedIn("alice", false), refusal.Reference, nil); !errors.As(err, &refusal) {
		t.Errorf("the account: %v", err)
	}
}

// A browser's refusal is a 403 that says where its agent finds the operation.
func TestABrowsersRefusalNamesTheOperation(t *testing.T) {
	problem := MapProblem(&ApprovalRequiredError{SessionID: "s-1", Reference: "op_a.1-r_b"})
	headers, err := ProblemHeaders(problem)
	if err != nil || problem.Status != 403 || problem.Code != "approval_required" || !CallerFacingProblem(problem) ||
		headers.Get("Poppy-Operation") != `sid="s-1", ref="op_a.1-r_b"` || headers.Get("Cache-Control") != "no-store" {
		t.Errorf("%+v %v %v", problem, headers, err)
	}
	if headers, _ := ProblemHeaders(MapProblem(ErrOperationInProgress)); headers.Get("Retry-After") != "1" {
		t.Errorf("in progress: %v", headers)
	}
}
