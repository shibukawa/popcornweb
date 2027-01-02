package pwruntime

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func signedInAs(subject string) context.Context {
	return WithAuthentication(context.Background(), Authentication{Authenticated: true, Subject: subject, Method: "session"})
}

// closeRoom is an operation that confirms, then changes something.
func closeRoom(runs *int, confirmation Confirmation) Tool {
	tool := Tool{Name: "rooms.close", Title: "Close a room"}
	tool.Call = func(ctx context.Context, _ []byte) (ToolOutcome, error) {
		if err := Confirm(ctx, confirmation); err != nil {
			return ToolOutcome{}, err
		}
		*runs++
		return ToolOutcome{Text: "Closed.", Next: "/rooms/3"}, nil
	}
	return tool
}

func withStore(t *testing.T) {
	t.Helper()
	SetApprovalStore(&memoryApprovals{values: map[string][]byte{}})
	t.Cleanup(func() { SetApprovalStore(nil) })
}

func call(ctx context.Context, tool Tool, args string) error {
	_, err := RunWithApproval(ctx, tool, []byte(args), func() (ToolOutcome, error) { return tool.Call(ctx, []byte(args)) })
	return err
}

// Nothing runs before the answer, an accepted answer runs it once, and the
// same answer sent again does not run it a second time.
func TestConfirmRunsOnceAfterAnElicitedAnswer(t *testing.T) {
	withStore(t)
	runs := 0
	tool := closeRoom(&runs, Confirmation{Summary: "Close room 3", Detail: "Bob wins."})
	account := signedInAs("acct-1")
	ask := func(state string, responses map[string]string) error {
		return call(WithInquiry(account, InquiryInput{State: state, Responses: responses, Via: InquiryViaElicitation, Form: true}), tool, `{"room":3}`)
	}

	var pending *InquiryPendingError
	if err := ask("", nil); !errors.As(err, &pending) || pending.Inquiry.ID == "" || pending.Inquiry.Key != "q0" || runs != 0 {
		t.Fatalf("first call: %v runs=%d", err, runs)
	}
	if pending.Inquiry.Summary != "Close room 3" || pending.Inquiry.Detail != "Bob wins." {
		t.Errorf("question: %+v", pending.Inquiry)
	}
	id := pending.Inquiry.ID
	if err := ask(id, map[string]string{"q0": "accept"}); err != nil || runs != 1 {
		t.Fatalf("accepted: %v runs=%d", err, runs)
	}
	if err := ask(id, map[string]string{"q0": "accept"}); !errors.Is(err, ErrInquiryPending) || runs != 1 {
		t.Errorf("the same answer again ran it again or did not ask anew: %v runs=%d", err, runs)
	}
}

// A declined question fails the call with what was declined.
func TestConfirmDeclined(t *testing.T) {
	withStore(t)
	runs := 0
	tool := closeRoom(&runs, Confirmation{Summary: "Close room 3"})
	account := signedInAs("acct-1")
	var pending *InquiryPendingError
	_ = errors.As(call(WithInquiry(account, InquiryInput{Via: InquiryViaElicitation, Form: true}), tool, `{}`), &pending)
	err := call(WithInquiry(account, InquiryInput{State: pending.Inquiry.ID, Responses: map[string]string{"q0": "decline"}, Via: InquiryViaElicitation}), tool, `{}`)
	if message, ok := ToolFailureMessage(err); !errors.Is(err, ErrDeclined) || !ok || !strings.Contains(message, "Close room 3") || runs != 0 {
		t.Fatalf("declined: %v runs=%d", err, runs)
	}
}

// An answer is for the call that was asked: other arguments or another
// account start afresh.
func TestConfirmAnswerIsBoundToTheCall(t *testing.T) {
	withStore(t)
	runs := 0
	tool := closeRoom(&runs, Confirmation{Summary: "Close a room"})
	var pending *InquiryPendingError
	_ = errors.As(call(WithInquiry(signedInAs("acct-1"), InquiryInput{Via: InquiryViaElicitation, Form: true}), tool, `{"room":3}`), &pending)
	accept := map[string]string{"q0": "accept"}
	if err := call(WithInquiry(signedInAs("acct-1"), InquiryInput{State: pending.Inquiry.ID, Responses: accept, Via: InquiryViaElicitation}), tool, `{"room":4}`); !errors.Is(err, ErrInquiryPending) || runs != 0 {
		t.Errorf("other arguments ran: %v", err)
	}
	if err := call(WithInquiry(signedInAs("acct-2"), InquiryInput{State: pending.Inquiry.ID, Responses: accept, Via: InquiryViaElicitation}), tool, `{"room":3}`); !errors.Is(err, ErrInquiryPending) || runs != 0 {
		t.Errorf("another account ran: %v", err)
	}
}

