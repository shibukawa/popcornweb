package pw

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/shibukawa/popcornweb/pwruntime"
)

type callerKey struct{}

// The renderer draws a path through the handler beneath the MCP endpoint,
// under the MCP call's context, and follows the site's own redirects.
func TestPageRendererDrawsThroughTheHandler(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /old", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://app.example.com/new?x=1", http.StatusSeeOther)
	})
	mux.HandleFunc("GET /new", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		caller, _ := r.Context().Value(callerKey{}).(string)
		_, _ = io.WriteString(w, "<html><body>"+caller+" "+string(pwruntime.SurfaceOf(r.Context()))+" "+r.URL.RawQuery+"</body></html>")
	})
	mux.HandleFunc("GET /away", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://elsewhere.example/", http.StatusFound)
	})
	mux.HandleFunc("GET /data", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, "{}")
	})
	mux.HandleFunc("GET /missing", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, "<html>gone</html>")
	})
	render := pageRenderer(mux, "https://app.example.com")
	ctx := context.WithValue(context.Background(), callerKey{}, "alice")

	page, err := render(ctx, "/old")
	if err != nil || page.Path != "/new?x=1" || page.Status != http.StatusOK || !strings.Contains(page.HTML, "alice app x=1") {
		t.Errorf("redirect: %+v %v", page, err)
	}
	if page, err := render(ctx, "/missing"); err != nil || page.Status != http.StatusNotFound || !strings.Contains(page.HTML, "gone") {
		t.Errorf("the site's 404 page: %+v %v", page, err)
	}
	if _, err := render(ctx, "/away"); err == nil {
		t.Errorf("a redirect off the site was followed")
	}
	if _, err := render(ctx, "/data"); !errors.Is(err, pwruntime.ErrPageNotFound) {
		t.Errorf("a response that is not a page: %v", err)
	}
}

// A page drawn for an MCP App runs beneath the guard, so it asks the guard's
// rule: a protected path is refused to a caller with no account.
func TestPageRendererHonoursTheGuard(t *testing.T) {
	pwruntime.SetPathProtection(func(path string) bool { return path == "/members" })
	t.Cleanup(func() { pwruntime.SetPathProtection(nil) })
	mux := http.NewServeMux()
	mux.HandleFunc("GET /members", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, "<html>members</html>")
	})
	render := pageRenderer(mux, "https://app.example.com")
	if page, err := render(context.Background(), "/members?tab=1"); err != nil || page.Status != http.StatusUnauthorized || page.HTML != "" {
		t.Errorf("anonymous: %+v %v", page, err)
	}
	signedIn := pwruntime.WithAuthentication(context.Background(), pwruntime.Authentication{Authenticated: true, Method: "session", Subject: "alice"})
	if page, err := render(signedIn, "/members"); err != nil || page.Status != http.StatusOK {
		t.Errorf("signed in: %+v %v", page, err)
	}
}
