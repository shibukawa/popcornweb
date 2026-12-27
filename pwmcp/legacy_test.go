package pwmcp

import (
	"encoding/json"
	"strings"
	"testing"
)

// A client of a 2025 revision opens with initialize and learns a session ID,
// which carries what it declared, so a later request is answered as that
// client without the server keeping anything.
func TestA2025ClientIsAnswered(t *testing.T) {
	s := mountedServer(t, nil)
	initialize := func(version, capabilities string) Response {
		return post(t, s, `{"jsonrpc":"2.0","id":0,"method":"initialize","params":{"protocolVersion":"`+version+
			`","capabilities":`+capabilities+`,"clientInfo":{"name":"host","version":"1"}}}`, headers())
	}

	response := initialize("2025-06-18", `{"extensions":{"io.modelcontextprotocol/ui":{"mimeTypes":["text/html;profile=mcp-app"]}}}`)
	got := decode(t, response)
	if got.Error != nil || string(got.Result["protocolVersion"]) != `"2025-06-18"` ||
		!strings.Contains(string(got.Result["serverInfo"]), `"name":"app"`) || got.Result["capabilities"] == nil {
		t.Fatalf("initialize: %+v %s", got.Error, response.Body)
	}
	if _, ok := got.Result["resultType"]; ok {
		t.Errorf("a 2025 result carries resultType: %s", response.Body)
	}
	host := response.SessionID
	if !strings.HasPrefix(host, sessionPrefix) {
		t.Fatalf("no session ID: %q", host)
	}
	if got := decode(t, initialize("2024-11-05", `{}`)); string(got.Result["protocolVersion"]) != `"2025-11-25"` {
		t.Errorf("an unknown version settles on the newest: %s", got.Result["protocolVersion"])
	}

	list := func(session string) wire {
		return decode(t, post(t, s, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`,
			headers(HeaderProtocolVersion, "2025-06-18", HeaderSessionID, session)))
	}
	hostList := list(host)
	if hostList.Error != nil || !strings.Contains(string(hostList.Result["tools"]), `"users.reorder"`) {
		t.Errorf("a host's session is shown the app-only tools: %+v %s", hostList.Error, hostList.Result["tools"])
	}
	for _, member := range []string{"resultType", "ttlMs", "cacheScope", "_meta"} {
		if _, ok := hostList.Result[member]; ok {
			t.Errorf("a 2025 result carries %s", member)
		}
	}
	plain := initialize("2025-11-25", `{}`).SessionID
	if strings.Contains(string(list(plain).Result["tools"]), `"users.reorder"`) {
		t.Errorf("a client that declared no MCP Apps is shown the app-only tools")
	}
	if strings.Contains(string(list("").Result["tools"]), `"users.reorder"`) {
		t.Errorf("a request with no session is shown the app-only tools")
	}

	call := decode(t, post(t, s, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"users.retire","arguments":{"id":1,"reason":"moved"}}}`,
		headers(HeaderProtocolVersion, "2025-11-25", HeaderSessionID, plain)))
	if call.Error != nil || !strings.Contains(string(call.Result["content"]), "User 1 is retired.") {
		t.Errorf("tools/call: %+v %v", call.Error, call.Result)
	}
	if ping := decode(t, post(t, s, `{"jsonrpc":"2.0","id":3,"method":"ping"}`, headers())); ping.Error != nil {
		t.Errorf("ping: %+v", ping.Error)
	}
	if response := post(t, s, `{"jsonrpc":"2.0","method":"notifications/initialized"}`, headers()); response.Status != 202 {
		t.Errorf("notifications/initialized: %d", response.Status)
	}
}

func TestA2025RequestOfAnUnknownVersionIsRefused(t *testing.T) {
	s := mountedServer(t, nil)
	response := post(t, s, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, headers(HeaderProtocolVersion, "2024-01-01"))
	got := decode(t, response)
	if response.Status != 400 || got.Error == nil || !strings.Contains(got.Error.Message, "2024-01-01") {
		t.Errorf("%d %s", response.Status, response.Body)
	}
}

// A 2026 request that forgot its _meta still names its revision in the
// header, and is refused as one rather than answered as a 2025 request.
func TestA2026RequestWithoutMetaIsStillRefused(t *testing.T) {
	s := mountedServer(t, nil)
	response := post(t, s, `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`,
		headers(HeaderProtocolVersion, ProtocolVersion, HeaderMethod, MethodToolsList))
	got := decode(t, response)
	if response.Status != 400 || got.Error == nil || !strings.Contains(got.Error.Message, "_meta") {
		t.Errorf("%d %s", response.Status, response.Body)
	}
}

func TestASessionIDCarriesOnlyWhatTheClientDeclared(t *testing.T) {
	declared := ClientCapabilities{Extensions: map[string]json.RawMessage{UIExtension: json.RawMessage(`{}`)}}
	session := decodeSession(encodeSession(legacySession{Version: "2025-06-18", Capabilities: declared}))
	if _, ok := session.Capabilities.Extension(UIExtension); !ok || session.Version != "2025-06-18" {
		t.Errorf("%+v", session)
	}
	for _, id := range []string{"", "someone-else's-session", sessionPrefix + "not base64!", sessionPrefix + "e30"} {
		if got := decodeSession(id); got.Version != "" || len(got.Capabilities.Extensions) != 0 {
			t.Errorf("%q: %+v", id, got)
		}
	}
}
