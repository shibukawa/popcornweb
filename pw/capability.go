package pw

import "github.com/shibukawa/popcornweb/pwruntime"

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
}

// ToolResult is a Tool's result when the author wants to write the model's
// summary as well. A Tool may return its output type directly instead. Then the
// structured result is all the model sees.
type ToolResult[T any] struct {
	// Structured is the result, encoded against the tool's output schema.
	Structured T
	// Text is a short summary for the model, such as "User 3 is retired."
	Text string
}

// ErrNotFound is what a Resource returns, possibly wrapped, when its URI names
// nothing. Every surface answers it the way the protocol expects: a
// not-found error on MCP, a 404 on HTTP.
var ErrNotFound = pwruntime.ErrResourceNotFound

// ToolFailure is an error whose message the caller should read, such as "that
// user is already retired". Every other error a Tool returns is logged and
// replaced by a fixed message, because its text may name a table or a secret.
func ToolFailure(message string) error { return pwruntime.ToolFailure(message) }
