package main

import (
	"context"
	"log"

	"github.com/shibukawa/popcornweb/pw"
	"todo-popcornweb/handlers"
	"todo-popcornweb/pages"
	// Registers the engine the configured DSN names.
	_ "github.com/shibukawa/popcornweb/database/postgres"
)

func main() {
	servePprof()

	// Names the API document served at server.openapi_path and shown by the
	// reference UI at /docs. Without it both fall back to "Application API".
	if err := pw.SetOpenAPIInfo(pw.OpenAPIInfo{Title: "popcornweb", Version: "0.1.0"}); err != nil {
		log.Fatal(err)
	}

	// The page tree registers itself: every route below pages/ is discovered
	// at generation time. The resources/ and tools/ trees need no line here;
	// the generated bootstrap links them, and server.mcp serves them to MCP
	// clients from the same registry the page's load and forms use.
	mux := handlers.Handlers()
	pages.Register(mux)
	if err := pw.Run(context.Background(), mux); err != nil {
		log.Fatal(err)
	}
}
