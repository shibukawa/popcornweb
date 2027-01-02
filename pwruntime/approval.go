package pwruntime

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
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
	// Browser is true for a request from a browser the agent joined to the
	// Session, rather than from the agent itself. Its approvals reach the
	// site through the operations endpoint, never through the browser.
	Browser bool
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

// ApprovalRequiredError refuses an operation until it is approved. For a
// joined browser, SessionID and Reference are what the Poppy-Operation header
// tells the agent: the Session, and what to send to the operations endpoint.
type ApprovalRequiredError struct {
	Operation Operation
	SessionID string
	Reference string
}

// PoppyOperationHeader is the Poppy-Operation value of a browser's refusal,
// or "" for an agent's own request, whose refusal carries the operation.
func (e *ApprovalRequiredError) PoppyOperationHeader() string {
	if e.Reference == "" {
		return ""
	}
	return `sid=` + strconv.Quote(e.SessionID) + `, ref=` + strconv.Quote(e.Reference)
}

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
	Tool     string `json:"tool"`
	ClientID string `json:"client_id"`
	User     string `json:"user"`
	// Agent is the agent's User at this site, which is who may fetch and
	// approve a browser's operation at the operations endpoint.
	Agent     string          `json:"agent"`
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
		if tool.Approval {
			// Every caller the Operations extension does not reach is asked
			// through Confirm, before the function, so an operation that
			// declares Approval never runs unconfirmed.
			function := call
			call = func() (ToolOutcome, error) {
				if err := Confirm(ctx, approvalConfirmation(tool, arguments)); err != nil {
					return ToolOutcome{}, err
				}
				return function()
			}
		}
		return runInquiring(ctx, tool, arguments, call)
	}
	// A Confirm inside the function still reaches the agent's person.
	function := call
	call = func() (ToolOutcome, error) { return runInquiring(ctx, tool, arguments, function) }
	poppy := authentication.Poppy
	if poppy.Extensions[OperationsExtension] != OperationsExtensionVersion {
		return ToolOutcome{}, &ExtensionRequiredError{Extension: OperationsExtension}
	}
	storeRef := approvalStore.Load()
	if storeRef == nil {
		return ToolOutcome{}, ToolFailure("this site cannot record approvals right now")
	}
	store := *storeRef
	caller := operationRecord{Tool: tool.Name, ClientID: poppy.ClientID, SignedIn: authentication.Authenticated,
		Agent: poppy.ClientID + "#" + poppy.UserID}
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
	if poppy.Browser {
		// A browser carries no approval: the agent recorded it at the
		// operations endpoint, for the operation this same request was
		// refused with before.
		return runInBrowser(ctx, store, *poppy, caller, call)
	}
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
	return perform(ctx, store, approval.OperationID, record, call)
}

