package pwruntime

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strconv"
	"sync/atomic"
	"time"
)

// A Personal Agent Protocol agent may act on a site without the person in the
// loop, so a site can ask for the person's approval before an operation that
// matters (the Operations extension). The operation is refused with what it
// would do, the agent shows it to the person, and calls again carrying the
// approval. The site then performs it, at most once, and answers a repeat with
// the first outcome.
//
// An operation opts in with ToolOptions.Approval. Only callers that come
// through a Personal Agent Protocol session are asked; a browser, a script or
// an MCP host has its own way of asking a person, and is unaffected.

// PoppySession is what a verified Personal Agent Protocol session says about
// the request: the agent, the User ID it assigned for this site, the Session,
// and the extensions the request declared, by name and version.
type PoppySession struct {
	ClientID   string
	UserID     string
	SessionID  string
	Extensions map[string]string
}

// OperationsExtension is the Operations extension's name, and the version
// this site serves.
const (
	OperationsExtension        = "operations"
	OperationsExtensionVersion = "3"
)

// Approval is a person's (or the agent's) approval of one revision of an
// operation, as the agent sends it back.
type Approval struct {
	OperationID string `json:"operation_id"`
	Revision    string `json:"revision"`
	Approver    string `json:"approver"`
	ApprovedAt  int64  `json:"approved_at,omitempty"`
	InputType   string `json:"input_type,omitempty"`
	Reference   string `json:"reference,omitempty"`
}

type approvalKey struct{}

// WithApproval attaches the approval a request carries.
func WithApproval(ctx context.Context, approval Approval) context.Context {
	return context.WithValue(ctx, approvalKey{}, approval)
}

// ApprovalOf returns the approval a request carries.
func ApprovalOf(ctx context.Context) (Approval, bool) {
	approval, ok := ctx.Value(approvalKey{}).(Approval)
	return approval, ok && approval.OperationID != ""
}

// Operation is what an agent is asked to approve: one action with its exact
// terms, which are the operation's arguments, until a time.
type Operation struct {
	OperationID string          `json:"operation_id"`
	Revision    string          `json:"revision"`
	Summary     string          `json:"summary,omitempty"`
	Terms       json.RawMessage `json:"terms"`
	ExpiresAt   string          `json:"expires_at"`
}

// ApprovalRequiredError refuses an operation until it is approved.
type ApprovalRequiredError struct{ Operation Operation }

func (e *ApprovalRequiredError) Error() string {
	return "approval required for " + e.Operation.OperationID
}

// ExtensionRequiredError refuses an operation that needs approval to an agent
// that did not declare the Operations extension.
type ExtensionRequiredError struct{ Extension string }

func (e *ExtensionRequiredError) Error() string {
	return "the " + e.Extension + " extension is required"
}

// ErrOperationInProgress answers a repeat while the operation is being
// performed or its outcome is not known. It is never answered as a failure.
var ErrOperationInProgress = errors.New("the operation is being performed")

// ApprovalStore keeps operations. It must be shared by every instance of the
// application, since an approval may come back to another one. Put refuses a
// key that exists (authstate.ErrAlreadyExists), which is the at-most-once lock.
type ApprovalStore interface {
	Put(ctx context.Context, key string, value []byte, expiresAt time.Time) error
	Get(ctx context.Context, key string) ([]byte, error)
	Take(ctx context.Context, key string) ([]byte, error)
}

var approvalStore atomic.Pointer[ApprovalStore]

// SetApprovalStore installs where operations are kept. The authentication
// plugin installs its state backend. Without one, an operation that needs
// approval refuses agents that would need to approve it.
func SetApprovalStore(store ApprovalStore) {
	if store == nil {
		approvalStore.Store(nil)
		return
	}
	approvalStore.Store(&store)
}

// approvalNow is the clock operations are dated by; tests replace it.
var approvalNow = time.Now

// operationTTL is how long an operation's revision may be approved.
const operationTTL = 10 * time.Minute

// operationRecord is one operation as kept.
type operationRecord struct {
	Tool      string          `json:"tool"`
	ClientID  string          `json:"client_id"`
	User      string          `json:"user"`
	SignedIn  bool            `json:"signed_in"`
	Arguments string          `json:"arguments"` // a hash of the canonical arguments
	Revision  string          `json:"revision"`
	ExpiresAt time.Time       `json:"expires_at"`
	Summary   string          `json:"summary"`
	Terms     json.RawMessage `json:"terms"`
}

// performedRecord is an operation's outcome, kept to answer repeats.
type performedRecord struct {
	Structured json.RawMessage `json:"structured,omitempty"`
	Text       string          `json:"text,omitempty"`
	Next       string          `json:"next,omitempty"`
	Failure    string          `json:"failure,omitempty"`
}

