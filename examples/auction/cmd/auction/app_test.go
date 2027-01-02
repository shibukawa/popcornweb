package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"auction/handlers"
	"auction/internal/lobby"
	"auction/pages"
	"auction/resources/me"

	"github.com/shibukawa/popcornweb/plugin/auth"
	"github.com/shibukawa/popcornweb/pw"
	"github.com/shibukawa/popcornweb/pwruntime"
	"github.com/shibukawa/popcornweb/pwtest"
	"github.com/shibukawa/popcornweb/testutil"
	"github.com/shibukawa/tinybind-go/configbind"
)

// The tests run the application as main wires it: the page tree on the
// handlers mux, the account resolver installed, a SQLite database migrated
// from migrations/, and a real OIDC sign-in against the development identity
// provider pw dev runs, with the roster in devidp.toml. Nobody is signed in by
// a shortcut, so the sign-in, the account provisioning at sign-in and the
// session are the ones a deployment has.
func TestMain(m *testing.M) {
	// Configuration comes from the test, not from a file next to it.
	pw.SetConfigLoadOptions(configbind.LoadOptions{
		Vendor: "popcornweb-test", Tool: "auction", FileName: "missing.toml",
		Args: []string{}, Environ: []string{},
	})
	handlers.RegisterAccounts()
	os.Exit(m.Run())
}

const origin = "http://127.0.0.1"

// app starts the application with what config.dev.toml turns on, on a
// database of its own.
func app(t *testing.T) *testutil.Server {
	t.Helper()
	return testutil.TestRun(t, mux(), func(config *testutil.Config) {
		config.Update(func(server *pw.ServerConfig) {
			server.Public.Enabled = false
			server.MCP = "/mcp"
			server.Origin = origin
		})
		config.Update(func(middleware *pw.MiddlewareConfig) {
			middleware.RDB = pw.RDBConfig{
				Enabled: true,
				Connections: []pw.RDBConnectionConfig{{
					DSN:            "sqlite://:memory:",
					ConnectTimeout: time.Second,
					MaxOpenConns:   1,
					MaxIdleConns:   1,
				}},
			}
		})
		config.Update(func(security *pw.SecurityConfig) {
			security.CSRF.Enabled = true
			security.CSRF.Include = []string{"/", "/rooms/**", "/_tool/**", "/auth/logout"}
		})
		config.Update(func(session *pw.SessionConfig) {
			session.Enabled = true
			session.Backend = "cookie"
			session.Retention = time.Hour
			session.Cookie.Secure = false
			session.Keyring.Secret = base64.StdEncoding.EncodeToString(make([]byte, 32))
		})
		config.Update(func(settings *auth.Config) {
			settings.Enabled = true
			settings.Backend = "rdb"
			settings.Mode = "oidc_only"
			settings.PostLoginPath = "/"
			settings.OIDC.Scopes = []string{"profile", "email"}
			settings.OIDC.IdentityClaim = "sub"
			settings.OIDC.Admission = "authenticated"
			settings.OIDC.AutoProvision = true
			settings.OIDC.AllowLoopbackHTTP = true
		})
	}, testutil.WithMigrations("../../migrations"), testutil.WithIdentityProvider(
		testutil.WithIdPConfig("../../devidp.toml"),
		testutil.WithLoginUser("alice"),
		testutil.WithIdPBinding(func(config *testutil.Config, idp testutil.IdPInfo) {
			config.Update(func(settings *auth.Config) {
				settings.OIDC.Issuer = idp.Issuer
				settings.OIDC.ClientID = idp.ClientID
				settings.OIDC.ClientSecret = idp.ClientSecret
			})
		}),
	))
}

// mux is the application's mux, composed once as main composes it.
var mux = sync.OnceValue(func() *pw.ServeMux {
	mux := handlers.Handlers()
	pages.Register(mux)
	return mux
})

