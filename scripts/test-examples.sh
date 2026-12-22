#!/usr/bin/env bash
# Generate, vet and test every example module, the way a project would build
# it.
#
# The examples commit no generated code (each .gitignore excludes
# *_pw_gen.go), so they only compile after pw generate. This script builds pw
# from this checkout, runs it in each example that has a popcornweb.toml, then
# runs go vet and go test there. pw generate also builds the CSS, so the
# standalone tailwindcss CLI (version 4 or later) must be on PATH for the
# examples that use Tailwind.
#
# Usage: scripts/test-examples.sh [example-dir...]
#   With no arguments, every module under examples/ is tested.
set -euo pipefail

root="$(cd "$(dirname "$0")/.." && pwd)"
cd "$root"

pw="$(mktemp -d)/pw"
go build -o "$pw" ./cmd/pw

if [ "$#" -gt 0 ]; then
	modules=("$@")
else
	modules=()
	while IFS= read -r file; do
		modules+=("$(dirname "$file")")
	done < <(git ls-files 'examples/*go.mod' | sort)
fi

failed=()
for module in "${modules[@]}"; do
	echo "::group::$module"
	if (
		cd "$root/$module"
		if [ -f popcornweb.toml ]; then
			"$pw" generate
		fi
		go vet ./...
		go test ./...
	); then
		echo "::endgroup::"
	else
		echo "::endgroup::"
		echo "::error::$module failed"
		failed+=("$module")
	fi
done

if [ "${#failed[@]}" -gt 0 ]; then
	echo "failed: ${failed[*]}" >&2
	exit 1
fi
