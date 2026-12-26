package pwmcp

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/shibukawa/popcornweb/pwruntime"
)

// An MCP App shows the site's own pages. A tool whose options name a Page is
// advertised to a host with the shell, one ui:// resource for the whole site,
// as its view. Its result then carries the page drawn on the server as HTML,
// in _meta, which the host hands to the shell and keeps from the model. The
// shell injects it, and turns the page's links and forms into calls of two
// app-only tools: RenderPageTool draws another page, and SubmitPageTool runs
// the operation a form names, as the browser's POST of that form would, and
// draws the page that follows.

const (
	// RenderPageTool draws a page for the shell: a link followed inside it.
	RenderPageTool = "popcornweb.page.render"
	// SubmitPageTool runs a page form's operation for the shell, and draws the
	// page the operation names next, or the same page again.
	SubmitPageTool = "popcornweb.page.submit"

	// MetaPagePath and MetaPageHTML are the _meta members of a tool result
	// that carry the page the shell shows: its path on the site, and the page
	// as an HTML fragment.
	MetaPagePath = "popcornweb/path"
	MetaPageHTML = "popcornweb/html"

	// AppMIMEType is the MIME type of an MCP Apps view.
	AppMIMEType = "text/html;profile=mcp-app"
)

//go:embed shell.html
var shellHTML string

// shellURIFor names the shell after the server: ui://<name>/shell, with the
// name reduced to what a URI authority may carry unescaped.
func shellURIFor(name string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(name) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '.':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	host := strings.Trim(b.String(), "-.")
	if host == "" {
		host = "popcornweb"
	}
	return "ui://" + host + "/shell"
}

// originOf is the scheme and host of an absolute URL.
func originOf(base string) string {
	parsed, err := url.Parse(base)
	if err != nil || parsed.Host == "" {
		return ""
	}
	return parsed.Scheme + "://" + parsed.Host
}

// mountPages adds the page tools, when the site registered pages.
func (m *mounted) mountPages(info Implementation) {
	if m.options.Pages == nil {
		return
	}
	m.pages = m.options.Pages
	m.shellURI = shellURIFor(info.Name)
	m.origin = originOf(m.options.ResourceBase)
	for _, op := range []*operation{m.renderPageOperation(), m.submitPageOperation()} {
		if _, taken := m.operations[op.name]; taken {
			panic("pwmcp: the operation " + op.name + " is the name of a framework tool; rename it")
		}
		m.operations[op.name] = op
	}
}

const renderPageSchema = `{"type":"object","properties":{"path":{"type":"string","description":"The page's path on this site, such as /rooms/42."}},"required":["path"],"additionalProperties":false}`

const submitPageSchema = `{"type":"object","properties":{` +
	`"path":{"type":"string","description":"The path of the page the form is on."},` +
	`"operation":{"type":"string","description":"The operation the form names."},` +
	`"fields":{"type":"object","description":"The form's fields, each a string or, for a field given more than once, an array of strings.",` +
	`"additionalProperties":{"anyOf":[{"type":"string"},{"type":"array","items":{"type":"string"}}]}}},` +
	`"required":["path","operation"],"additionalProperties":false}`

func (m *mounted) renderPageOperation() *operation {
	return withDef(&operation{
		name: RenderPageTool, title: "Show a page",
		description: "Draws a page of this site for its MCP App view.",
		inputSchema: renderPageSchema,
		annotations: pwruntime.Annotations{ReadOnly: true, Idempotent: true},
		appOnly:     true, showsPage: true,
		run: func(ctx context.Context, arguments []byte) (pwruntime.ToolOutcome, error) {
			var in struct {
				Path string `json:"path"`
			}
			if err := json.Unmarshal(arguments, &in); err != nil || !pwruntime.LocalPath(in.Path) {
				return pwruntime.ToolOutcome{}, pwruntime.ToolFailure("path must be a path on this site, such as /rooms/42")
			}
			return pwruntime.ToolOutcome{Structured: pathResult(in.Path), Next: in.Path}, nil
		},
	})
}

