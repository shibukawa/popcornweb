package pwmcp

import (
	"context"
	"encoding/json"
	"errors"
	"html"
	"net/http"
	"net/url"
	"strings"

	"github.com/shibukawa/popcornweb/pwruntime"
)

// inquiryResult answers a call that stopped at a question.
//
// A client that declared form elicitation on this request, over this
// revision, is asked in the reply itself (MRTR): an input_required result
// whose requestState names the kept record, which the client echoes on its
// retry with the answer. Any other client is told where the person answers:
// the site's confirmation page, opened while signed in, after which calling
// again with the same arguments continues. Either way nothing has run, so an
// operation that needs a person never proceeds without one.
func (m *mounted) inquiryResult(ctx context.Context, inquiry pwruntime.Inquiry) (json.RawMessage, error) {
	if pwruntime.InquiryCanAnswerInline(ctx, inquiry) {
		message := inquiry.Summary
		if inquiry.Detail != "" {
			message += "\n\n" + inquiry.Detail
		}
		return json.Marshal(map[string]any{
			"resultType": ResultInputRequired,
			"inputRequests": map[string]any{
				inquiry.Key: map[string]any{
					"method": "elicitation/create",
					"params": map[string]any{
						"mode":    "form",
						"message": message + "\n\nAccept to go ahead, or decline to stop.",
						// An approval asks for nothing but the answer.
						"requestedSchema": map[string]any{"type": "object", "properties": map[string]any{}},
					},
				},
			},
			"requestState": inquiry.ID,
		})
	}
	if pwruntime.RequestAuthentication(ctx).Subject == "" || m.options.InquiryBase == "" {
		return toolError("This needs a signed-in person's confirmation (" + inquiry.Summary +
			"), which this client cannot ask for. Sign in, then call again.")
	}
	page := m.options.InquiryBase + inquiry.ID
	structured, _ := json.Marshal(map[string]any{"inquiry": map[string]any{
		"url": page, "kind": inquiry.Kind, "summary": inquiry.Summary, "detail": inquiry.Detail,
	}})
	return json.Marshal(callToolResult{
		Content: []textContent{{"text", "This needs the person's confirmation first: " + inquiry.Summary +
			". Ask them to open " + page + " while signed in to this site and answer there, then call this tool again with the same arguments."}},
		StructuredContent: structured, IsError: true, CacheScope: CachePrivate,
	})
}

// IsInquiryPath reports whether path is a confirmation page.
func IsInquiryPath(path string) bool { return strings.HasPrefix(path, pwruntime.InquiryPath) }

