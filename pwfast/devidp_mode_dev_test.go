//go:build pwdev

package pwfast

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/shibukawa/popcornweb/internal/devidpmount"
	"github.com/shibukawa/tinygodriver/fasthttp"
)

// /_pw/idp reaches the provider's listener with its path, query and form, and
// the provider's redirect comes back unfollowed.
func TestDevelopmentIdentityProviderIsForwardedOnTheOrigin(t *testing.T) {
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Location", "https://dev.example.ts.net/auth/callback")
		w.WriteHeader(http.StatusFound)
		_, _ = io.WriteString(w, r.Method+" "+r.URL.RequestURI()+" "+string(body))
	}))
	defer provider.Close()
	t.Setenv(devidpmount.UpstreamVar, provider.URL)
	handler := developmentIdentityProvider(func(r *fasthttp.RequestCtx) { r.SetBodyString("application") })

	ctx := &fasthttp.RequestCtx{}
	ctx.Request.Header.SetMethod(http.MethodPost)
	ctx.Request.SetRequestURI("/_pw/idp/login?next=x")
	ctx.Request.Header.SetContentType("application/x-www-form-urlencoded")
	ctx.Request.SetBodyString("user=bob")
	handler(ctx)
	if ctx.Response.StatusCode() != http.StatusFound || string(ctx.Response.Body()) != "POST /_pw/idp/login?next=x user=bob" ||
		string(ctx.Response.Header.Peek("Location")) != "https://dev.example.ts.net/auth/callback" {
		t.Fatalf("forwarded: %d %q %q", ctx.Response.StatusCode(), ctx.Response.Body(), ctx.Response.Header.Peek("Location"))
	}
	for _, path := range []string{"/", "/_pw/idpx", "/auth/login"} {
		ctx := &fasthttp.RequestCtx{}
		ctx.Request.SetRequestURI(path)
		handler(ctx)
		if string(ctx.Response.Body()) != "application" {
			t.Errorf("%s reached %q", path, ctx.Response.Body())
		}
	}
}
