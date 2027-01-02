package pwruntime

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strconv"
	"time"
)

// An operation asks the person from inside its function, and the framework
// delivers the question to whoever is calling: an MCP client's elicitation,
// the site's confirmation page for a client that has none, or a browser that
// submitted a page's form. See docs/design/inquiry.md.
//
// An answered call runs the function again from the start. A question already
// answered returns its answer at once, so the function reaches the next one,
// or its side effects. Nothing before the first question may change anything.
//
// What was asked and answered is kept in the approval store, bound to the
// tool, its arguments and the signed-in account, for inquiryTTL. A confirmed
// call is performed once: the first accepted Confirm consumes the record.

// Confirmation is what Confirm asks the person to agree to.
type Confirmation struct {
	// Summary is the one line the person reads, such as "Close auction
	// room 3".
	Summary string
	// Detail says what will happen, such as who wins. It may be empty.
	Detail string
	// InBrowser requires the person to answer on the site's own
	// confirmation page. An MCP client's elicitation is not used, because the
	// site cannot tell whether a person or the client answered it. Use it for
	// money and for what cannot be undone.
	InBrowser bool
}

// Inquiry is a question waiting for an answer.
type Inquiry struct {
	// ID is the record the answers are kept under. An MCP client carries it
	// as requestState, and the confirmation page is at InquiryPath + ID.
	ID string `json:"id"`
	// Key names the question within the call, as an MCP input request does.
	Key       string `json:"key"`
	Kind      string `json:"kind"`
	Summary   string `json:"summary"`
	Detail    string `json:"detail,omitempty"`
	InBrowser bool   `json:"in_browser,omitempty"`
}

// InquiryPath is where the confirmation page of an inquiry is served, beside
// the direct entries /_r/ and /_tool/ and behind the same sign-in.
const InquiryPath = "/_inquiry/"

// InquiryKindConfirm is the kind Confirm asks.
const InquiryKindConfirm = "confirm"

// Ways an answer arrives.
const (
	// InquiryViaElicitation is an MCP client's answer to an elicitation.
	InquiryViaElicitation = "elicitation"
	// InquiryViaPage is the person's answer on the confirmation page.
	InquiryViaPage = "page"
)

// InquiryPendingError reports that the call stopped at a question. The
// transport turns it into what its caller can answer; the operation returns it
// unchanged.
type InquiryPendingError struct {
	Inquiry Inquiry
}

func (e *InquiryPendingError) Error() string {
	return "waiting for the person to answer: " + e.Inquiry.Summary
}

// ErrInquiryPending is what every InquiryPendingError matches with errors.Is.
var ErrInquiryPending = errors.New("pw: waiting for the person's answer")

func (e *InquiryPendingError) Is(target error) bool { return target == ErrInquiryPending }

// ErrDeclined is what a declined Confirm matches. Its message is the tool's
// failure, so the caller reads that the person said no.
var ErrDeclined = errors.New("pw: the person declined")

// ErrInquiryUsed is what a Confirm matches whose confirmation already ran the
// operation once.
var ErrInquiryUsed = errors.New("pw: this confirmation was already used")

type inquiryFailure struct {
	toolFailure
	sentinel error
}

func (e *inquiryFailure) Is(target error) bool { return target == e.sentinel }
func (e *inquiryFailure) Unwrap() error        { return &e.toolFailure }

func failInquiry(sentinel error, message string) error {
	return &inquiryFailure{toolFailure: toolFailure{message}, sentinel: sentinel}
}

// inquiryTTL is how long a question waits for its answer.
const inquiryTTL = 10 * time.Minute

// InquiryInput is what a request brings to its inquiries: the record it
// continues, the answers it carries, and how they arrived.
type InquiryInput struct {
	// State is the record an MCP client echoes as requestState, or empty.
	State string
	// Responses are answers by question key: accept, decline or cancel.
	Responses map[string]string
	// Via is how Responses arrived.
	Via string
	// Form is true when the caller can answer a form elicitation in the
	// request's own reply, which is what lets a question reach it without the
	// confirmation page.
	Form bool
	// Return is the page a browser's form came from, set when the caller is
	// a browser. Its confirmation page performs the operation and returns
	// there.
	Return string
}

type inquiryRunKey struct{}