// browser is a person with no script: it keeps cookies and follows
// redirects, which is all a sign-in and a form need.
type browser struct {
	t      *testing.T
	base   string
	client *http.Client
	csrf   string
}

// signIn follows the lobby's sign-in link as one of devidp.toml's users. The
// login sends the browser through the identity provider, which signs in the
// pre-selected user and returns it to the lobby.
func signIn(t *testing.T, server *testutil.Server, user string) *browser {
	t.Helper()
	server.LoginAs(t, user)
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	b := &browser{t: t, base: server.URL, client: &http.Client{Jar: jar}}
	if status, page := b.get("/auth/login?next=/"); status != http.StatusOK || !strings.Contains(page, "AUCTION ROOM") || !strings.Contains(page, "Log out") {
		t.Fatalf("%s signing in: %d\n%s", user, status, page)
	}
	return b
}

var csrfField = regexp.MustCompile(`name="_csrf" value="([^"]+)"`)

func (b *browser) read(response *http.Response, err error) (int, string) {
	b.t.Helper()
	if err != nil {
		b.t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		b.t.Fatal(err)
	}
	if match := csrfField.FindSubmatch(body); match != nil {
		b.csrf = string(match[1])
	}
	return response.StatusCode, string(body)
}

func (b *browser) get(path string) (int, string) {
	b.t.Helper()
	request, err := http.NewRequest(http.MethodGet, b.base+path, nil)
	if err != nil {
		b.t.Fatal(err)
	}
	request.Header.Set("Accept", "text/html")
	return b.read(b.client.Do(request))
}

// submit posts a form the page at path rendered: its fields, the tool it
// names, and the CSRF token every form carries.
func (b *browser) submit(path, operation string, fields url.Values) (int, string) {
	b.t.Helper()
	fields.Set("_action", operation)
	fields.Set("_csrf", b.csrf)
	request, err := http.NewRequest(http.MethodPost, b.base+path, strings.NewReader(fields.Encode()))
	if err != nil {
		b.t.Fatal(err)
	}
	request.Header.Set("Accept", "text/html")
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	// A browser names the page's origin on a POST, and CSRF checks it.
	request.Header.Set("Origin", b.base)
	return b.read(b.client.Do(request))
}

var inquiryForm = regexp.MustCompile(`<form method="post" action="(/_inquiry/[^"]+)"><input type="hidden" name="key" value="([^"]+)">`)

// answer answers the confirmation page a tool sent the browser to, which a
// person reads before a bid or closing a room, and follows where it leads.
func (b *browser) answer(page, answer string) (int, string) {
	b.t.Helper()
	match := inquiryForm.FindStringSubmatch(page)
	if match == nil {
		b.t.Fatalf("not a confirmation page:\n%s", page)
	}
	fields := url.Values{"key": {match[2]}, "answer": {answer}}
	request, err := http.NewRequest(http.MethodPost, b.base+match[1], strings.NewReader(fields.Encode()))
	if err != nil {
		b.t.Fatal(err)
	}
	request.Header.Set("Accept", "text/html")
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	// The page checks the answer came from the site's configured origin,
	// which the test server runs beside rather than on.
	request.Header.Set("Origin", origin)
	return b.read(b.client.Do(request))
}

