package pw

import (
	"context"

	"github.com/shibukawa/popcornweb/pwruntime"
)

// The author's side of Resources and Tools.
//
// A Tool is an exported function in a file of a tools/ tree: tools/users/retire.go
// declares Retire, and its operation ID is users.retire. A Resource is the same
// in a resources/ tree, with a <Name>URI constant naming its URI template.
// pw generate finds them by those rules and writes the registration, so these
// declarations are all an author writes:
//
//	// Retire marks a user as retired.
//	func Retire(ctx context.Context, in RetireInput) (pw.ToolResult[UserDetail], error)
//
//	var RetireOptions = pw.ToolOptions{Scope: "users:write"}
//
// The options are read by the generator, not at run time. Their values must be
// literals: strings, booleans and the Effect constants.

// ToolOptions are a Tool's settings, declared as var <Name>Options. Every
// field is optional. A tool with none is treated as cautiously as the
// protocol's own defaults: destructive, not idempotent, open-world, visible to
// the model.
type ToolOptions struct {
	// Title is the short name a client shows for the tool.
	Title string
	// Scope is the OAuth scope a caller needs.
	Scope string
	// Effect says what calling the tool does to the world. The zero value,
	// EffectDestructive, is the cautious default.
	Effect Effect
	// Idempotent says that calling it twice with the same arguments does
	// nothing the first call did not.
	Idempotent bool
	// ClosedWorld says the tool touches nothing outside this application. A
	// tool that calls another service, sends mail or charges a card is open.
	ClosedWorld bool
	// AppOnly hides the tool from the model. Only an MCP Apps view, a page form
	// or the browser host calls it. Use it for fine-grained UI operations,
	// which then cost nothing from a client's tool budget.
	AppOnly bool
	// Approval asks for the person's approval before a Personal Agent
	// Protocol agent runs the tool: the call is refused with what it would do
	// and its exact arguments, the agent shows that to the person, and calls
	// again with their approval. It then runs at most once, and a repeat gets
	// the first outcome. Every other caller is asked as if the tool began
	// with Confirm on its title and arguments: a browser is shown the site's
	// confirmation page, an MCP client that can ask is sent the question, and
	// one that cannot is given the page to send the person to. Call Confirm
	// yourself instead when the tool should check what can fail first.
	Approval bool
	// PersonalData says the operation shows or changes the person's own
	// data: their account, contact details, orders, messages. Agents are told
	// so per scope (the Personal Agent Protocol's scope hints), and so is a
	// person deciding what to grant one.
	PersonalData bool
	// Authorize decides whether the caller may use the tool, before its
	// arguments are bound, on every entry: tools/call, a page's form, POST
	// /_tool/. Return pw.Forbidden() or pw.Unauthorized() to refuse; any other
	// error refuses with 403. A tool the caller may not use is also left out
	// of the tool list it is shown.
	//
	// It is where a role check belongs ("only administrators"), so the rule is
	// one declaration rather than a line each tool function has to remember.
	// A check that depends on the record, such as "only the room's creator",
	// still belongs in the function, which has the record.
	Authorize func(ctx context.Context) error
	// Page is the page an MCP App shows for the tool's result, as a path
	// pattern of this site's page tree, such as "/rooms/{id}". Each {name} is
	// filled from the argument, or else the structured result field, of the
	// same name; a result's Next, when set, is shown instead. A host that
	// supports MCP Apps then renders that page in its iframe.
	Page string
}

// Effect is what a Tool does to the state it changes.
type Effect int

const (
	// EffectDestructive may delete or overwrite. It is the default, because a
	// host asks a person before a destructive call, and a tool that forgot to
	// say should be asked about, not trusted.
	EffectDestructive Effect = iota
	// EffectAdditive only adds or updates without loss, such as creating a
	// record or appending a note.
	EffectAdditive
)

// ResourceOptions are a Resource's settings, declared as var <Name>Options.
type ResourceOptions struct {
	// Title is the short name a client shows for the resource.
	Title string
	// Scope is the OAuth scope a caller needs.
	Scope string
	// Public lets anyone read it without signing in, and marks its reads
	// publicly cacheable. Leave it false for anything that varies by user.
	Public bool
	// PersonalData says the operation shows or changes the person's own
	// data: their account, contact details, orders, messages. Agents are told
	// so per scope (the Personal Agent Protocol's scope hints), and so is a
	// person deciding what to grant one.
	PersonalData bool
	// Authorize decides whether the caller may read the resource, on every
	// entry that reads it: resources/read, its twin tool, GET /_r/, and a
	// page's load. See ToolOptions.Authorize.
	Authorize func(ctx context.Context) error
	// Page is the page an MCP App shows for the resource's twin tool. See
	// ToolOptions.Page.
	Page string
}

// ToolResult is a Tool's result when the author wants to write the model's
// summary as well. A Tool may return its output type directly instead. Then the
// structured result is all the model sees.
type ToolResult[T any] struct {
	// Structured is the result, encoded against the tool's output schema.
	Structured T
	// Text is a short summary for the model, such as "User 3 is retired."
	Text string
	// Next, when set, is where a person who submitted a page's form goes
	// afterwards: a path on this site, such as "/rooms/12" for the room a
	// tool just created. Without it the page redirects back to itself. It
	// has to be a local path; anything else is refused rather than followed.
	// An MCP client does not see it.
	Next string
}

// ErrNotFound is what a Resource returns, possibly wrapped, when its URI names
// nothing. Every surface answers it the way the protocol expects: a
// not-found error on MCP, a 404 on HTTP.
var ErrNotFound = pwruntime.ErrResourceNotFound

// ToolFailure is an error whose message the caller should read, such as "that
// user is already retired". Every other error a Tool returns is logged and
// replaced by a fixed message, because its text may name a table or a secret.
func ToolFailure(message string) error { return pwruntime.ToolFailure(message) }

// Confirmation is what Confirm asks the person to agree to: a one-line
// Summary, an optional Detail, and InBrowser for money and for what cannot be
// undone, which only the site's own confirmation page may answer.
type Confirmation = pwruntime.Confirmation

// Confirm asks the person calling the Tool, or the person behind the agent
// calling it, to agree before the Tool goes on. It returns nil once they
// have, and an error the Tool returns unchanged otherwise: the question
// itself, which the framework delivers and answers by calling the Tool again
// from the start, or ErrDeclined.
//
// Check what can fail first and change nothing before Confirm, because an
// answered call runs the function again. A confirmation is good for one call.
func Confirm(ctx context.Context, confirmation Confirmation) error {
	return pwruntime.Confirm(ctx, confirmation)
}

// ErrDeclined is what the error of a Confirm the person declined matches.
var ErrDeclined = pwruntime.ErrDeclined
