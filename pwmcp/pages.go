package pwmcp

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"html"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/shibukawa/popcornweb/pwruntime"
)

// An MCP App shows the site's own pages. A tool whose options name a Page is
// advertised to a host with one view for the whole site, a ui:// resource. The
// view is a small bootstrap. Each tool result carries, in _meta, the whole
// document a browser would get for the page, drawn through the application's
// own handler for whoever is calling. The host gives _meta to the view and
// keeps it from the model, and the view swaps the document in.
//
// Inside the view, a link calls RenderPageTool and a form calls
// SubmitPageTool, so a person moves through the site much as in a browser. The
// view keeps the history itself, because the iframe has no address and the
// browser's own history belongs to the host's tab.

const (
	// RenderPageTool draws a page for the view: a link followed inside it,
	// or the page a tool result belongs to when the host dropped its _meta.
	RenderPageTool = "popcornweb.page.render"
	// SubmitPageTool runs a page form's operation for the view, and draws the
	// page the operation names next, or the same page again.
	SubmitPageTool = "popcornweb.page.submit"

	// MetaPagePath, MetaPageHTML and MetaPageStatus are the _meta members of
	// a tool result that carry the page the view shows: its path on the site,
	// the whole document, and the status the site answered it with.
	MetaPagePath   = "popcornweb/path"
	MetaPageHTML   = "popcornweb/html"
	MetaPageStatus = "popcornweb/status"

	// AppMIMEType is the MIME type of an MCP Apps view.
	AppMIMEType = "text/html;profile=mcp-app"
)

//go:embed view.html
var viewHTML string

// viewURIFor names the view after the server: ui://<name>/view, with the name
// reduced to what a URI authority may carry unescaped.
func viewURIFor(name string) string {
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
	return "ui://" + host + "/view"
}

// originOf is the scheme and host of an absolute URL.
func originOf(base string) string {
	parsed, err := url.Parse(base)
	if err != nil || parsed.Host == "" {
		return ""
	}
	return parsed.Scheme + "://" + parsed.Host
}

// pageState is what the page tools need, set once a renderer is known.
type pageState struct {
	render  atomic.Pointer[pwruntime.PageRenderer]
	viewURI string
	origin  string
}

// renderer returns the page renderer, or nil when the site shows no pages.
func (m *mounted) renderer() pwruntime.PageRenderer {
	if render := m.pages.render.Load(); render != nil {
		return *render
	}
	return nil
}

// setRenderer installs the page renderer. A nil one shows no pages.
func (m *mounted) setRenderer(render pwruntime.PageRenderer) {
	if render == nil {
		m.pages.render.Store(nil)
		return
	}
	m.pages.render.Store(&render)
}

// mountPages adds the page tools. They are listed and callable only once a
// renderer is installed.
func (m *mounted) mountPages(info Implementation) {
	m.pages.viewURI = viewURIFor(info.Name)
	m.pages.origin = originOf(m.options.ResourceBase)
	for _, op := range []*operation{m.renderPageOperation(), m.submitPageOperation()} {
		if _, taken := m.operations[op.name]; taken {
			panic("pwmcp: the operation " + op.name + " is the name of a framework tool; rename it")
		}
		m.operations[op.name] = op
	}
	m.inferPages()
	m.setRenderer(m.options.Pages)
}

// inferPages gives a Resource's twin that names no Page the page that reads
// it: the one route whose page template loads the Resource and whose path
// parameters are all among the Resource's inputs, so the twin's arguments
// fill the address. pages/rooms/id_/page.pw.html loading rooms.Get with an
// input named id makes rooms.get show /rooms/{id}. A Resource that several
// pages load, or that no page can be addressed from, keeps none: a guess there
// would show a person the wrong page.
func (m *mounted) inferPages() {
	routes := pwruntime.PageRoutes()
	for _, op := range m.operations {
		if op.page != "" || op.callee == "" {
			continue
		}
		inputs := schemaProperties(op.inputSchema)
		var found []string
		for _, route := range routes {
			if !slices.Contains(route.Loads, op.callee) {
				continue
			}
			addressable := true
			for _, name := range pathParameters(route.Path) {
				if !inputs[name] {
					addressable = false
					break
				}
			}
			if addressable {
				found = append(found, route.Path)
			}
		}
		if len(found) == 1 {
			op.page = found[0]
		}
	}
}

// schemaProperties names an object schema's properties.
func schemaProperties(schema string) map[string]bool {
	var object struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	_ = json.Unmarshal([]byte(schema), &object)
	names := make(map[string]bool, len(object.Properties))
	for name := range object.Properties {
		names[name] = true
	}
	return names
}

// pathParameters names a path pattern's {name} and {name...} segments.
func pathParameters(pattern string) []string {
	var names []string
	for rest := pattern; ; {
		open := strings.IndexByte(rest, '{')
		if open < 0 {
			return names
		}
		end := strings.IndexByte(rest[open:], '}')
		if end < 0 {
			return names
		}
		name := strings.TrimSuffix(rest[open+1:open+end], "...")
		if name != "$" {
			names = append(names, name)
		}
		rest = rest[open+end+1:]
	}
}