// A host opens a room, a bidder joins and bids, and the host closes it. Every
// step is a form on a page that runs a tool and redirects back, and the page
// that comes back is a fresh load of the Resources.
func TestAuctionInTheBrowser(t *testing.T) {
	server := app(t)

	// Signing in provisioned the account, which the header reads back
	// through me.get.
	alice := signIn(t, server, "alice")
	if _, page := alice.get("/"); !strings.Contains(page, "alice@example.com") || !strings.Contains(page, "No rooms yet") ||
		!strings.Contains(page, `name="_action" value="rooms.create"`) {
		t.Fatalf("alice's empty lobby:\n%s", page)
	}

	// A tool that changes a room tells the lobby, which is what wakes the
	// pages' live feeds.
	changed, unsubscribe := lobby.Subscribe()
	defer unsubscribe()
	status, page := alice.submit("/", "rooms.create", url.Values{
		"title": {"Weekend <auction>"}, "subject": {"Wristwatch"},
		"subject_description": {"Runs fast"}, "starting_amount": {"10.50"},
	})
	// The tool's Next takes alice on to the room she opened.
	if status != http.StatusOK || !strings.Contains(page, "Weekend &lt;auction&gt;") || !strings.Contains(page, `server-action="rooms.close"`) &&
		!strings.Contains(page, `value="rooms.close"`) {
		t.Fatalf("after rooms.create, not on the room: %d\n%s", status, page)
	}
	if _, lobbyPage := alice.get("/"); !strings.Contains(lobbyPage, "Your room") || !strings.Contains(lobbyPage, `href="/rooms/1"`) {
		t.Fatalf("the lobby after rooms.create:\n%s", lobbyPage)
	}
	select {
	case <-changed:
	default:
		t.Error("rooms.create did not notify the lobby")
	}
	// The binder's checks are the tool's, so a bad figure is a 400.
	if status, page := alice.submit("/", "rooms.create", url.Values{
		"title": {"x"}, "subject": {"y"}, "starting_amount": {"ten"},
	}); status != http.StatusBadRequest {
		t.Errorf("a malformed starting amount: %d\n%s", status, page)
	}

	bob := signIn(t, server, "bob")
	if _, page := bob.get("/"); !strings.Contains(page, `name="room_id" value="1"`) || !strings.Contains(page, ">Join</button>") {
		t.Fatalf("bob's lobby offers no join:\n%s", page)
	}
	// Bidding before joining is refused by the tool, which is the record
	// rule: the page shows bob no bid form, and the tool refuses him anyway.
	if status, page := bob.submit("/rooms/1", "rooms.bid", url.Values{"room_id": {"1"}, "amount": {"20"}}); status != http.StatusUnprocessableEntity ||
		!strings.Contains(page, "join auction room 1 with rooms.join before bidding") {
		t.Errorf("a bid before joining: %d\n%s", status, page)
	}
	if status, page := bob.submit("/", "rooms.join", url.Values{"room_id": {"1"}}); status != http.StatusOK || !strings.Contains(page, `value="rooms.bid"`) {
		t.Errorf("after rooms.join, not on the room with its bid form: %d\n%s", status, page)
	}
	if _, page := bob.get("/"); !strings.Contains(page, ">Joined</a>") {
		t.Fatalf("the lobby after rooms.join:\n%s", page)
	}

	roomChanged, unsubscribeRoom := lobby.SubscribeRoom(1)
	defer unsubscribeRoom()
	status, page = bob.get("/rooms/1")
	if status != http.StatusOK || !strings.Contains(page, `value="rooms.bid"`) || strings.Contains(page, `value="rooms.close"`) {
		t.Fatalf("bob's room page: %d\n%s", status, page)
	}
	if status, page := bob.submit("/rooms/1", "rooms.bid", url.Values{"room_id": {"1"}, "amount": {"10.50"}}); status != http.StatusUnprocessableEntity ||
		!strings.Contains(page, "bid above the current amount of $10.50") {
		t.Errorf("a bid at the current amount: %d\n%s", status, page)
	}
	// A bid is money, so the form sends bob to the site's confirmation page
	// first. Declining it places nothing and returns him to the room.
	status, page = bob.submit("/rooms/1", "rooms.bid", url.Values{"room_id": {"1"}, "amount": {"12"}})
	if status != http.StatusOK || !strings.Contains(page, "Bid $12.00 on") || !strings.Contains(page, "A bid cannot be withdrawn.") {
		t.Fatalf("the bid's confirmation page: %d\n%s", status, page)
	}
	if status, page := bob.answer(page, "decline"); status != http.StatusOK || strings.Contains(page, "Bid by Bob") || !strings.Contains(page, `value="rooms.bid"`) {
		t.Fatalf("after declining the bid: %d\n%s", status, page)
	}
	// The room's activity is a live feed, which a document request renders in
	// full: the bid is in the page that comes back once bob confirms.
	_, page = bob.submit("/rooms/1", "rooms.bid", url.Values{"room_id": {"1"}, "amount": {"12"}})
	if status, page := bob.answer(page, "accept"); status != http.StatusOK ||
		!strings.Contains(page, "Bid by Bob") || !strings.Contains(page, `$12<span class="text-2xl sm:text-3xl">.00</span>`) {
		t.Fatalf("after rooms.bid: %d\n%s", status, page)
	}
	select {
	case <-roomChanged:
	default:
		t.Error("rooms.bid did not notify the room")
	}
	// Only the host closes a room. The page renders bob no close form, and
	// the tool refuses the post all the same.
	if status, page := bob.submit("/rooms/1", "rooms.close", url.Values{"room_id": {"1"}}); status != http.StatusUnprocessableEntity ||
		!strings.Contains(page, "only the host of auction room 1 can close it") {
		t.Errorf("bob closing alice's room: %d\n%s", status, page)
	}

	if _, page := alice.get("/rooms/1"); !strings.Contains(page, `value="rooms.message"`) || !strings.Contains(page, `value="rooms.close"`) {
		t.Fatalf("alice's host controls:\n%s", page)
	}
	if status, page := alice.submit("/rooms/1", "rooms.message", url.Values{"room_id": {"1"}, "message": {"Going once"}}); status != http.StatusOK {
		t.Fatalf("after rooms.message: %d\n%s", status, page)
	}
	// Closing cannot be undone, so alice confirms it, told who wins.
	status, page = alice.submit("/rooms/1", "rooms.close", url.Values{"room_id": {"1"}})
	if status != http.StatusOK || !strings.Contains(page, "Bob wins at $12.00.") {
		t.Fatalf("the close's confirmation page: %d\n%s", status, page)
	}
	status, page = alice.answer(page, "accept")
	if status != http.StatusOK || !strings.Contains(page, "Bob won the lot") || !strings.Contains(page, "Going once") ||
		!strings.Contains(page, `data-room-status="closed"`) || strings.Contains(page, `value="rooms.close"`) {
		t.Fatalf("after rooms.close: %d\n%s", status, page)
	}
	// A closed room is no longer in the lobby.
	if _, page := bob.get("/"); strings.Contains(page, "Weekend &lt;auction&gt;") {
		t.Errorf("the closed room is still listed:\n%s", page)
	}

	// A room that is not there is the Resource's pw.ErrNotFound. An id that
	// breaks rooms.Get's own rule (min=1) is refused before the load runs, as
	// tools/call refuses it, and the route's decoding refuses one that is not
	// a number.
	if status, _ := alice.get("/rooms/99"); status != http.StatusNotFound {
		t.Errorf("a missing room: %d", status)
	}
	if status, _ := alice.get("/rooms/0"); status != http.StatusBadRequest {
		t.Errorf("room 0: %d", status)
	}
	if status, _ := alice.get("/rooms/abc"); status != http.StatusBadRequest {
		t.Errorf("a malformed room id: %d", status)
	}
}