// InBrowser ignores an elicited answer; the person answers on the page, and
// the agent's next identical call, carrying nothing, goes ahead.
func TestConfirmInBrowserNeedsThePage(t *testing.T) {
	withStore(t)
	runs := 0
	tool := closeRoom(&runs, Confirmation{Summary: "Pay $120", InBrowser: true})
	account := signedInAs("acct-1")
	agent := func(state string, responses map[string]string) error {
		return call(WithInquiry(account, InquiryInput{State: state, Responses: responses, Via: InquiryViaElicitation, Form: true}), tool, `{}`)
	}
	var pending *InquiryPendingError
	if err := agent("", nil); !errors.As(err, &pending) || InquiryCanAnswerInline(WithInquiry(account, InquiryInput{Form: true}), pending.Inquiry) {
		t.Fatalf("first call: %v", err)
	}
	if err := agent(pending.Inquiry.ID, map[string]string{"q0": "accept"}); !errors.Is(err, ErrInquiryPending) || runs != 0 {
		t.Fatalf("an elicited answer was taken: %v runs=%d", err, runs)
	}
	shown, err := LookupInquiry(account, pending.Inquiry.ID)
	if err != nil || shown.Summary != "Pay $120" || shown.Browser {
		t.Fatalf("lookup: %+v %v", shown, err)
	}
	if _, err := LookupInquiry(signedInAs("acct-2"), pending.Inquiry.ID); !errors.Is(err, ErrInquiryNotFound) {
		t.Errorf("another account sees the question: %v", err)
	}
	if location, err := AnswerInquiry(account, nil, pending.Inquiry.ID, "q0", true); err != nil || location != "" || runs != 0 {
		t.Fatalf("answer on the page: %q %v runs=%d", location, err, runs)
	}
	if err := agent("", nil); err != nil || runs != 1 {
		t.Fatalf("the agent's next call: %v runs=%d", err, runs)
	}
}

// A page's form is sent to the confirmation page, whose answer performs the
// operation and returns to the page.
func TestConfirmFromAForm(t *testing.T) {
	withStore(t)
	runs := 0
	set := &CapabilitySet{}
	tool := closeRoom(&runs, Confirmation{Summary: "Close room 3"})
	tool.InputSchema = `{"type":"object","properties":{"room":{"type":"string"}}}`
	set.RegisterTool(tool)
	account := signedInAs("acct-1")
	next, err := set.CallFormOperation(WithFormInquiry(account, "/rooms/3"), []string{"rooms.close"}, "rooms.close", map[string][]string{"room": {"3"}})
	if err != nil || !strings.HasPrefix(next, InquiryPath) || runs != 0 {
		t.Fatalf("form: %q %v runs=%d", next, err, runs)
	}
	id := strings.TrimPrefix(next, InquiryPath)
	if shown, err := LookupInquiry(account, id); err != nil || !shown.Browser || shown.Return != "/rooms/3" {
		t.Fatalf("lookup: %+v %v", shown, err)
	}
	location, err := AnswerInquiry(account, set, id, "q0", true)
	if err != nil || location != "/rooms/3" || runs != 1 {
		t.Fatalf("answer: %q %v runs=%d", location, err, runs)
	}
	if _, err := AnswerInquiry(account, set, id, "q0", true); !errors.Is(err, ErrInquiryNotFound) || runs != 1 {
		t.Errorf("answered twice: %v runs=%d", err, runs)
	}
}

// With nowhere to keep the question, or outside a tool call, the operation
// is refused rather than run unconfirmed.
func TestConfirmFailsClosed(t *testing.T) {
	runs := 0
	tool := closeRoom(&runs, Confirmation{Summary: "Close room 3"})
	if err := call(WithInquiry(signedInAs("acct-1"), InquiryInput{Form: true}), tool, `{}`); err == nil || runs != 0 {
		t.Errorf("no store: %v runs=%d", err, runs)
	}
	withStore(t)
	if err := Confirm(context.Background(), Confirmation{Summary: "x"}); err == nil {
		t.Error("Confirm outside a tool call went ahead")
	}
}
