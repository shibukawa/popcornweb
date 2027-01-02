package pwruntime

import (
	"sort"
	"strings"
)

// How operations become the tools a model sees.
//
// A client shares one tool budget across every server it connects to (VS Code
// refuses more than 128 per request), so docs/design/mcp-first-architecture.md
// section 3.7 keeps a server near 30. Authors still write one operation per
// file. What a model is shown is decided here: operations in the same group
// (the operation ID without its last segment) and of the same risk tier share
// one tool, whose argument names the operation.
//
// The tier is what keeps that safe. A host asks a person before a destructive
// call, decided per tool, so two operations share a tool only when the host
// would treat them the same way. Two more things are decided per tool, so
// they split a bundle too:
//
//   - The scope. A token's scopes are what an agent is granted, and a bundle
//     whose members need different scopes would be a tool the agent can call
//     only some of the time. Operations share a tool only with the same scope.
//   - Approval. An agent that lets the person approve per tool would approve
//     a bundle once and then make every member's call unasked, so an
//     operation that asks for approval, or asks the person itself with
//     Confirm, is always its own tool.
//
// The rule lives here, below its two readers: the MCP endpoint builds the
// list from it per request, and pw generate counts the budget from it. They
// therefore cannot disagree about what a model is shown.

// ToolTier is an operation's risk, as a host sees it.
type ToolTier string

const (
	// TierRead is a Resource's twin tool: it changes nothing.
	TierRead ToolTier = "read"
	// TierWrite changes state without loss.
	TierWrite ToolTier = "write"
	// TierDanger may delete or overwrite. A host asks first.
	TierDanger ToolTier = "danger"
)

// TierOf is a Tool's tier, read from its annotations.
func TierOf(annotations Annotations) ToolTier {
	switch {
	case annotations.ReadOnly:
		return TierRead
	case annotations.Destructive:
		return TierDanger
	default:
		return TierWrite
	}
}

// OperationRef is what the bundling rule needs to know about one operation.
type OperationRef struct {
	Name    string
	Tier    ToolTier
	AppOnly bool
	// Scope is the OAuth scope the operation needs, empty for none.
	Scope string
	// Approval says the operation asks for the person's approval, which
	// keeps it out of every bundle. An operation that calls Confirm itself
	// sets it too.
	Approval bool
}

// ExposedTool is one tool a model sees. A tool with one member is that
// operation, under its own name. A tool with several is a bundle, named
// <group>.<tier> (with the scope after it when the group's operations of that
// tier need different scopes), whose action argument picks the member.
type ExposedTool struct {
	Name    string
	Tier    ToolTier
	Members []string
}

// Bundled reports whether the tool stands for more than one operation.
func (t ExposedTool) Bundled() bool { return len(t.Members) > 1 }

// GroupOf is an operation's group: its ID without the last segment. An
// operation at a tree's root has the empty group.
func GroupOf(name string) string {
	if i := strings.LastIndexByte(name, '.'); i >= 0 {
		return name[:i]
	}
	return ""
}

// BundleName is the name of the tool that bundles a group's operations of one
// tier.
func BundleName(group string, tier ToolTier) string {
	if group == "" {
		return string(tier)
	}
	return group + "." + string(tier)
}

// ExposeTools decides the tools a model sees. App-only operations are left
// out, because a model never sees them. With bundle false, every operation is
// its own tool. With bundle true, a group's operations of one tier and one
// scope share a tool once there are two or more of them, and an operation
// that asks for approval stays alone. A single operation keeps its own name
// and schema, because a bundle of one would only make its call harder to
// write.
func ExposeTools(operations []OperationRef, bundle bool) []ExposedTool {
	type key struct {
		group string
		tier  ToolTier
		scope string
	}
	type tierKey struct {
		group string
		tier  ToolTier
	}
	groups := map[key][]string{}
	var exposed []ExposedTool
	for _, operation := range operations {
		if operation.AppOnly {
			continue
		}
		if !bundle || operation.Approval {
			exposed = append(exposed, ExposedTool{Name: operation.Name, Tier: operation.Tier, Members: []string{operation.Name}})
			continue
		}
		k := key{GroupOf(operation.Name), operation.Tier, operation.Scope}
		groups[k] = append(groups[k], operation.Name)
	}
	// How many bundles each group and tier became, which decides whether a
	// bundle's name needs its scope to tell it from its neighbour.
	bundles := map[tierKey]int{}
	for k, members := range groups {
		if len(members) > 1 {
			bundles[tierKey{k.group, k.tier}]++
		}
	}
	for k, members := range groups {
		sort.Strings(members)
		name := members[0]
		if len(members) > 1 {
			name = BundleName(k.group, k.tier)
			if k.scope != "" && bundles[tierKey{k.group, k.tier}] > 1 {
				name += "." + scopeNamePart(k.scope)
			}
		}
		exposed = append(exposed, ExposedTool{Name: name, Tier: k.tier, Members: members})
	}
	sort.Slice(exposed, func(i, j int) bool { return exposed[i].Name < exposed[j].Name })
	return exposed
}

// scopeNamePart is a scope written as a tool-name segment: MCP tool names
// allow letters, digits, "_", "-" and ".", and a scope is often "rooms:bid".
func scopeNamePart(scope string) string {
	var b strings.Builder
	for _, r := range scope {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	return b.String()
}

// ResourceTwinRef is the OperationRef of a Resource's twin tool.
func ResourceTwinRef(resource Resource) OperationRef {
	return OperationRef{Name: resource.Name, Tier: TierRead, Scope: resource.Scope}
}

// ToolRef is the OperationRef of a Tool.
func ToolRef(tool Tool) OperationRef {
	return OperationRef{Name: tool.Name, Tier: TierOf(tool.Annotations), AppOnly: tool.Visibility == VisibleToAppOnly,
		Scope: tool.Scope, Approval: tool.Approval || tool.Asks}
}

// ExposureConflict reports an operation whose name is also a bundle name or a
// twin tool's name, which would make one tool name mean two things. It looks
// at every operation the set holds, whoever may see them, so that the answer
// does not depend on the caller.
func ExposureConflict(set *CapabilitySet) (string, bool) {
	names := map[string]string{}
	add := func(name, what string) (string, bool) {
		if previous, ok := names[name]; ok {
			return name + " is both " + previous + " and " + what, true
		}
		names[name] = what
		return "", false
	}
	var refs []OperationRef
	for _, resource := range set.Resources() {
		if message, conflict := add(resource.Name, "resource "+resource.Name+"'s read tool"); conflict {
			return message, true
		}
		refs = append(refs, ResourceTwinRef(resource))
	}
	for _, tool := range set.Tools() {
		if message, conflict := add(tool.Name, "tool "+tool.Name); conflict {
			return message, true
		}
		refs = append(refs, ToolRef(tool))
	}
	for _, exposed := range ExposeTools(refs, true) {
		if !exposed.Bundled() {
			continue
		}
		if message, conflict := add(exposed.Name, "the bundle of "+strings.Join(exposed.Members, ", ")); conflict {
			return message, true
		}
	}
	return "", false
}