// WithInquiry prepares a request's tool call to ask and to be answered.
func WithInquiry(ctx context.Context, input InquiryInput) context.Context {
	return context.WithValue(ctx, inquiryRunKey{}, &inquiryRun{input: input})
}

// WithFormInquiry prepares a page's form submission: a question is answered
// on the confirmation page, which then performs the operation and returns to
// returnPath.
func WithFormInquiry(ctx context.Context, returnPath string) context.Context {
	if !LocalPath(returnPath) {
		returnPath = "/"
	}
	return WithInquiry(ctx, InquiryInput{Via: InquiryViaPage, Return: returnPath})
}

func inquiryReturn(ctx context.Context) string {
	run, _ := ctx.Value(inquiryRunKey{}).(*inquiryRun)
	if run == nil {
		return ""
	}
	return run.input.Return
}

// InquiryCanAnswerInline reports whether an inquiry may be put to the caller
// of ctx in its reply, rather than through the confirmation page.
func InquiryCanAnswerInline(ctx context.Context, inquiry Inquiry) bool {
	run, _ := ctx.Value(inquiryRunKey{}).(*inquiryRun)
	return run != nil && run.input.Form && !inquiry.InBrowser
}

// inquiryRun is one call's inquiries: the record it continues and how far the
// function has got through its questions.
type inquiryRun struct {
	input  InquiryInput
	record *inquiryRecord
	store  ApprovalStore
	next   int
	// consumed is set once the record was taken for the first accepted
	// confirmation, so a second Confirm in the same call does not take it
	// again.
	consumed bool
	// pending is the question the call stopped at.
	pending *Inquiry
}

// inquiryRecord is what is kept of one call's questions and answers.
type inquiryRecord struct {
	ID        string                   `json:"id"`
	Tool      string                   `json:"tool"`
	Arguments json.RawMessage          `json:"arguments"`
	Hash      string                   `json:"hash"`
	Principal string                   `json:"principal"`
	Questions map[string]Inquiry       `json:"questions"`
	Answers   map[string]inquiryAnswer `json:"answers"`
	Return    string                   `json:"return,omitempty"`
	ExpiresAt time.Time                `json:"expires_at"`
}

type inquiryAnswer struct {
	Question string `json:"question"`
	Accepted bool   `json:"accepted"`
	Via      string `json:"via"`
}

func inquiryKey(id string) string { return "inquiry:" + id }

// inquiryIndex finds the record of the same call by the same account, which
// is how a client with no requestState, whose person answered on the
// confirmation page, continues by calling again.
func inquiryIndex(principal, tool, hash string) string {
	sum := sha256.Sum256([]byte(principal + "\x00" + tool + "\x00" + hash))
	return "inquiry-call:" + base64.RawURLEncoding.EncodeToString(sum[:])
}

func questionHash(kind, summary, detail string) string {
	sum := sha256.Sum256([]byte(kind + "\x00" + summary + "\x00" + detail))
	return base64.RawURLEncoding.EncodeToString(sum[:16])
}

// begin finds the record this call continues and applies the answers the
// request carries. A record for another tool, other arguments or another
// account is not this call's, and the call starts afresh.
func (run *inquiryRun) begin(ctx context.Context, tool Tool, arguments []byte) {
	storeRef := approvalStore.Load()
	if storeRef == nil {
		return
	}
	run.store = *storeRef
	_, hash, err := canonicalArguments(arguments)
	if err != nil {
		return
	}
	principal := RequestAuthentication(ctx).Subject
	fresh := &inquiryRecord{Tool: tool.Name, Arguments: append(json.RawMessage(nil), arguments...), Hash: hash,
		Principal: principal, Questions: map[string]Inquiry{}, Answers: map[string]inquiryAnswer{}, Return: run.input.Return}
	id := run.input.State
	if id == "" && principal != "" {
		if raw, err := run.store.Get(ctx, inquiryIndex(principal, tool.Name, hash)); err == nil {
			id = string(raw)
		}
	}
	run.record = fresh
	if id == "" {
		return
	}
	raw, err := run.store.Get(ctx, inquiryKey(id))
	var kept inquiryRecord
	if err != nil || json.Unmarshal(raw, &kept) != nil || kept.Tool != tool.Name || kept.Hash != hash ||
		kept.Principal != principal || !approvalNow().Before(kept.ExpiresAt) {
		return
	}
	if kept.Questions == nil {
		kept.Questions = map[string]Inquiry{}
	}
	if kept.Answers == nil {
		kept.Answers = map[string]inquiryAnswer{}
	}
	if run.input.Return != "" {
		kept.Return = run.input.Return
	}
	for key, action := range run.input.Responses {
		question, asked := kept.Questions[key]
		if !asked || (question.InBrowser && run.input.Via != InquiryViaPage) {
			continue
		}
		kept.Answers[key] = inquiryAnswer{Question: questionHash(question.Kind, question.Summary, question.Detail),
			Accepted: action == "accept", Via: run.input.Via}
	}
	run.record = &kept
}