// An open screen redraws when a tool changes what it shows: the tool tells
// internal/lobby, which wakes the page's live feed, and the feed reads the
// Resource again and delivers the result.
func TestLiveScreensRedrawAfterATool(t *testing.T) {
	server := app(t)
	alice := signIn(t, server, "alice")
	bob := signIn(t, server, "bob")

	// The lobby: a room alice opens appears on bob's screen.
	lobbyScreen := live(t, bob, "/")
	for !strings.Contains(lobbyScreen(), "No rooms yet") {
	}
	alice.submit("/", "rooms.create", url.Values{"title": {"Live"}, "subject": {"Vase"}, "starting_amount": {"1"}})
	for !strings.Contains(lobbyScreen(), "Vase") {
	}

	// The room: alice's comment appears on bob's screen.
	roomScreen := live(t, bob, "/rooms/1")
	for !strings.Contains(roomScreen(), "No bids or comments yet") {
	}
	if status, page := alice.submit("/rooms/1", "rooms.message", url.Values{"room_id": {"1"}, "message": {"Welcome, bidders"}}); status != http.StatusOK {
		t.Fatalf("rooms.message: %d\n%s", status, page)
	}
	for !strings.Contains(roomScreen(), "Welcome, bidders") {
	}
}

// live opens a page's delivery stream, as the browser runtime does for a
// screen with a live feed, and returns a function reading the next record.
// The stream opens with what the document would carry, then each value the
// feed yields.
func live(t *testing.T, b *browser, path string) func() string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	t.Cleanup(cancel)
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, b.base+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set(pw.ResponseModeHeader, pw.LiveResponseMode)
	response, err := b.client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { response.Body.Close() })
	if response.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(response.Body)
		t.Fatalf("live %s: %d\n%s", path, response.StatusCode, body)
	}
	records := bufio.NewScanner(response.Body)
	records.Buffer(make([]byte, 0, 64<<10), 1<<20)
	return func() string {
		t.Helper()
		if !records.Scan() {
			t.Fatalf("the live stream of %s ended: %v", path, records.Err())
		}
		return records.Text()
	}
}

