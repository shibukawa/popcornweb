package pwmcp

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/shibukawa/popcornweb/pwruntime"
)

// metaApproval is the params._meta member a Personal Agent Protocol agent
// sends an approval in, on the repeated tools/call (Operations extension).
const metaApproval = "personalagentprotocol.org/approval"

// approvalFromMeta reads the approval a tools/call carries.
func approvalFromMeta(params json.RawMessage) (pwruntime.Approval, bool) {
	var envelope struct {
		Meta map[string]json.RawMessage `json:"_meta"`
	}
	if json.Unmarshal(params, &envelope) != nil {
		return pwruntime.Approval{}, false
	}
	raw, ok := envelope.Meta[metaApproval]
	if !ok {
		return pwruntime.Approval{}, false
	}
	var approval pwruntime.Approval
	if json.Unmarshal(raw, &approval) != nil || approval.OperationID == "" {
		return pwruntime.Approval{}, false
	}
	return approval, true
}

// approvalRequiredResult is the tool result that asks for approval: an error
// the model reads, with the operation in structuredContent.
func approvalRequiredResult(operation pwruntime.Operation) (json.RawMessage, error) {
	structured, _ := json.Marshal(map[string]any{"operation": operation})
	summary := operation.Summary
	if summary == "" {
		summary = "this operation"
	}
	return json.Marshal(callToolResult{
		Content:           []textContent{{"text", "This needs the person's approval first: " + summary + "."}},
		StructuredContent: structured, IsError: true, CacheScope: CachePrivate,
	})
}

// approvalResponse answers the direct entry's approval outcomes, as an HTTP
// API of the protocol does, or reports that err is none of them.
func approvalResponse(err error) (Response, bool) {
	var approval *pwruntime.ApprovalRequiredError
	var extension *pwruntime.ExtensionRequiredError
	switch {
	case errors.As(err, &approval):
		body, _ := json.Marshal(map[string]any{"error": "approval_required", "operation": approval.Operation})
		return Response{Status: http.StatusForbidden, ContentType: "application/json", CacheControl: "no-store", Body: body}, true
	case errors.As(err, &extension):
		body, _ := json.Marshal(map[string]string{"error": "extension_required", "extension": extension.Extension})
		return Response{Status: http.StatusForbidden, ContentType: "application/json", CacheControl: "no-store", Body: body}, true
	case errors.Is(err, pwruntime.ErrOperationInProgress):
		return Response{Status: http.StatusServiceUnavailable, ContentType: "application/json", CacheControl: "no-store",
			RetryAfter: "2", Body: []byte(`{"error":"in_progress"}`)}, true
	}
	return Response{}, false
}