const renderPageSchema = `{"type":"object","properties":{` +
	`"path":{"type":"string","description":"The page's path on this site, such as /rooms/42."},` +
	`"tool":{"type":"string","description":"Instead of a path: the tool whose result the page belongs to."},` +
	`"arguments":{"type":"object","description":"With tool: the arguments it was called with."},` +
	`"result":{"type":"object","description":"With tool: its structured result."}},` +
	`"additionalProperties":false}`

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
				Path      string          `json:"path"`
				Tool      string          `json:"tool"`
				Arguments json.RawMessage `json:"arguments"`
				Result    json.RawMessage `json:"result"`
			}
			if err := json.Unmarshal(arguments, &in); err != nil {
				return pwruntime.ToolOutcome{}, pwruntime.ToolFailure("arguments must be an object")
			}
			path := in.Path
			if path == "" && in.Tool != "" {
				// The view lost the page with the host's _meta, but still holds
				// the result: the page is derived again, by the tool's own Page.
				if op, args, ok := m.operationOf(in.Tool, in.Arguments); ok {
					path = pagePath(op, pwruntime.ToolOutcome{Structured: in.Result}, args)
				}
				if path == "" {
					return pwruntime.ToolOutcome{}, pwruntime.ToolFailure(in.Tool + " shows no page for this result")
				}
			}
			if !pwruntime.LocalPath(path) {
				return pwruntime.ToolOutcome{}, pwruntime.ToolFailure("path must be a path on this site, such as /rooms/42")
			}
			return pwruntime.ToolOutcome{Structured: pathResult(path), Next: path}, nil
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
			route, _ := pwruntime.MatchPageRoute(in.Path)
			next, err := m.set.CallFormOperation(ctx, route.Operations, in.Operation, values)
			if errors.Is(err, pwruntime.ErrInquiryPending) {
				// Asked of the host's person as a tool call would be.
				return pwruntime.ToolOutcome{}, err
			}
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

// operationOf finds the operation a tool name called, with its arguments: the
// operation of that name, or the member of a bundle its action chose.
func (m *mounted) operationOf(tool string, arguments json.RawMessage) (*operation, json.RawMessage, bool) {
	if op, ok := m.operations[tool]; ok {
		return op, arguments, true
	}
	exposed, ok := m.exposedByName[tool]
	if !ok || !exposed.Bundled() {
		return nil, nil, false
	}
	var chosen struct {
		Action string          `json:"action"`
		Args   json.RawMessage `json:"args"`
	}
	_ = json.Unmarshal(arguments, &chosen)
	for _, name := range exposed.Members {
		if actionOf(name) == chosen.Action {
			return m.operations[name], chosen.Args, true
		}
	}
	return nil, nil, false
}

func pathResult(path string) json.RawMessage {
	data, _ := json.Marshal(struct {
		Path string `json:"path"`
	}{path})
	return data
}

// formValues turns the view's fields into what a browser's form post holds.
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