// finish keeps the record when the call stopped at a question, and names it
// in the error.
func (run *inquiryRun) finish(ctx context.Context, err error) error {
	var pending *InquiryPendingError
	if !errors.As(err, &pending) || run.record == nil || run.store == nil {
		return err
	}
	record := run.record
	if record.ID == "" {
		record.ID = randomID("iq")
	}
	pending.Inquiry.ID = record.ID
	record.Questions[pending.Inquiry.Key] = pending.Inquiry
	record.ExpiresAt = approvalNow().Add(inquiryTTL).Truncate(time.Second)
	if putErr := keepInquiry(ctx, run.store, record); putErr != nil {
		return ToolFailure("this site cannot record confirmations right now")
	}
	return err
}

// keepInquiry writes a record and its index. The shared stores refuse to
// overwrite a key, so an updated record replaces the one kept before.
func keepInquiry(ctx context.Context, store ApprovalStore, record *inquiryRecord) error {
	encoded, _ := json.Marshal(record)
	_, _ = store.Take(ctx, inquiryKey(record.ID))
	if err := store.Put(ctx, inquiryKey(record.ID), encoded, record.ExpiresAt); err != nil {
		return err
	}
	if record.Principal != "" {
		index := inquiryIndex(record.Principal, record.Tool, record.Hash)
		_, _ = store.Take(ctx, index)
		_ = store.Put(ctx, index, []byte(record.ID), record.ExpiresAt)
	}
	return nil
}

// Confirm asks the person to agree before the operation goes on. It returns
// nil once they have, an error matching ErrDeclined when they said no, and
// otherwise an *InquiryPendingError the operation returns unchanged, which
// the framework turns into the question its caller can answer.
//
// It fails closed: with no way to keep the question, or outside a tool call,
// it refuses rather than let the operation run unconfirmed.
func Confirm(ctx context.Context, confirmation Confirmation) error {
	run, _ := ctx.Value(inquiryRunKey{}).(*inquiryRun)
	if run == nil {
		return ToolFailure("this operation asks for confirmation, which only a tool call can carry")
	}
	if run.record == nil {
		return ToolFailure("this site cannot record confirmations right now")
	}
	key := "q" + strconv.Itoa(run.next)
	run.next++
	hash := questionHash(InquiryKindConfirm, confirmation.Summary, confirmation.Detail)
	if answer, ok := run.record.Answers[key]; ok && answer.Question == hash &&
		(!confirmation.InBrowser || answer.Via == InquiryViaPage) {
		if !answer.Accepted {
			return failInquiry(ErrDeclined, "The person declined: "+confirmation.Summary+".")
		}
		if !run.consumed && run.record.ID != "" {
			// Performed once: whoever takes the record first proceeds, and a
			// repeat of the same answer finds nothing to take.
			if _, err := run.store.Take(ctx, inquiryKey(run.record.ID)); err != nil {
				return failInquiry(ErrInquiryUsed, "This confirmation was already used. Call again to ask anew.")
			}
			if run.record.Principal != "" {
				_, _ = run.store.Take(ctx, inquiryIndex(run.record.Principal, run.record.Tool, run.record.Hash))
			}
			run.consumed = true
		}
		return nil
	}
	return &InquiryPendingError{Inquiry: Inquiry{Key: key, Kind: InquiryKindConfirm,
		Summary: confirmation.Summary, Detail: confirmation.Detail, InBrowser: confirmation.InBrowser}}
}

// approvalConfirmation is what Approval asks: the tool's title, and the
// arguments it would be performed with.
func approvalConfirmation(tool Tool, arguments []byte) Confirmation {
	summary := tool.Title
	if summary == "" {
		summary = tool.Name
	}
	terms, _, _ := canonicalArguments(arguments)
	detail := ""
	if len(terms) > 0 && string(terms) != "{}" {
		detail = "With " + string(terms)
	}
	return Confirmation{Summary: summary, Detail: detail}
}

