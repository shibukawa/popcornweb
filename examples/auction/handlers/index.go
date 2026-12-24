// Package handlers holds what is not a page, a Resource or a Tool: the
// account resolver the framework calls at sign-in, and the mux main composes
// the page tree onto. It registers no route of its own. Every read is a
// Resource in resources/ and every change a Tool in tools/, so a person on a
// page and an agent over MCP reach the same functions.
package handlers

import "github.com/shibukawa/popcornweb/pw"

var mux = pw.NewServeMux()

// Handlers returns the mux; main registers the page tree on it.
func Handlers() *pw.ServeMux { return mux }