// formProblem is a form operation's refusal, which the view shows by the form
// as a browser shows it on the page: a status, a message and the fields it
// names.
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
// the structured result field, of that name. The page's own query inputs are
// then filled from the same two sources by name, the way a browser's request
// carries them. It is empty when the operation shows no page, or a name in the
// pattern has no value.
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
	lookup := func(source map[string]json.RawMessage) func(string) (string, bool) {
		return func(name string) (string, bool) { return pathValue(source[name]) }
	}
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
	if route, ok := pwruntime.MatchPageRoute(path); ok {
		path = pwruntime.PagePath(path, route, lookup(args), lookup(result))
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

// showPage draws the page a host's result shows and returns the result's
// _meta, or nil when there is no page to show. For a tool whose purpose is not
// the page, only a page the site answered with 200 is shown, and a failure to
// draw it leaves the result without one: what the tool did still happened.
// For the page tools, whose purpose is the page, the site's own error page is
// shown too, and the result says the page failed.
func (m *mounted) showPage(ctx context.Context, op *operation, path string) (meta json.RawMessage, failed string, err error) {
	render := m.renderer()
	if render == nil {
		return nil, "", nil
	}
	document, err := render(ctx, path)
	if err != nil {
		if errors.Is(err, pwruntime.ErrPageNotFound) {
			if op.showsPage {
				return nil, "no page answers " + path, nil
			}
			return nil, "", nil
		}
		m.logger.logger.ErrorContext(ctx, "mcp page render failed", "tool", op.name, "path", path, "error", err)
		if op.showsPage {
			return nil, toolFailedMessage, nil
		}
		return nil, "", nil
	}
	if document.Status == http.StatusUnauthorized && op.showsPage && m.options.Challenge != nil &&
		pwruntime.IdentityOf(ctx) != pwruntime.IdentityAccount {
		// The page needs a signed-in caller, and the host can sign the person
		// in: ask it to, rather than show the site's login inside the chat.
		return nil, "", m.options.Challenge("")
	}
	if document.Status != http.StatusOK && !op.showsPage {
		return nil, "", nil
	}
	if document.HTML == "" {
		// Refused before anything was drawn, such as by the guard.
		return nil, "the page " + document.Path + " answered " + strconv.Itoa(document.Status) + " " + http.StatusText(document.Status), nil
	}
	meta, _ = json.Marshal(map[string]any{
		MetaPagePath:   document.Path,
		MetaPageHTML:   prepareDocument(document.HTML, m.pages.origin, document.Path),
		MetaPageStatus: document.Status,
	})
	if document.Status != http.StatusOK {
		return meta, "the page " + document.Path + " answered " + strconv.Itoa(document.Status) + " " + http.StatusText(document.Status), nil
	}
	return meta, "", nil
}

// prepareDocument marks a document as drawn for an MCP App, and points its
// relative URLs at the page's own address on the site. The view's own address
// is the host's sandbox, so without the base element a stylesheet at
// /assets/app.css would be asked of the host, and a relative link would
// resolve against nothing the site knows. The data-surface attribute is what an "app:" style variant keys
// on, so a page can hide its browser chrome inside a chat.
func prepareDocument(document, origin, path string) string {
	lower := strings.ToLower(document)
	htmlAt := strings.Index(lower, "<html")
	if htmlAt < 0 {
		return document
	}
	htmlEnd := htmlAt + len("<html")
	document = document[:htmlEnd] + ` data-surface="app"` + document[htmlEnd:]
	if origin == "" {
		return document
	}
	lower = strings.ToLower(document)
	base := `<base href="` + html.EscapeString(origin+path) + `">`
	if headAt := strings.Index(lower, "<head"); headAt >= 0 {
		if close := strings.IndexByte(lower[headAt:], '>'); close >= 0 {
			at := headAt + close + 1
			return document[:at] + base + document[at:]
		}
	}
	if close := strings.IndexByte(lower[htmlAt:], '>'); close >= 0 {
		at := htmlAt + close + 1
		return document[:at] + "<head>" + base + "</head>" + document[at:]
	}
	return document
}

// toolMeta is a tool's _meta as a host is shown it: its visibility, and the
// view when it shows a page.
func (m *mounted) toolMeta(op *operation, host bool, appOnly bool) json.RawMessage {
	ui := map[string]any{}
	if appOnly {
		ui["visibility"] = []string{"app"}
	}
	if host && op.page != "" && m.renderer() != nil {
		ui["resourceUri"] = m.viewURIOf(op.name)
	}
	if len(ui) == 0 {
		return nil
	}
	meta, _ := json.Marshal(map[string]any{"ui": ui})
	return meta
}

// bundleMeta is a bundle's _meta for a host: the view when every member shows
// a page. A call through the bundle runs one member, and its result carries
// that member's page. A bundle with a member that shows none names no view, so
// a host never opens an empty one.
func (m *mounted) bundleMeta(name string, members []*operation, host bool) json.RawMessage {
	if !host || m.renderer() == nil {
		return nil
	}
	for _, op := range members {
		if op.page == "" {
			return nil
		}
	}
	meta, _ := json.Marshal(map[string]any{"ui": map[string]any{"resourceUri": m.viewURIOf(name)}})
	return meta
}

// showsPageFor reports whether a tool name is one this site gives a view: an
// operation with a Page, or a bundle whose members all have one.
func (m *mounted) showsPageFor(tool string) bool {
	if op, ok := m.operations[tool]; ok {
		return op.page != ""
	}
	exposed, ok := m.exposedByName[tool]
	if !ok || !exposed.Bundled() {
		return false
	}
	for _, name := range exposed.Members {
		if m.operations[name].page == "" {
			return false
		}
	}
	return true
}

// viewURIOf is the view of one tool: the site's view, named after the tool, so
// that the view knows which tool's result it shows even from a host that
// sends neither the result's _meta nor the tool's name.
func (m *mounted) viewURIOf(tool string) string {
	return m.pages.viewURI + "/" + tool
}

// viewResource answers resources/read for a view: the site's, or one tool's,
// which carries the tool's name. Its CSP admits the site's own origin for
// scripts, stylesheets, images and the base URL, which is what a page of the
// site loads.
func (m *mounted) viewResource(uri, tool string) (json.RawMessage, error) {
	text := viewHTML
	if tool != "" {
		text = strings.Replace(text, "<head>", `<head><meta name="popcornweb-tool" content="`+html.EscapeString(tool)+`">`, 1)
	}
	origins := nonEmpty(m.pages.origin)
	meta, _ := json.Marshal(map[string]any{"ui": map[string]any{
		"csp": map[string]any{
			"connectDomains":  []string{},
			"resourceDomains": origins,
			"baseUriDomains":  origins,
		},
		"prefersBorder": true,
	}})
	return json.Marshal(struct {
		Contents   []resourceContents `json:"contents"`
		TTLMs      int64              `json:"ttlMs"`
		CacheScope CacheScope         `json:"cacheScope"`
	}{[]resourceContents{{URI: uri, MimeType: AppMIMEType, Text: text, Meta: meta}}, 0, CachePublic})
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
