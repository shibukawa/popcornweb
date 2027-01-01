package pwfast

import (
	"strings"
	"testing"

	"github.com/shibukawa/popcornweb/pwruntime"
	"github.com/shibukawa/tinygodriver/fasthttp"
)

// The declaration is read off the pattern this transport's mux recorded, so a
// page that needs an account answers a signed-out caller with 401 here too.
func TestASignInRequiredPageRefusesASignedOutCallerOnThisTransport(t *testing.T) {
	pwruntime.ResetPageAccess()
	pwruntime.RegisterPageAccess("GET /me/bids", pwruntime.PageAccess{SignIn: pwruntime.SignInRequired, Title: "Your bids"})
	pwruntime.SetSignInURL(func(path string) string { return "/auth/login?next=" + path })
	t.Cleanup(func() {
		pwruntime.ResetPageAccess()
		pwruntime.SetSignInURL(nil)
	})
	mux := NewServeMux()
	mux.HandleFunc("GET /me/bids", func(r *fasthttp.RequestCtx) {
		WriteHTMLChain(r, nil, staticFragment(`<main>every bid</main>`))
	})
	status, _, body := serveRaw(t, mux.Handler, "/me/bids", "Accept: application/json\r\n")
	if status != fasthttp.StatusUnauthorized {
		t.Fatalf("status %d, want 401:\n%s", status, body)
	}
	if !strings.Contains(body, `"sign_in_url":"/auth/login?next=/me/bids"`) || strings.Contains(body, "every bid") {
		t.Errorf("body:\n%s", body)
	}
}
