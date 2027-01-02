//go:build pwdev

package pw

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/shibukawa/popcornweb/internal/devidpmount"
)

// /_pw/idp reaches the provider's listener with its path and query, a form post
// included, and everything else reaches the application.
func TestDevelopmentIdentityProviderIsForwardedOnTheOrigin(t *testing.T) {
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Location", "https://dev.example.ts.net/auth/callback")
		w.WriteHeader(http.StatusFound)
		_, _ = io.WriteString(w, r.Method+" "+r.URL.RequestURI()+" "+string(body))
	}))
	defer provider.Close()
	t.Setenv(devidpmount.UpstreamVar, provider.URL)
	handler := developmentIdentityProvider(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "application")
	}))

	request := httptest.NewRequest(http.MethodPost, "/_pw/idp/login?next=x", strings.NewReader("user=bob"))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusFound || recorder.Body.String() != "POST /_pw/idp/login?next=x user=bob" ||
		recorder.Header().Get("Location") != "https://dev.example.ts.net/auth/callback" {
		t.Fatalf("forwarded: %d %q %v", recorder.Code, recorder.Body.String(), recorder.Header())
	}
	for _, path := range []string{"/", "/_pw/idpx", "/auth/login"} {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
		if recorder.Body.String() != "application" {
			t.Errorf("%s reached %q", path, recorder.Body.String())
		}
	}
}

// With no listener named, nothing is forwarded.
func TestDevelopmentIdentityProviderNeedsAListener(t *testing.T) {
	t.Setenv(devidpmount.UpstreamVar, "")
	next := http.NotFoundHandler()
	if handler := developmentIdentityProvider(next); handler == nil {
		t.Fatal("nil handler")
	}
	recorder := httptest.NewRecorder()
	developmentIdentityProvider(next).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/_pw/idp/login", nil))
	if recorder.Code != http.StatusNotFound {
		t.Errorf("status %d", recorder.Code)
	}
}
