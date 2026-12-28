package auth

import (
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

// joinBrowserToPoppySession drives the three requests of a signed-out join
// against the running application: the browser loads the code, the agent
// authorizes it, and the browser submits it.
func joinBrowserToPoppySession(t *testing.T, appURL string) {
	t.Helper()
	agent := newPoppyAgent(t)
	origin := strings.ToLower(appURL)
	jar, _ := cookiejar.New(nil)
	browser := &http.Client{Jar: jar, Transport: navigating{http.DefaultTransport}}

	discovery, err := http.Get(appURL + "/.well-known/poppy.json")
	if err != nil {
		t.Fatal(err)
	}
	if document := readBody(t, discovery); !strings.Contains(document, `"browser_session_endpoint":"`+origin+poppyBrowserSessionPath+`"`) ||
		!strings.Contains(document, `"unscoped":true`) || !strings.Contains(document, `"browser-control"`) {
		t.Fatalf("poppy.json = %s", document)
	}

	page, err := browser.Get(appURL + poppyBrowserSessionPath)
	if err != nil {
		t.Fatal(err)
	}
	body := readBody(t, page)
	match := regexp.MustCompile(`name="code" value="([^"]+)"`).FindStringSubmatch(body)
	if page.StatusCode != http.StatusOK || match == nil || page.Header.Get("Cache-Control") != "no-store" ||
		!strings.Contains(page.Header.Get("Content-Security-Policy"), "frame-ancestors 'none'") {
		t.Fatalf("join page = %d %v %q", page.StatusCode, page.Header, body)
	}
	code := match[1]
	if findCookie(t, jar, appURL, "poppy_join") == nil {
		t.Fatal("no join cookie")
	}

	// Submitting before the agent authorized fails, and uses the code up.
	early, err := browser.PostForm(appURL+poppyBrowserSessionPath, url.Values{"code": {code}})
	if err != nil {
		t.Fatal(err)
	}
	if readBody(t, early); early.StatusCode != http.StatusBadRequest {
		t.Fatalf("an unauthorized code = %d", early.StatusCode)
	}
	if status := authorizeCode(t, agent, origin, code); status != http.StatusBadRequest {
		t.Fatalf("authorizing a used code = %d", status)
	}

	page, err = browser.Get(appURL + poppyBrowserSessionPath)
	if err != nil {
		t.Fatal(err)
	}
	code = regexp.MustCompile(`name="code" value="([^"]+)"`).FindStringSubmatch(readBody(t, page))[1]
	if status := authorizeCode(t, agent, origin, code); status != http.StatusNoContent {
		t.Fatalf("authorizing = %d", status)
	}
	// Another browser, without the join cookie, cannot use the code.
	stranger := &http.Client{Transport: navigating{http.DefaultTransport}}
	stolen, err := stranger.PostForm(appURL+poppyBrowserSessionPath, url.Values{"code": {code}})
	if err != nil {
		t.Fatal(err)
	}
	if readBody(t, stolen); stolen.StatusCode != http.StatusBadRequest {
		t.Fatalf("a code without its cookie = %d", stolen.StatusCode)
	}

	// The stranger used the code up, so the browser starts over.
	page, err = browser.Get(appURL + poppyBrowserSessionPath)
	if err != nil {
		t.Fatal(err)
	}
	code = regexp.MustCompile(`name="code" value="([^"]+)"`).FindStringSubmatch(readBody(t, page))[1]
	if status := authorizeCode(t, agent, origin, code); status != http.StatusNoContent {
		t.Fatalf("authorizing = %d", status)
	}
	joined, err := browser.PostForm(appURL+poppyBrowserSessionPath, url.Values{"code": {code}})
	if err != nil {
		t.Fatal(err)
	}
	readBody(t, joined)
	if joined.StatusCode != http.StatusOK || joined.Request.URL.Path != "/" {
		t.Fatalf("joining = %d at %s", joined.StatusCode, joined.Request.URL)
	}
	who, err := browser.Get(appURL + "/whoami")
	if err != nil {
		t.Fatal(err)
	}
	if body := readBody(t, who); body != agent.clientID+"#user-42:true" {
		t.Fatalf("the joined browser is %q", body)
	}

	// The operations endpoint needs the extension, and a reference it made.
	if status, body := postOperation(t, agent, origin, ""); status != http.StatusForbidden || !strings.Contains(body, "extension_required") {
		t.Errorf("without the extension = %d %s", status, body)
	}
	if status, body := postOperation(t, agent, origin, `"operations";v="3"`); status != http.StatusBadRequest || body != `{"error":"invalid_request"}` {
		t.Errorf("an unknown reference = %d %s", status, body)
	}
}

func postOperation(t *testing.T, agent *poppyAgent, origin, extensions string) (int, string) {
	t.Helper()
	header := agent.session(func(_, _, claims map[string]any) {
		claims["aud"], claims["htm"], claims["htu"] = origin, "POST", origin+poppyOperationsPath
	})
	request, _ := http.NewRequest("POST", origin+poppyOperationsPath, strings.NewReader(`{"ref":"op_unknown.1-r_x"}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set(headerPoppySession, header)
	request.Header.Set(headerPoppyVersion, "1.0")
	if extensions != "" {
		request.Header.Set(headerPoppyExtensions, extensions)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(response.Body)
	response.Body.Close()
	return response.StatusCode, string(body)
}

func authorizeCode(t *testing.T, agent *poppyAgent, origin, code string) int {
	t.Helper()
	header := agent.session(func(_, _, claims map[string]any) {
		claims["aud"], claims["htm"], claims["htu"] = origin, "POST", origin+poppyAuthorizePath
	})
	request, _ := http.NewRequest("POST", origin+poppyAuthorizePath, strings.NewReader(`{"code":"`+code+`"}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set(headerPoppySession, header)
	request.Header.Set(headerPoppyVersion, "1.0")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, response.Body)
	response.Body.Close()
	return response.StatusCode
}
