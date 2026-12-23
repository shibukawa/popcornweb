// Package mcpe2e runs the whole MCP authorization path end to end, in one
// process with real listeners: an MCP client meets the endpoint's 401, reads
// the protected-resource and authorization-server metadata, sends the person
// through the built-in authorization server (login through an OIDC provider,
// consent), exchanges the code with PKCE, and calls a tool with the access
// token, which the endpoint checks for audience and scope.
//
// It has only tests. It is a package of its own because framework
// configuration is parsed once per process.
package mcpe2e