// Anyone may look. A signed-out visitor sees the open rooms and a way to sign
// in where the forms would be, on the lobby and in a room alike, and reads the
// same rooms over GET /_r/. What is the caller's own stays behind sign-in.
func TestAnonymousVisitor(t *testing.T) {
	server := app(t)
	alice := signIn(t, server, "alice")
	alice.submit("/", "rooms.create", url.Values{"title": {"Open house"}, "subject": {"Clock"}, "starting_amount": {"3"}})

	visitor := &browser{t: t, base: server.URL, client: &http.Client{}}
	status, page := visitor.get("/")
	if status != http.StatusOK || !strings.Contains(page, "Open house") || !strings.Contains(page, `href="/auth/login?next=/"`) {
		t.Fatalf("the lobby for a signed-out visitor: %d\n%s", status, page)
	}
	if strings.Contains(page, "rooms.create") || strings.Contains(page, "rooms.join") || strings.Contains(page, "Log out") {
		t.Errorf("a signed-out visitor was shown a form only an account can use:\n%s", page)
	}
	status, page = visitor.get("/rooms/1")
	if status != http.StatusOK || !strings.Contains(page, "Clock") || !strings.Contains(page, "Sign in to bid") ||
		!strings.Contains(page, `href="/auth/login?next=%2Frooms%2F1"`) {
		t.Fatalf("a room for a signed-out visitor: %d\n%s", status, page)
	}
	if strings.Contains(page, "rooms.bid") || strings.Contains(page, "rooms.join") {
		t.Errorf("a signed-out visitor was shown a form only an account can use:\n%s", page)
	}
	if status, _ := visitor.get("/rooms/99"); status != http.StatusNotFound {
		t.Errorf("a room that does not exist: %d", status)
	}
	for path, want := range map[string]int{"/_r/rooms": http.StatusOK, "/_r/rooms/1": http.StatusOK, "/_r/me": http.StatusUnauthorized} {
		response, err := visitor.client.Get(server.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != want {
			t.Errorf("anonymous GET %s: %d, want %d", path, response.StatusCode, want)
		}
	}
}

// signedInAgent runs an Agent's requests with a signed-in browser's cookies,
// through the whole middleware chain a deployment has. The endpoint names no
// authorization server, so the session is how it knows who is calling.
type signedInAgent struct{ b *browser }

func (s signedInAgent) Exchange(request pwtest.Request) pwtest.Response {
	s.b.t.Helper()
	built, err := http.NewRequest(request.ResolvedMethod(), s.b.base+request.ResolvedTarget(), bytes.NewReader(request.Body))
	if err != nil {
		s.b.t.Fatal(err)
	}
	for _, header := range request.SortedHeader() {
		built.Header.Add(header.Name, header.Value)
	}
	response, err := s.b.client.Do(built)
	if err != nil {
		s.b.t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		s.b.t.Fatal(err)
	}
	return pwtest.Response{Status: response.StatusCode, Header: response.Header, Body: body}
}

// An agent reaches the same functions over MCP: it opens a room with a tool,
// reads the lobby and the room as Resources, and a person sees what it did.
func TestAgentOverMCP(t *testing.T) {
	server := app(t)
	alice := signIn(t, server, "alice")
	agent := pwtest.NewAgent(t, signedInAgent{alice}, "/mcp")
	tools := map[string]pwtest.Tool{}
	for _, tool := range agent.Tools() {
		tools[tool.Name] = tool
	}
	t.Logf("tools/list: %v", agent.ToolNames())

	created := callOperation(t, agent, tools, "rooms.create", `{"title":"From an agent","subject":"Lamp","starting_amount":"5"}`)
	if created.IsError || !strings.Contains(string(created.Structured), `"roomId":1`) ||
		created.Text != "Opened auction room 1 at $5.00." {
		t.Fatalf("rooms.create: %+v", created)
	}
	// The record rule reaches the agent as the tool's own message.
	if refused := callOperation(t, agent, tools, "rooms.bid", `{"room_id":1,"amount":"6"}`); !refused.IsError ||
		!strings.Contains(refused.Text, "join auction room 1 with rooms.join before bidding") {
		t.Errorf("the host bidding in their own room: %+v", refused)
	}

	// A bid is money, so an agent cannot agree to one: it is sent back with
	// the page where the person confirms, and its repeat of the same call
	// goes through once they have.
	bob := signIn(t, server, "bob")
	bob.submit("/rooms/1", "rooms.join", url.Values{"room_id": {"1"}})
	bobsAgent := pwtest.NewAgent(t, signedInAgent{bob}, "/mcp")
	asked := callOperation(t, bobsAgent, tools, "rooms.bid", `{"room_id":1,"amount":"6"}`)
	var inquiry struct {
		Inquiry struct{ URL, Summary string }
	}
	if err := json.Unmarshal(asked.Structured, &inquiry); err != nil || !asked.IsError ||
		!strings.HasPrefix(inquiry.Inquiry.URL, origin+"/_inquiry/") || inquiry.Inquiry.Summary != "Bid $6.00 on Lamp" {
		t.Fatalf("the agent's bid: %+v", asked)
	}
	_, page := bob.get(strings.TrimPrefix(inquiry.Inquiry.URL, origin))
	if status, page := bob.answer(page, "accept"); status != http.StatusOK || !strings.Contains(page, "Confirmed") {
		t.Fatalf("bob confirming the agent's bid: %d\n%s", status, page)
	}
	if placed := callOperation(t, bobsAgent, tools, "rooms.bid", `{"room_id":1,"amount":"6"}`); placed.IsError || placed.Text != "Bid $6.00 in auction room 1." {
		t.Fatalf("the agent's bid once confirmed: %+v", placed)
	}
	// The confirmation was for that one call.
	if again := callOperation(t, bobsAgent, tools, "rooms.bid", `{"room_id":1,"amount":"7"}`); !again.IsError || !strings.Contains(string(again.Structured), "/_inquiry/") {
		t.Errorf("a second bid without asking: %+v", again)
	}

	if read := agent.Read(origin + "/_r/rooms"); !strings.Contains(string(read.Data), `"title":"From an agent"`) ||
		!strings.Contains(string(read.Data), `"viewerIsCreator":true`) {
		t.Errorf("resources/read rooms: %+v %s", read, read.Data)
	}
	if read := agent.Read(origin + "/_r/me"); !strings.Contains(string(read.Data), `"email":"alice@example.com"`) {
		t.Errorf("resources/read me: %+v %s", read, read.Data)
	}

	// The page shows the same data.
	if _, page := alice.get("/"); !strings.Contains(page, "From an agent") {
		t.Errorf("the lobby does not show the agent's room:\n%s", page)
	}
}

// A person's bids are drawn only for them. The lobby links to them, the page
// marks the bid that leads, and a signed-out visitor is answered 401 with a
// way to sign in rather than an empty list.
func TestYourBids(t *testing.T) {
	server := app(t)
	alice := signIn(t, server, "alice")
	alice.submit("/", "rooms.create", url.Values{"title": {"Attic sale"}, "subject": {"Lamp"}, "starting_amount": {"3"}})
	bob := signIn(t, server, "bob")
	if status, page := bob.submit("/rooms/1", "rooms.join", url.Values{"room_id": {"1"}}); status != http.StatusOK {
		t.Fatalf("join: %d\n%s", status, page)
	}
	_, page := bob.submit("/rooms/1", "rooms.bid", url.Values{"room_id": {"1"}, "amount": {"5"}})
	if status, page := bob.answer(page, "accept"); status != http.StatusOK {
		t.Fatalf("bid: %d\n%s", status, page)
	}
	if _, page := bob.get("/"); !strings.Contains(page, `href="/me/bids"`) {
		t.Errorf("the lobby does not link to the bids:\n%s", page)
	}
	status, page := bob.get("/me/bids")
	if status != http.StatusOK || !strings.Contains(page, "Attic sale") || !strings.Contains(page, "$5<span") ||
		!strings.Contains(page, "Leading") || !strings.Contains(page, `href="/rooms/1"`) {
		t.Fatalf("bob's bids: %d\n%s", status, page)
	}
	if _, page := alice.get("/me/bids"); !strings.Contains(page, "No bids yet") {
		t.Errorf("alice sees bids that are not hers:\n%s", page)
	}

	visitor := &browser{t: t, base: server.URL, client: &http.Client{}}
	status, page = visitor.get("/me/bids")
	if status != http.StatusUnauthorized || !strings.Contains(page, "Sign in to continue") || strings.Contains(page, "Attic sale") {
		t.Fatalf("a signed-out visitor: %d\n%s", status, page)
	}
	response, err := visitor.client.Get(server.URL + "/_r/me/bids")
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusUnauthorized {
		t.Errorf("anonymous GET /_r/me/bids: %d", response.StatusCode)
	}
}

// An agent's token carries the account ID alone, so me.get names the account
// from what sign-in stored: the same name the rooms show the person.
func TestAgentTokenReadsTheStoredName(t *testing.T) {
	server := app(t)
	signIn(t, server, "alice")
	ctx := pwruntime.WithAuthentication(server.Context(), pwruntime.Authentication{
		Authenticated: true,
		Subject:       server.IdPInfo().Issuer + "|alice",
		Method:        auth.MethodBearer,
	})
	viewer, err := me.Get(ctx, me.GetInput{})
	if err != nil || viewer.DisplayName != "Alice" || viewer.Email != "alice@example.com" {
		t.Fatalf("me.get for a bearer caller: %+v, %v", viewer, err)
	}
}

// An MCP Apps host is shown the room page itself: the tool names it as its
// view, and the result carries the page drawn for alice, with no layout.
func TestAHostShowsTheRoomPage(t *testing.T) {
	server := app(t)
	alice := signIn(t, server, "alice")
	host := pwtest.NewAgent(t, signedInAgent{alice}, "/mcp").AsHost()
	tools := map[string]pwtest.Tool{}
	for _, tool := range host.Tools() {
		tools[tool.Name] = tool
	}
	// rooms.create is a tool of its own: its scope, rooms:host, keeps it out
	// of the rooms.write bundle that join and message share.
	if view := tools["rooms.create"].View; !strings.HasPrefix(view, "ui://") || !strings.HasSuffix(view, "/view/rooms.create") {
		t.Fatalf("rooms.create names no view: %+v", tools["rooms.create"])
	}
	if view := tools["rooms.write"].View; !strings.HasSuffix(view, "/view/rooms.write") {
		t.Errorf("the rooms.write bundle names no view: %+v", tools["rooms.write"])
	}
	created := host.Call("rooms.create", `{"title":"Shown to a host","subject":"Lamp","starting_amount":"5"}`)
	if created.IsError || created.Page != "/rooms/1" || !strings.Contains(created.PageHTML, "Shown to a host") {
		t.Fatalf("rooms.create: %+v", created)
	}
	// The whole document a browser gets for the room, drawn for alice, marked
	// for an app and based on the room's own address. Its forms carry no CSRF
	// token: the view sends them as tool calls.
	for _, want := range []string{`<html data-surface="app"`, `/rooms/1">`, "Alice", `name="_action" value="rooms.message"`} {
		if !strings.Contains(created.PageHTML, want) {
			t.Errorf("the page lacks %q:\n%s", want, created.PageHTML)
		}
	}
	if regexp.MustCompile(`name="_csrf" value="[^"]+"`).MatchString(created.PageHTML) {
		t.Errorf("a form carries a CSRF token:\n%s", created.PageHTML)
	}
	// A form in the view runs its operation, as the page's POST would, and the
	// page is drawn again with what it did.
	sent := host.Call("popcornweb.page.submit", `{"path":"/rooms/1","operation":"rooms.message","fields":{"room_id":"1","message":"Bidding is open"}}`)
	if sent.IsError || sent.Page != "/rooms/1" || !strings.Contains(sent.PageHTML, "Bidding is open") {
		t.Errorf("popcornweb.page.submit: %+v", sent)
	}
	// Only the operations the page's own forms name are reachable from it.
	if refused := host.Call("popcornweb.page.submit", `{"path":"/","operation":"rooms.close","fields":{"room_id":"1"}}`); !refused.IsError {
		t.Errorf("an operation the lobby's forms do not name: %+v", refused)
	}
	// rooms.get names no Page: it shows the room page, the one page that
	// loads rooms.Get, addressed by its id.
	if got := host.Call("rooms.get", `{"id":1}`); got.IsError || got.Page != "/rooms/1" {
		t.Errorf("rooms.get: %+v", got)
	}
	// A link inside the view draws the page it names.
	lobby := host.Call("popcornweb.page.render", `{"path":"/"}`)
	if lobby.IsError || !strings.Contains(lobby.PageHTML, "Shown to a host") {
		t.Errorf("popcornweb.page.render: %+v", lobby)
	}
}

// callOperation calls an operation by its ID however the endpoint exposes it:
// as a tool of its own, or as an action of the tool its risk tier shares
// (server.mcp_bundle = "tier", the default).
func callOperation(t *testing.T, agent *pwtest.Agent, tools map[string]pwtest.Tool, operation, arguments string) pwtest.ToolResult {
	t.Helper()
	if _, ok := tools[operation]; ok {
		return agent.Call(operation, arguments)
	}
	action := operation[strings.LastIndex(operation, ".")+1:]
	for name, tool := range tools {
		if !tool.ReadOnly && strings.Contains(string(tool.InputSchema), `"`+action+`"`) {
			return agent.Call(name, `{"action":"`+action+`","args":`+arguments+`}`)
		}
	}
	t.Fatalf("no tool carries %s: %v", operation, agent.ToolNames())
	return pwtest.ToolResult{}
}
