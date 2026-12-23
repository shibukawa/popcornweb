package mcpe2e

import (
	"os"
	"testing"
)

// The fixture serves plain http on loopback, a development relaxation, and
// starts the development identity provider, which refuses a named
// non-development environment.
func TestMain(m *testing.M) {
	os.Setenv("APP_ENV", "dev")
	os.Exit(m.Run())
}
