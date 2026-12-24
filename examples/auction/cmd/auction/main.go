package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"strings"

	"auction/handlers"
	"auction/pages"
	"github.com/shibukawa/popcornweb/pw"
	// Registers the engine the configured DSN names.
	_ "github.com/shibukawa/popcornweb/database/sqlite"
	// session.backend = "redis" is served by this import; storage is opt-in.
	_ "github.com/shibukawa/popcornweb/sessionstore/redis"
	// The single-use login records this engine stores.
	_ "github.com/shibukawa/popcornweb/authstate/sqlite"
)

func main() {
	for _, name := range []string{"SESSION_KEYRING_SECRET", "AUTH_OIDC_CLIENT_SECRET"} {
		if err := loadSecretEnv(name); err != nil {
			log.Fatal(err)
		}
	}

	// Names the API document served at server.openapi_path and shown by the
	// reference UI at /docs. Without it both fall back to "Application API".
	if err := pw.SetOpenAPIInfo(pw.OpenAPIInfo{Title: "auction", Version: "0.1.0"}); err != nil {
		log.Fatal(err)
	}

	// Installed before Run: the framework calls the resolver while it serves a
	// login, and that is where an account is provisioned.
	handlers.RegisterAccounts()
	// The page tree registers itself: every route below pages/ is discovered
	// at generation time. The resources/ and tools/ trees need no line here;
	// the generated bootstrap links them, and server.mcp serves them to MCP
	// clients from the same registry the pages' load and forms use.
	mux := handlers.Handlers()
	pages.Register(mux)
	if err := pw.Run(context.Background(), mux); err != nil {
		log.Fatal(err)
	}
}

// loadSecretEnv implements the conventional NAME_FILE deployment binding.
// It keeps mounted Docker secrets out of the container environment until this
// process needs to hand them to Popcorn Web's normal configuration loader.
func loadSecretEnv(name string) error {
	if os.Getenv(name) != "" {
		return nil
	}
	path := os.Getenv(name + "_FILE")
	if path == "" {
		return nil
	}
	value, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read %s_FILE: %w", name, err)
	}
	trimmed := strings.TrimRight(string(value), "\r\n")
	if trimmed == "" {
		return fmt.Errorf("read %s_FILE: secret is empty", name)
	}
	return os.Setenv(name, trimmed)
}
