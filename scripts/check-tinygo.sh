#!/usr/bin/env bash
# Build with TinyGo what the framework promises builds with TinyGo.
#
# The framework's runtime has to compile under TinyGo, and nothing else
# checks that: go test runs the host compiler, and TinyGo refuses some of
# what the host accepts (parts of reflect, some of net). This script builds
# two programs:
#   1. examples/helloworld, as the supported-platforms guide describes it:
#      pw generate, then tinygo build -scheduler=threads.
#   2. A probe that links the MCP runtime (pwmcp and the capability
#      registry), which no example imports yet.
# It builds only. Running under TinyGo is the release smoke test's job.
#
# Requires tinygo, the Go toolchain TinyGo wraps, and tailwindcss for
# helloworld's CSS.
set -euo pipefail

root="$(cd "$(dirname "$0")/.." && pwd)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

tinygo version

echo "::group::examples/helloworld"
go build -o "$work/pw" "$root/cmd/pw"
(
	cd "$root/examples/helloworld"
	"$work/pw" generate
	tinygo build -scheduler=threads -o "$work/helloworld" ./cmd/helloworld
)
ls -l "$work/helloworld"
echo "::endgroup::"

echo "::group::MCP runtime probe"
mkdir -p "$work/probe"
cat >"$work/probe/go.mod" <<EOF
module example.test/tinygoprobe

go 1.27.0

require github.com/shibukawa/popcornweb v0.0.0

replace github.com/shibukawa/popcornweb => $root
EOF
cat >"$work/probe/main.go" <<'EOF'
package main

import (
	"net/http"

	"github.com/shibukawa/popcornweb/pwmcp"
	"github.com/shibukawa/popcornweb/pwruntime"
)

func main() {
	server := pwmcp.NewServer(pwmcp.Implementation{Name: "probe", Version: "0"})
	pwmcp.Mount(server, pwruntime.DefaultCapabilities, pwmcp.MountOptions{ResourceBase: "https://probe.example/_r/"})
	_ = http.ListenAndServe("127.0.0.1:0", server.HTTPHandler())
}
EOF
(
	cd "$work/probe"
	go mod tidy
	tinygo build -scheduler=threads -o "$work/probe/probe" .
)
ls -l "$work/probe/probe"
echo "::endgroup::"
