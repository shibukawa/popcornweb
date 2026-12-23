package mcpe2e

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/shibukawa/popcornweb/contrib/devidp"
	"github.com/shibukawa/popcornweb/internal/pwmigrate"
	"github.com/shibukawa/popcornweb/plugin/auth"
	"github.com/shibukawa/popcornweb/pw"
	"github.com/shibukawa/popcornweb/pwruntime"
	"github.com/shibukawa/popcornweb/sessionstore"
	_ "github.com/shibukawa/popcornweb/sessionstore/sqlite"
	"github.com/shibukawa/tinybind-go/configbind"

	_ "github.com/shibukawa/popcornweb/authstate/sqlite"
	_ "github.com/shibukawa/tinygodriver/database/sql/sqlite"
)

const (
	clientRedirect = "http://127.0.0.1:9/callback"
	writeScope     = "notes:write"
)

// deployment is the one application this test binary builds, and the MCP
// client's metadata document, served on loopback as a development client.
type deployment struct {
	origin   string
	clientID string
}

var (
	once    sync.Once
	shared  *deployment
	buildEr error
)

func start(t *testing.T) *deployment {
	t.Helper()
	once.Do(func() { shared, buildEr = build() })
	if buildEr != nil {
		t.Fatalf("deployment: %v", buildEr)
	}
	return shared
}

// registerOperations is the application: one tool that needs a scope, and
// reports who called it.
func registerOperations() {
	pwruntime.DefaultCapabilities.RegisterTool(pwruntime.Tool{
		Name: "notes.add", Title: "Add a note", Scope: writeScope,
		InputSchema: `{"type":"object","properties":{"text":{"type":"string"}}}`,
		Call: func(ctx context.Context, _ []byte) (pwruntime.ToolOutcome, error) {
			return pwruntime.ToolOutcome{Text: "added by " + pwruntime.RequestAuthentication(ctx).Subject}, nil
		},
	})
}

func build() (*deployment, error) {
	directory, err := os.MkdirTemp("", "mcpe2e")
	if err != nil {
		return nil, err
	}
	provider, err := devidp.Start(context.Background(), "127.0.0.1:0", devidp.Config{
		Users: []devidp.User{{Key: "alice", Subject: "alice-subject", DisplayName: "Alice Example"}},
	}, devidp.Options{LoginUser: "alice-subject"})
	if err != nil {
		return nil, fmt.Errorf("identity provider: %w", err)
	}

	var handler http.Handler
	var handlerMu sync.RWMutex
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handlerMu.RLock()
		current := handler
		handlerMu.RUnlock()
		if current == nil {
			http.Error(w, "not ready", http.StatusServiceUnavailable)
			return
		}
		current.ServeHTTP(w, r)
	}))
	origin := strings.Replace(app.URL, "127.0.0.1", "localhost", 1)

	documents := http.NewServeMux()
	client := httptest.NewServer(documents)
	clientID := client.URL + "/client.json"
	documents.HandleFunc("/client.json", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"client_id": clientID, "client_name": "End To End Agent",
			"redirect_uris": []string{clientRedirect}, "token_endpoint_auth_method": "none",
		})
	})

	database := filepath.ToSlash(filepath.Join(directory, "mcp.db"))
	if err := applyFrameworkMigrations(directory, database); err != nil {
		return nil, err
	}
	credentials, err := provider.RegisterClient(devidp.ClientSpec{LoopbackRedirects: true})
	if err != nil {
		return nil, err
	}
	configPath, err := writeConfig(directory, provider.Issuer(), origin, database, credentials)
	if err != nil {
		return nil, err
	}
	registerOperations()
	pw.SetConfigLoadOptions(configbind.LoadOptions{
		Vendor: "popcornweb-mcp-e2e", Tool: "mcp-e2e", ExplicitConfigPath: configPath,
		Args: []string{}, Environ: []string{"APP_ENV=dev"},
	})
	built, err := pw.Middlewares(http.NotFoundHandler())
	if err != nil {
		return nil, fmt.Errorf("framework initialization: %w", err)
	}
	handlerMu.Lock()
	handler = built
	handlerMu.Unlock()
	return &deployment{origin: origin, clientID: clientID}, nil
}

func applyFrameworkMigrations(directory, database string) error {
	migrations := filepath.Join(directory, "migrations")
	if err := os.MkdirAll(migrations, 0o750); err != nil {
		return err
	}
	sessionMigration, err := sessionstore.MigrationSQL("sqlite", "popcornweb_session")
	if err != nil {
		return err
	}
	authMigration, err := auth.MigrationSQL("sqlite")
	if err != nil {
		return err
	}
	for version, migration := range map[int]struct{ name, content string }{
		1: {sessionstore.MigrationName, sessionMigration},
		2: {auth.MigrationName, authMigration},
	} {
		name := fmt.Sprintf("%05d_%s.sql", version, migration.name)
		if err := os.WriteFile(filepath.Join(migrations, name), []byte(migration.content), 0o600); err != nil {
			return err
		}
	}
	sources, err := pwmigrate.Sources(migrations)
	if err != nil {
		return err
	}
	target, err := pwmigrate.Open("sqlite://" + database)
	if err != nil {
		return err
	}
	defer target.Close()
	_, err = pwmigrate.Apply(context.Background(), target, sources, pwmigrate.ActionUp, 0)
	return err
}

func writeConfig(directory, issuer, origin, database string, credentials devidp.Credentials) (string, error) {
	content := fmt.Sprintf(`
[server]
public.enabled = false
mcp = "/mcp"
mcp_origin = "%[2]s"
mcp_bundle = "none"
mcp_authorization_servers = ["%[2]s"]

[middleware.rdb]
enabled = true

[[middleware.rdb.connections]]
group = "default"
dsn = "sqlite://%[1]s"
connect_timeout = "5s"
max_open_conns = 1
max_idle_conns = 1

[session]
enabled = true
backend = "rdb"
cookie.name = "pw_session"
cookie.secure = false
keyring.secret = "2wcqk/sZ2troHw/eW31LrA8RKvZgUxUy6kgZ5ISdXGU="

[auth]
enabled = true
session.ttl = "1h"
session.idle_timeout = "30m"
mode = "oidc_only"
post_login_path = "/"

[auth.oidc]
issuer = "%[3]s"
client_id = "%[4]s"
client_secret = "%[5]s"
redirect_url = "%[2]s/auth/callback"
admission = "authenticated"
allow_loopback_http = true

[auth.server]
enabled = true
issuer = "%[2]s"
resources = ["%[2]s/mcp"]
`, database, origin, issuer, credentials.ID, credentials.Secret)
	path := filepath.Join(directory, "config.toml")
	return path, os.WriteFile(path, []byte(content), 0o600)
}