// RunWithApproval runs a tool's call, first asking for approval when the tool
// requires it and the caller is a Personal Agent Protocol session. It returns
// what call returns, an *ApprovalRequiredError, an *ExtensionRequiredError, or
// ErrOperationInProgress.
func RunWithApproval(ctx context.Context, tool Tool, arguments []byte, call func() (ToolOutcome, error)) (ToolOutcome, error) {
	authentication := RequestAuthentication(ctx)
	if !tool.Approval || authentication.Poppy == nil {
		return call()
	}
	poppy := authentication.Poppy
	if poppy.Extensions[OperationsExtension] != OperationsExtensionVersion {
		return ToolOutcome{}, &ExtensionRequiredError{Extension: OperationsExtension}
	}
	storeRef := approvalStore.Load()
	if storeRef == nil {
		return ToolOutcome{}, ToolFailure("this site cannot record approvals right now")
	}
	store := *storeRef
	caller := operationRecord{Tool: tool.Name, ClientID: poppy.ClientID, SignedIn: authentication.Authenticated}
	if authentication.Authenticated {
		caller.User = authentication.Subject
	} else {
		caller.User = poppy.ClientID + "#" + poppy.UserID
	}
	terms, hash, err := canonicalArguments(arguments)
	if err != nil {
		return ToolOutcome{}, &ArgumentError{Err: err}
	}
	caller.Arguments, caller.Terms = hash, terms
	caller.Summary = tool.Title
	if caller.Summary == "" {
		caller.Summary = tool.Name
	}

	approval, approved := ApprovalOf(ctx)
	if !approved {
		return ToolOutcome{}, newOperation(ctx, store, randomID("op"), caller)
	}
	raw, err := store.Get(ctx, "operation:"+approval.OperationID)
	var record operationRecord
	if err != nil || json.Unmarshal(raw, &record) != nil ||
		record.Tool != caller.Tool || record.ClientID != caller.ClientID || record.User != caller.User || record.SignedIn != caller.SignedIn {
		// Unknown, or approvable only by another agent, User or sign-in
		// state: what this caller may do is a new operation.
		return ToolOutcome{}, newOperation(ctx, store, randomID("op"), caller)
	}
	if outcome, done, err := performed(ctx, store, approval.OperationID); done {
		return outcome, err
	}
	if record.Revision != approval.Revision || !approvalNow().Before(record.ExpiresAt) || record.Arguments != caller.Arguments {
		// Not what was approved, or too late: the same operation again,
		// with a new revision, and nothing performed.
		_, _ = store.Take(ctx, "operation:"+approval.OperationID)
		return ToolOutcome{}, newOperation(ctx, store, approval.OperationID, caller)
	}
	// The lock: only the request that places it performs the operation.
	keep := record.ExpiresAt.Add(24 * time.Hour)
	if err := store.Put(ctx, "performing:"+approval.OperationID, []byte(`{}`), keep); err != nil {
		if outcome, done, err := performed(ctx, store, approval.OperationID); done {
			return outcome, err
		}
		return ToolOutcome{}, ErrOperationInProgress
	}
	outcome, err := call()
	result := performedRecord{Structured: outcome.Structured, Text: outcome.Text, Next: outcome.Next}
	if err != nil {
		message, ok := ToolFailureMessage(err)
		if !ok {
			// The outcome is not known; the lock stays, and a repeat is
			// told the operation is in progress, never that it failed.
			return ToolOutcome{}, err
		}
		result = performedRecord{Failure: message}
	}
	encoded, _ := json.Marshal(result)
	_ = store.Put(ctx, "performed:"+approval.OperationID, encoded, keep)
	return outcome, err
}

// performed returns a performed operation's recorded outcome.
func performed(ctx context.Context, store ApprovalStore, id string) (ToolOutcome, bool, error) {
	raw, err := store.Get(ctx, "performed:"+id)
	if err != nil {
		return ToolOutcome{}, false, nil
	}
	var result performedRecord
	if json.Unmarshal(raw, &result) != nil {
		return ToolOutcome{}, false, nil
	}
	if result.Failure != "" {
		return ToolOutcome{}, true, ToolFailure(result.Failure)
	}
	return ToolOutcome{Structured: result.Structured, Text: result.Text, Next: result.Next}, true, nil
}

// newOperation keeps an operation, under a new revision, and refuses with it.
func newOperation(ctx context.Context, store ApprovalStore, id string, record operationRecord) error {
	record.ExpiresAt = approvalNow().Add(operationTTL).Truncate(time.Second)
	record.Revision = strconv.FormatInt(record.ExpiresAt.Unix(), 10) + "-" + randomID("r")
	encoded, _ := json.Marshal(record)
	if err := store.Put(ctx, "operation:"+id, encoded, record.ExpiresAt.Add(24*time.Hour)); err != nil {
		return ToolFailure("this site cannot record approvals right now")
	}
	return &ApprovalRequiredError{Operation: Operation{
		OperationID: id, Revision: record.Revision, Summary: record.Summary,
		Terms: record.Terms, ExpiresAt: record.ExpiresAt.Format(time.RFC3339),
	}}
}

// canonicalArguments is the arguments as an object with sorted keys, and its
// hash, so two requests that mean the same compare equal.
func canonicalArguments(arguments []byte) (json.RawMessage, string, error) {
	var value map[string]any
	if len(arguments) == 0 {
		arguments = []byte(`{}`)
	}
	if err := json.Unmarshal(arguments, &value); err != nil {
		return nil, "", errors.New("arguments must be a JSON object")
	}
	if value == nil {
		value = map[string]any{}
	}
	canonical, err := json.Marshal(value)
	if err != nil {
		return nil, "", err
	}
	digest := sha256.Sum256(canonical)
	return canonical, base64.RawURLEncoding.EncodeToString(digest[:]), nil
}

func randomID(prefix string) string {
	return prefix + "_" + newOpaqueID()
}

// newOpaqueID is 128 random bits, base64url: an unguessable operation ID or
// revision, in the characters the protocol allows.
func newOpaqueID() string {
	random := make([]byte, 16)
	_, _ = rand.Read(random)
	return base64.RawURLEncoding.EncodeToString(random)
}