// serveInquiry answers the confirmation page: the question for the signed-in
// person who was asked it, and their answer.
//
// The answer is a form post from this page, so it must name this site as its
// Origin; a page elsewhere cannot answer for the person. When a browser's
// form asked, answering performs the operation and returns to that page.
// Otherwise the agent that asked finds the answer when it calls again.
func (e *Endpoint) serveInquiry(ctx context.Context, request DirectRequest) Response {
	id := strings.TrimPrefix(request.Path, pwruntime.InquiryPath)
	if id == "" || strings.Contains(id, "/") {
		return inquiryPage(http.StatusNotFound, "Nothing to answer", "<p>This question does not exist.</p>")
	}
	if pwruntime.RequestAuthentication(ctx).Subject == "" {
		signIn := pwruntime.SignInURL(request.Path)
		body := "<p>Sign in to this site as the person who was asked, then answer here.</p>"
		if signIn != "" {
			body += `<p><a href="` + html.EscapeString(signIn) + `">Sign in</a></p>`
		}
		return inquiryPage(http.StatusUnauthorized, "Sign in to answer", body)
	}
	switch request.Method {
	case http.MethodGet, http.MethodHead:
		pending, err := pwruntime.LookupInquiry(ctx, id)
		if err != nil {
			return inquiryPage(http.StatusNotFound, "Nothing to answer",
				"<p>This question was answered already, has expired, or was put to someone else.</p>")
		}
		action := html.EscapeString(pwruntime.InquiryPath + id)
		key := html.EscapeString(pending.Key)
		body := "<p class=\"summary\">" + html.EscapeString(pending.Summary) + "</p>"
		if pending.Detail != "" {
			body += "<p class=\"detail\">" + html.EscapeString(pending.Detail) + "</p>"
		}
		body += `<form method="post" action="` + action + `"><input type="hidden" name="key" value="` + key + `">` +
			`<button type="submit" name="answer" value="accept">Confirm</button> ` +
			`<button type="submit" name="answer" value="decline">Decline</button></form>`
		return inquiryPage(http.StatusOK, "Confirm", body)
	case http.MethodPost:
		if request.Header == nil || !sameOrigin(request.Header("Origin"), e.origin) {
			return problemResponse(pwruntime.Forbidden(pwruntime.Problem{Code: "cross_origin", Message: "an answer must come from this site's own page"}))
		}
		form, err := url.ParseQuery(string(request.Body))
		if err != nil {
			return inquiryPage(http.StatusBadRequest, "Not answered", "<p>The answer could not be read.</p>")
		}
		accept := form.Get("answer") == "accept"
		location, err := pwruntime.AnswerInquiry(ctx, e.set, id, form.Get("key"), accept)
		switch {
		case errors.Is(err, pwruntime.ErrInquiryNotFound):
			return inquiryPage(http.StatusNotFound, "Nothing to answer",
				"<p>This question was answered already, has expired, or was put to someone else.</p>")
		case err != nil:
			if message, ok := pwruntime.ToolFailureMessage(err); ok {
				return inquiryPage(http.StatusUnprocessableEntity, "Not done", "<p>"+html.EscapeString(message)+"</p>")
			}
			return problemResponse(err)
		case location != "":
			return Response{Status: http.StatusSeeOther, Location: location, CacheControl: "no-store"}
		case accept:
			return inquiryPage(http.StatusOK, "Confirmed", "<p>Confirmed. Go back to your agent; it goes ahead when it calls again.</p>")
		default:
			return inquiryPage(http.StatusOK, "Declined", "<p>Declined. Your agent is told when it calls again.</p>")
		}
	}
	return Response{Status: http.StatusMethodNotAllowed, Allow: "GET, HEAD, POST"}
}

// inquiryPage is the framework's own small page. It is not the application's
// layout, because it is reached from outside any page of the application.
func inquiryPage(status int, title, body string) Response {
	document := `<!doctype html><html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">` +
		`<meta name="robots" content="noindex"><title>` + html.EscapeString(title) + `</title>` +
		`<style>body{font-family:system-ui,sans-serif;max-width:32rem;margin:4rem auto;padding:0 1rem;line-height:1.5}` +
		`.summary{font-size:1.25rem;font-weight:700}button{font:inherit;padding:.5rem 1.25rem;margin-right:.5rem}</style>` +
		`</head><body><h1>` + html.EscapeString(title) + `</h1>` + body + `</body></html>`
	return Response{Status: status, ContentType: "text/html; charset=utf-8", CacheControl: "no-store", Body: []byte(document)}
}

// inquiryRequired answers a direct call that stopped at a question: 428 with
// the page the person answers on. A script cannot answer for the person, so
// it is told where they do, and calls again afterwards.
func (e *Endpoint) inquiryRequired(inquiry pwruntime.Inquiry) Response {
	page := e.origin + pwruntime.InquiryPath + inquiry.ID
	body, _ := json.Marshal(map[string]any{
		"type": "about:blank", "title": http.StatusText(http.StatusPreconditionRequired), "status": http.StatusPreconditionRequired,
		"code":    "confirmation_required",
		"detail":  "This needs the person's confirmation first: " + inquiry.Summary + ". They answer at " + page + ", then call again with the same arguments.",
		"inquiry": map[string]any{"url": page, "kind": inquiry.Kind, "summary": inquiry.Summary, "detail": inquiry.Detail},
	})
	return Response{Status: http.StatusPreconditionRequired, ContentType: "application/problem+json", CacheControl: "no-store", Body: body}
}