func (m *mounted) submitPageOperation() *operation {
	return withDef(&operation{
		name: SubmitPageTool, title: "Submit a form",
		description: "Runs the operation a form of this site's page names, for its MCP App view, and draws the page that follows.",
		inputSchema: submitPageSchema,
		appOnly:     true, showsPage: true,
		run: func(ctx context.Context, arguments []byte) (pwruntime.ToolOutcome, error) {
			var in struct {
				Path      string                     `json:"path"`
				Operation string                     `json:"operation"`
				Fields    map[string]json.RawMessage `json:"fields"`
			}
			if err := json.Unmarshal(arguments, &in); err != nil || !pwruntime.LocalPath(in.Path) {
				return pwruntime.ToolOutcome{}, pwruntime.ToolFailure("path must be a path on this site, and fields an object of strings")
			}
			values, err := formValues(in.Fields)
			if err != nil {
				return pwruntime.ToolOutcome{}, pwruntime.ToolFailure(err.Error())
			}
			next, err := m.set.CallFormOperation(ctx, m.pages.Operations(in.Path), in.Operation, values)
			if err != nil {
				return pwruntime.ToolOutcome{}, &formProblem{problem: pwruntime.MapProblem(err)}
			}
			if next == "" {
				next = in.Path
			}
			return pwruntime.ToolOutcome{Structured: pathResult(next), Next: next}, nil
		},
	})
}

func pathResult(path string) json.RawMessage {
	data, _ := json.Marshal(struct {
		Path string `json:"path"`
	}{path})
	return data
}

// formValues turns the shell's fields into what a browser's form post holds.
func formValues(fields map[string]json.RawMessage) (map[string][]string, error) {
	values := make(map[string][]string, len(fields))
	for name, raw := range fields {
		var one string
		if json.Unmarshal(raw, &one) == nil {
			values[name] = []string{one}
			continue
		}
		var many []string
		if err := json.Unmarshal(raw, &many); err != nil {
			return nil, errors.New("the field " + name + " must be a string or an array of strings")
		}
		values[name] = many
	}
	return values, nil
}

// formProblem is a form operation's refusal, which the shell shows by the
// form as a browser shows it on the page: a status, a message and the fields
// it names.
type formProblem struct {
	problem pwruntime.Problem
}

func (e *formProblem) Error() string { return e.problem.Error() }

func (m *mounted) formProblemResult(ctx context.Context, op *operation, e *formProblem) (json.RawMessage, error) {
	problem := e.problem
	if problem.Status >= http.StatusInternalServerError {
		m.logger.logger.ErrorContext(ctx, "mcp page form failed", "tool", op.name, "error", problem.Cause)
		return toolError(toolFailedMessage)
	}
	message := problem.Message
	if message == "" {
		message = problem.Title
	}
	type field struct {
		Field   string `json:"field"`
		Message string `json:"message"`
	}
	fields := []field{}
	for _, f := range problem.Fields {
		fields = append(fields, field{f.Field, f.Message})
	}
	structured, _ := json.Marshal(struct {
		Status  int     `json:"status"`
		Code    string  `json:"code,omitempty"`
		Message string  `json:"message"`
		Fields  []field `json:"fields"`
	}{problem.Status, problem.Code, message, fields})
	return json.Marshal(callToolResult{
		Content:           []textContent{{"text", message}},
		StructuredContent: structured,
		IsError:           true,
		CacheScope:        CachePrivate,
	})
}

// pagePath is the page a result shows: the result's Next, or else the
// operation's Page pattern with each {name} filled from the argument, or else
// the structured result field, of that name. It is empty when the operation
// shows no page, or a name has no value.
func pagePath(op *operation, outcome pwruntime.ToolOutcome, arguments []byte) string {
	if outcome.Next != "" {
		return outcome.Next
	}
	if op.page == "" {
		return ""
	}
	var args, result map[string]json.RawMessage
	_ = json.Unmarshal(arguments, &args)
	_ = json.Unmarshal(outcome.Structured, &result)
	var b strings.Builder
	rest := op.page
	for {
		open := strings.IndexByte(rest, '{')
		if open < 0 {
			b.WriteString(rest)
			break
		}
		end := strings.IndexByte(rest[open:], '}')
		if end < 0 {
			return ""
		}
		b.WriteString(rest[:open])
		name := strings.TrimSuffix(rest[open+1:open+end], "...")
		value, ok := pathValue(args[name])
		if !ok {
			value, ok = pathValue(result[name])
		}
		if !ok {
			return ""
		}
		b.WriteString(url.PathEscape(value))
		rest = rest[open+end+1:]
	}
	path := b.String()
	if !pwruntime.LocalPath(path) {
		return ""
	}
	return path
}

// pathValue is a string, number or boolean as it is written in a path.
func pathValue(raw json.RawMessage) (string, bool) {
	if len(raw) == 0 {
		return "", false
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text, text != ""
	}
	var scalar any
	if json.Unmarshal(raw, &scalar) != nil {
		return "", false
	}
	switch scalar.(type) {
	case float64, bool:
		return strings.TrimSpace(string(raw)), true
	}
	return "", false
}

