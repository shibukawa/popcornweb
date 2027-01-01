package pw

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/shibukawa/popcornweb/pwruntime"
)

// declaring registers one page that needs an account, an error page showing
// the problem's title and sign-in link, and the sign-in providers.
func declaring(t *testing.T) *http.ServeMux {
	t.Helper()
	previous := registeredHTMLErrorPage()
	pwruntime.ResetPageAccess()
	pwruntime.RegisterPageAccess("GET /me/bids", PageAccess{SignIn: SignInRequired, Title: "Your bids"})
	pwruntime.SetSignInURL(func(path string) string { return "/auth/login?next=" + path })
	pwruntime.SetSignInChallenge(func(string) string {
		return `Bearer resource_metadata="https://example.test/.well-known/oauth-protected-resource/mcp"`
	})
	RegisterHTMLErrorPage(func(p Problem) HTMLFragment {
		return staticFragment(`<main><h1>` + p.Title + `</h1><a href="` + p.SignInURL + `">Sign in</a></main>`)
	})
	t.Cleanup(func() {
		pwruntime.ResetPageAccess()
		pwruntime.SetSignInURL(nil)
		pwruntime.SetSignInChallenge(nil)
		RegisterHTMLErrorPage(previous)
	})
	mux := http.NewServeMux()
	mux.HandleFunc("GET /me/bids", func(w http.ResponseWriter, r *http.Request) {
		WriteHTMLChain(w, r, nil, staticFragment(`<main>every bid</main>`))
	})
	return mux
}

// A page that needs an account answers a signed-out browser with 401 and the
// application's error page, naming the page and linking to the sign-in,
// rather than redirecting: the visitor sees where they are first.
func TestASignInRequiredPageAnswersABrowserWithASignInPage(t *testing.T) {
	mux := declaring(t)
	request := httptest.NewRequest(http.MethodGet, "/me/bids", nil)
	request.Header.Set("Accept", "text/html")
	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status %d, want 401", recorder.Code)
	}
	body := recorder.Body.String()
	for _, want := range []string{"Your bids", `href="/auth/login?next=/me/bids"`} {
		if !strings.Contains(body, want) {
			t.Errorf("the page is missing %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "every bid") {
		t.Errorf("the page was drawn for a signed-out visitor:\n%s", body)
	}
	if got := recorder.Header().Get("WWW-Authenticate"); !strings.Contains(got, "resource_metadata=") {
		t.Errorf("WWW-Authenticate = %q", got)
	}
	if got := recorder.Header().Get("Cache-Control"); !strings.Contains(got, "no-store") {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}
}

// An agent gets the same answer as a problem document.
func TestASignInRequiredPageAnswersAnAgentWithAProblem(t *testing.T) {
	mux := declaring(t)
	request := httptest.NewRequest(http.MethodGet, "/me/bids", nil)
	request.Header.Set("Accept", "application/json")
	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status %d, want 401", recorder.Code)
	}
	body := recorder.Body.String()
	for _, want := range []string{`"code":"sign_in_required"`, `"title":"Your bids"`, `"sign_in_url":"/auth/login?next=/me/bids"`} {
		if !strings.Contains(body, want) {
			t.Errorf("the problem is missing %s:\n%s", want, body)
		}
	}
	if got := recorder.Header().Get("WWW-Authenticate"); got == "" {
		t.Error("no WWW-Authenticate challenge")
	}
}

// Signed in, the page is drawn.
func TestASignInRequiredPageIsDrawnForAnAccount(t *testing.T) {
	mux := declaring(t)
	request := httptest.NewRequest(http.MethodGet, "/me/bids", nil)
	request = request.WithContext(pwruntime.WithAuthentication(request.Context(),
		pwruntime.Authentication{Authenticated: true, Method: "session", Subject: "alice"}))
	request.Header.Set("Accept", "text/html")
	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), "every bid") {
		t.Fatalf("status %d:\n%s", recorder.Code, recorder.Body.String())
	}
}