// runInquiring runs call with ctx's inquiries: continuing the record the
// request names, and keeping it when the call stops at a question.
func runInquiring(ctx context.Context, tool Tool, arguments []byte, call func() (ToolOutcome, error)) (ToolOutcome, error) {
	run, _ := ctx.Value(inquiryRunKey{}).(*inquiryRun)
	if run == nil {
		return call()
	}
	run.begin(ctx, tool, arguments)
	outcome, err := call()
	return outcome, run.finish(ctx, err)
}

// PendingInquiry is a question an inquiry page shows: the record's question
// still waiting for its answer, with the operation it belongs to.
type PendingInquiry struct {
	Inquiry
	Tool string
	// Browser is true when a browser's form asked it, so answering performs
	// the operation and returns to the page.
	Browser bool
	Return  string
}

// ErrInquiryNotFound is what an inquiry page reports for a record that is
// gone, expired, or another account's.
var ErrInquiryNotFound = errors.New("pw: no such question")

// LookupInquiry returns the first unanswered question of a record, for the
// signed-in account that asked it.
func LookupInquiry(ctx context.Context, id string) (PendingInquiry, error) {
	record, err := loadInquiry(ctx, id)
	if err != nil {
		return PendingInquiry{}, err
	}
	for index := 0; ; index++ {
		key := "q" + strconv.Itoa(index)
		question, asked := record.Questions[key]
		if !asked {
			return PendingInquiry{}, ErrInquiryNotFound
		}
		if _, answered := record.Answers[key]; !answered {
			return PendingInquiry{Inquiry: question, Tool: record.Tool, Browser: record.Return != "", Return: record.Return}, nil
		}
	}
}

func loadInquiry(ctx context.Context, id string) (*inquiryRecord, error) {
	storeRef := approvalStore.Load()
	principal := RequestAuthentication(ctx).Subject
	if storeRef == nil || id == "" || principal == "" {
		return nil, ErrInquiryNotFound
	}
	raw, err := (*storeRef).Get(ctx, inquiryKey(id))
	var record inquiryRecord
	if err != nil || json.Unmarshal(raw, &record) != nil || record.Principal != principal || !approvalNow().Before(record.ExpiresAt) {
		return nil, ErrInquiryNotFound
	}
	return &record, nil
}

// AnswerInquiry records the signed-in person's answer to a question on the
// confirmation page. When a browser's form asked it, the operation is
// performed now, on this same session, and the location to return to is
// returned; otherwise the caller that asked finds the answer when it calls
// again, and the location is empty.
func AnswerInquiry(ctx context.Context, set *CapabilitySet, id, key string, accept bool) (string, error) {
	record, err := loadInquiry(ctx, id)
	if err != nil {
		return "", err
	}
	question, asked := record.Questions[key]
	if !asked {
		return "", ErrInquiryNotFound
	}
	if record.Return == "" {
		record.Answers[key] = inquiryAnswer{Question: questionHash(question.Kind, question.Summary, question.Detail), Accepted: accept, Via: InquiryViaPage}
		if err := keepInquiry(ctx, *approvalStore.Load(), record); err != nil {
			return "", ToolFailure("this site cannot record confirmations right now")
		}
		return "", nil
	}
	if !accept {
		_, _ = (*approvalStore.Load()).Take(ctx, inquiryKey(id))
		return record.Return, nil
	}
	if set == nil {
		set = DefaultCapabilities
	}
	tool, ok := set.Tool(record.Tool)
	if !ok {
		return "", ErrInquiryNotFound
	}
	ctx = WithInquiry(ctx, InquiryInput{State: id, Responses: map[string]string{key: "accept"}, Via: InquiryViaPage, Return: record.Return})
	outcome, err := RunWithApproval(ctx, tool, record.Arguments, func() (ToolOutcome, error) { return tool.Call(ctx, record.Arguments) })
	var pending *InquiryPendingError
	if errors.As(err, &pending) {
		// The operation asks something more; the page shows it next.
		return InquiryPath + pending.Inquiry.ID, nil
	}
	if err != nil {
		return "", err
	}
	if outcome.Next != "" && LocalPath(outcome.Next) {
		return outcome.Next, nil
	}
	return record.Return, nil
}
