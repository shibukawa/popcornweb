package pwmcp

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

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

// approvalFromHeader reads Poppy-Approval, a Structured Field Dictionary
// (RFC 9651) of strings and one integer.
func approvalFromHeader(header string) (pwruntime.Approval, bool) {
	var approval pwruntime.Approval
	for _, member := range splitTopLevel(header, ',') {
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

// splitTopLevel splits on a separator outside quoted strings.
func splitTopLevel(value string, separator rune) []string {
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