// pageMeta draws the page a host's result shows and returns the result's
// _meta, or nil when there is no page to show. A page that fails to draw
// leaves the result without one, for a tool whose purpose is not the page:
// what it did still happened. For the page tools, whose purpose is the page,
// the failure is the answer.
func (m *mounted) pageMeta(ctx context.Context, op *operation, path string) (json.RawMessage, json.RawMessage, error) {
	html, err := m.pages.Render(ctx, path)
	if err != nil {
		if op.showsPage {
			result, err := m.pageFailure(ctx, path, err)
			return nil, result, err
		}
		if !errors.Is(err, pwruntime.ErrPageNotFound) && !errors.As(err, new(*pwruntime.AuthorizationError)) &&
			pwruntime.MapProblem(err).Status >= http.StatusInternalServerError {
			m.logger.logger.ErrorContext(ctx, "mcp page render failed", "tool", op.name, "path", path, "error", err)
		}
		return nil, nil, nil
	}
	meta, _ := json.Marshal(map[string]string{MetaPagePath: path, MetaPageHTML: html})
	return meta, nil, nil
}

func (m *mounted) pageFailure(ctx context.Context, path string, err error) (json.RawMessage, error) {
	var authorization *pwruntime.AuthorizationError
	switch {
	case errors.Is(err, pwruntime.ErrPageNotFound):
		return toolError("no page answers " + path)
	case errors.As(err, &authorization):
		return toolError("you may not view " + path)
	}
	problem := pwruntime.MapProblem(err)
	if problem.Status < http.StatusInternalServerError {
		if problem.Status == http.StatusNotFound {
			return toolError("no page answers " + path)
		}
		if problem.Status == http.StatusUnauthorized || problem.Status == http.StatusForbidden {
			return toolError("you may not view " + path)
		}
		message := problem.Message
		if message == "" {
			message = problem.Title
		}
		return toolError(message)
	}
	m.logger.logger.ErrorContext(ctx, "mcp page render failed", "path", path, "error", err)
	return toolError(toolFailedMessage)
}

// toolMeta is a tool's _meta as a host is shown it: its visibility, and the
// shell as its view when it shows a page.
func (m *mounted) toolMeta(op *operation, host bool, appOnly bool) json.RawMessage {
	ui := map[string]any{}
	if appOnly {
		ui["visibility"] = []string{"app"}
	}
	if host && op.page != "" && m.shellURI != "" {
		ui["resourceUri"] = m.shellURI
	}
	if len(ui) == 0 {
		return nil
	}
	meta, _ := json.Marshal(map[string]any{"ui": ui})
	return meta
}

// bundleMeta is a bundle's _meta for a host: the shell as its view when every
// member shows a page. A call through the bundle runs one member, and its
// result carries that member's page. A bundle with a member that shows none
// names no view, so a host never opens an empty one.
func (m *mounted) bundleMeta(members []*operation, host bool) json.RawMessage {
	if !host || m.shellURI == "" {
		return nil
	}
	for _, op := range members {
		if op.page == "" {
			return nil
		}
	}
	meta, _ := json.Marshal(map[string]any{"ui": map[string]any{"resourceUri": m.shellURI}})
	return meta
}

// shellResource answers resources/read for the shell.
func (m *mounted) shellResource() (json.RawMessage, error) {
	meta, _ := json.Marshal(map[string]any{"ui": map[string]any{
		"csp": map[string]any{
			"connectDomains":  []string{},
			"resourceDomains": nonEmpty(m.origin),
		},
		"prefersBorder": true,
	}})
	origin, _ := json.Marshal(m.origin)
	text := strings.Replace(shellHTML, `"__POPCORNWEB_ORIGIN__"`, string(origin), 1)
	return json.Marshal(struct {
		Contents   []resourceContents `json:"contents"`
		TTLMs      int64              `json:"ttlMs"`
		CacheScope CacheScope         `json:"cacheScope"`
	}{[]resourceContents{{URI: m.shellURI, MimeType: AppMIMEType, Text: text, Meta: meta}}, 0, CachePublic})
}

func nonEmpty(values ...string) []string {
	out := []string{}
	for _, v := range values {
		if v != "" {
			out = append(out, v)
		}
	}
	return out
}

type hostKey struct{}

func withHost(ctx context.Context, host bool) context.Context {
	return context.WithValue(ctx, hostKey{}, host)
}

func hostFrom(ctx context.Context) bool {
	host, _ := ctx.Value(hostKey{}).(bool)
	return host
}