// perform runs an approved operation at most once and records its outcome.
func perform(ctx context.Context, store ApprovalStore, id string, record operationRecord, call func() (ToolOutcome, error)) (ToolOutcome, error) {
	// The lock: only the request that places it performs the operation.
	keep := record.ExpiresAt.Add(24 * time.Hour)
	if err := store.Put(ctx, "performing:"+id, []byte(`{}`), keep); err != nil {
		if outcome, done, err := performed(ctx, store, id); done {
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
	_ = store.Put(ctx, "performed:"+id, encoded, keep)
	return outcome, err
}

// runInBrowser is RunWithApproval for a joined browser. The same request,
// made again, finds the operation it was refused with through an index of
// who asked for what; an approval the agent recorded for it is used once.
func runInBrowser(ctx context.Context, store ApprovalStore, poppy PoppySession, caller operationRecord, call func() (ToolOutcome, error)) (ToolOutcome, error) {
	index := "pending:" + requestKey(caller)
	if raw, err := store.Get(ctx, index); err == nil {
		id := string(raw)
		var record operationRecord
		if encoded, err := store.Get(ctx, "operation:"+id); err == nil && json.Unmarshal(encoded, &record) == nil {
			if encoded, err := store.Take(ctx, "approved:"+id); err == nil {
				var approval Approval
				if json.Unmarshal(encoded, &approval) == nil && approval.Revision == record.Revision &&
					approvalNow().Before(record.ExpiresAt) && record.Arguments == caller.Arguments {
					_, _ = store.Take(ctx, index)
					return perform(ctx, store, id, record, call)
				}
			}
			if approvalNow().Before(record.ExpiresAt) {
				// Not approved yet: the same operation, so what the agent
				// is showing the person stays what is asked for.
				return ToolOutcome{}, browserRefusal(record, id, poppy)
			}
		}
		_, _ = store.Take(ctx, index)
	}
	id := randomID("op")
	err := newOperation(ctx, store, id, caller)
	var refusal *ApprovalRequiredError
	if !errors.As(err, &refusal) {
		return ToolOutcome{}, err
	}
	_ = store.Put(ctx, index, []byte(id), approvalNow().Add(operationTTL))
	refusal.SessionID, refusal.Reference = poppy.SessionID, id+"."+refusal.Operation.Revision
	return ToolOutcome{}, refusal
}

func browserRefusal(record operationRecord, id string, poppy PoppySession) *ApprovalRequiredError {
	return &ApprovalRequiredError{Operation: record.operation(id), SessionID: poppy.SessionID, Reference: id + "." + record.Revision}
}

func (record operationRecord) operation(id string) Operation {
	return Operation{OperationID: id, Revision: record.Revision, Summary: record.Summary,
		Terms: record.Terms, ExpiresAt: record.ExpiresAt.Format(time.RFC3339)}
}

// requestKey names what a caller asked for, so a repeat finds it.
func requestKey(record operationRecord) string {
	encoded, _ := json.Marshal([]any{record.Tool, record.ClientID, record.User, record.SignedIn, record.Arguments})
	digest := sha256.Sum256(encoded)
	return base64.RawURLEncoding.EncodeToString(digest[:])
}

// The states of a browser's operation the operations endpoint reports once
// it is approved.
const (
	OperationApproved   = "approved"
	OperationPerforming = "performing"
	OperationPerformed  = "performed"
)

// ErrUnknownOperation answers a reference that names no operation the
// Session may see.
var ErrUnknownOperation = errors.New("invalid_request")

// WebsiteOperation is the operations endpoint's work for one reference a
// browser's refusal carried. Without an approval it returns the operation
// (as an *ApprovalRequiredError) or, once approved, its state. With one, it
// records the approval for the browser's next request and returns "". A
// reference to another agent's operation is ErrUnknownOperation, and an
// account's operation asked about without its account is a sign-in refusal.
func WebsiteOperation(ctx context.Context, reference string, approval *Approval) (string, error) {
	authentication := RequestAuthentication(ctx)
	storeRef := approvalStore.Load()
	if authentication.Poppy == nil || storeRef == nil {
		return "", ErrUnknownOperation
	}
	store := *storeRef
	poppy := authentication.Poppy
	id, _, ok := strings.Cut(reference, ".")
	if !ok || id == "" {
		return "", ErrUnknownOperation
	}
	raw, err := store.Get(ctx, "operation:"+id)
	var record operationRecord
	if err != nil || json.Unmarshal(raw, &record) != nil ||
		record.ClientID != poppy.ClientID || record.Agent != poppy.ClientID+"#"+poppy.UserID {
		return "", ErrUnknownOperation
	}
	if record.SignedIn {
		if !authentication.Authenticated {
			return "", &AuthorizationError{Reason: DenialSignIn, Err: errors.New("the operation is an account's")}
		}
		if authentication.Subject != record.User {
			return "", ErrUnknownOperation
		}
	}
	for _, state := range []string{OperationPerformed, OperationPerforming, OperationApproved} {
		if _, err := store.Get(ctx, state+":"+id); err == nil {
			return state, nil
		}
	}
	if approval == nil || !approvalNow().Before(record.ExpiresAt) ||
		approval.OperationID != id || approval.Revision != record.Revision {
		return "", &ApprovalRequiredError{Operation: record.operation(id)}
	}
	encoded, _ := json.Marshal(approval)
	if err := store.Put(ctx, "approved:"+id, encoded, record.ExpiresAt); err != nil {
		if _, err := store.Get(ctx, "approved:"+id); err == nil {
			return OperationApproved, nil
		}
		return "", ToolFailure("this site cannot record approvals right now")
	}
	return "", nil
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
	return &ApprovalRequiredError{Operation: record.operation(id)}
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

// ParseApprovalHeader reads Poppy-Approval, a Structured Field Dictionary
// (RFC 9651) of strings and one integer.
func ParseApprovalHeader(header string) (Approval, bool) {
	var approval Approval
	for _, member := range splitDictionary(header, ',') {
		key, value, found := strings.Cut(strings.TrimSpace(member), "=")
		if !found {
			continue
		}
		text := strings.TrimSpace(value)
		if unquoted, err := strconv.Unquote(text); err == nil {
			text = unquoted
		}
		switch strings.TrimSpace(key) {
		case "operation_id":
			approval.OperationID = text
		case "revision":
			approval.Revision = text
		case "approver":
			approval.Approver = text
		case "approved_at":
			approval.ApprovedAt, _ = strconv.ParseInt(text, 10, 64)
		case "input_type":
			approval.InputType = text
		case "reference":
			approval.Reference = text
		}
	}
	return approval, approval.OperationID != "" && approval.Revision != ""
}

// splitDictionary splits on a separator outside quoted strings.
func splitDictionary(value string, separator rune) []string {
	var parts []string
	var current strings.Builder
	quoted, escaped := false, false
	for _, r := range value {
		switch {
		case escaped:
			escaped = false
		case r == '\\' && quoted:
			escaped = true
		case r == '"':
			quoted = !quoted
		case r == separator && !quoted:
			parts = append(parts, current.String())
			current.Reset()
			continue
		}
		current.WriteRune(r)
	}
	return append(parts, current.String())
}

// PoppyWebsite is where a site serves the website side of the Personal Agent
// Protocol: the endpoint an agent joins its browser to a Session at, and the
// operations endpoint it fetches and approves a browser's operations at.
type PoppyWebsite struct {
	BrowserSessionPath string
	OperationsPath     string
}

var poppyWebsite atomic.Pointer[PoppyWebsite]

// SetPoppyWebsite records the website endpoints, or that there are none. The
// authentication plugin sets them when it keeps browser sessions.
func SetPoppyWebsite(website *PoppyWebsite) { poppyWebsite.Store(website) }

// PoppyWebsiteEndpoints returns the website endpoints, when they are served.
func PoppyWebsiteEndpoints() (PoppyWebsite, bool) {
	website := poppyWebsite.Load()
	if website == nil {
		return PoppyWebsite{}, false
	}
	return *website, true
}
