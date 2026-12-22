//go:build !tinygo

package pwmcp

import "runtime/debug"

// mainModuleVersion is the version Go recorded for the application's own
// module, or empty for a development build, which records "(devel)".
func mainModuleVersion() string {
	info, ok := debug.ReadBuildInfo()
	if !ok || info.Main.Version == "(devel)" {
		return ""
	}
	return info.Main.Version
}
