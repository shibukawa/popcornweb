package devidpmount

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestParseUpstreamAcceptsOnlyAnHTTPLoopbackListener(t *testing.T) {
	for raw, want := range map[string]bool{
		"http://127.0.0.1:5000":   true,
		"http://[::1]:5000/":      true,
		"":                        false,
		"https://127.0.0.1:5000":  false,
		"http://10.0.0.1:5000":    false,
		"http://example.com:5000": false,
		"http://127.0.0.1:5000/x": false,
	} {
		if _, ok := parseUpstream(raw); ok != want {
			t.Errorf("parseUpstream(%q) = %v, want %v", raw, ok, want)
		}
	}
}

// The application's calls to the issuer go to the listener with the path kept,
// and a call anywhere else is untouched.
func TestHTTPClientSendsIssuerCallsToTheListener(t *testing.T) {
	listener := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "listener "+r.URL.Path)
	}))
	defer listener.Close()
	elsewhere := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "elsewhere")
	}))
	defer elsewhere.Close()
	upstream, ok := parseUpstream(listener.URL)
	if !ok {
		t.Fatal("the test listener was refused")
	}
	client := clientFor("https://dev.example.ts.net/_pw/idp/", upstream)
	if client == nil {
		t.Fatal("no client for an issuer on the prefix")
	}
	read := func(target string) string {
		response, err := client.Get(target)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		body, _ := io.ReadAll(response.Body)
		return string(body)
	}
	if got := read("https://dev.example.ts.net/_pw/idp/.well-known/openid-configuration"); got != "listener /_pw/idp/.well-known/openid-configuration" {
		t.Errorf("discovery went to %q", got)
	}
	if got := read(elsewhere.URL + "/_pw/idp/token"); got != "elsewhere" {
		t.Errorf("another host went to %q", got)
	}
	if clientFor("https://idp.example.com", upstream) != nil {
		t.Error("an issuer off the prefix got a rewriting client")
	}
}
