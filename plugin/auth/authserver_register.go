package auth

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"
)

// Dynamic Client Registration (RFC 7591) lets a client register itself by
// posting its metadata, for hosts that cannot publish a Client ID Metadata
// Document. It is off unless auth.server.dynamic_registration turns it on,
// because anyone may register: a registered client proves nothing about
// itself, so the consent page names the host it returns to rather than the
// name it gave.
//
// Only public clients register, which is what MCP hosts are: PKCE protects
// their codes, and they hold no secret to issue or keep. A registration lives
// a day until a person approves the client once, and a year after that, so
// registrations nobody uses do not pile up.

const (
	registrationPath = "/oauth/register"

	// registeredClientPrefix marks a client ID this server issued. A client
	// ID that is a URL is a metadata document's.
	registeredClientPrefix = "dcr_"
	recordClient           = "client"

	registrationPendingTTL  = 24 * time.Hour
	registrationApprovedTTL = 365 * 24 * time.Hour
	// registrationsPerWindow bounds registrations from every address
	// together, beside the per-address limit, so a spread of addresses
	// cannot fill the store.
	registrationsPerWindow = 30
	registrationMaxBytes   = 16 << 10
	clientNameMaxRunes     = 100
)

// registrationEnabled reports whether the server takes registrations: the
// setting is on and the store can read a client's record without consuming
// it.
func (s *authServer) registrationEnabled() bool {
	return s.config.DynamicRegistration && s.revoked != nil
}

// client resolves a client ID: a registered client from the store, and any
// other by fetching its metadata document.
func (s *authServer) client(ctx context.Context, clientID string) (clientDocument, error) {
	if !strings.HasPrefix(clientID, registeredClientPrefix) {
		return s.clients.resolve(ctx, clientID)
	}
	if !s.registrationEnabled() {
		return clientDocument{}, errors.New("this server does not take registered clients")
	}
	record, err := s.revoked.Get(ctx, recordClient+":"+clientID)
	if err != nil || record.Kind != recordClient || record.Client == nil || !s.now().Before(record.ExpiresAt) {
		return clientDocument{}, errors.New("the client is not registered here, or its registration expired")
	}
	document := *record.Client
	document.registered = true
	return document, nil
}

// keepRegistration extends a registered client once a person approved it.
func (s *authServer) keepRegistration(ctx context.Context, clientID string) {
	if !strings.HasPrefix(clientID, registeredClientPrefix) {
		return
	}
	record, err := s.revoked.Get(ctx, recordClient+":"+clientID)
	if err != nil || record.Client == nil || record.ExpiresAt.Sub(s.now()) > registrationPendingTTL {
		return
	}
	if _, err := s.store.Take(ctx, recordClient+":"+clientID); err != nil {
		return
	}
	record.ExpiresAt = s.now().Add(registrationApprovedTTL)
	_ = s.put(ctx, recordClient, clientID, record)
}

type registrationRequest struct {
	RedirectURIs []string `json:"redirect_uris"`
	ClientName   string   `json:"client_name"`
	ClientURI    string   `json:"client_uri"`
	AuthMethod   string   `json:"token_endpoint_auth_method"`
	GrantTypes   []string `json:"grant_types"`
	Responses    []string `json:"response_types"`
}

func (s *authServer) handleRegistration(x Exchange) {
	if !allowMethod(x, "POST") {
		return
	}
	fail := func(code, description string) {
		writeOAuthJSON(x, 400, map[string]any{"error": code, "error_description": description})
	}
	if s.limit == nil {
		// no limiter: the store still bounds what one registration costs
	} else if count, err := s.limit.counter.Increment(x.Context(), "authserver:registrations", serverLimitWindow); err == nil && count > registrationsPerWindow {
		x.SetHeader("Retry-After", "60")
		writeOAuthJSON(x, 429, map[string]any{"error": "temporarily_unavailable", "error_description": "too many registrations; try again in a minute"})
		return
	}
	body, err := x.Body(registrationMaxBytes)
	var request registrationRequest
	if err != nil || json.Unmarshal(body, &request) != nil {
		fail("invalid_client_metadata", "the body must be a JSON object of client metadata")
		return
	}
	if len(request.RedirectURIs) == 0 || len(request.RedirectURIs) > 10 {
		fail("invalid_redirect_uri", "redirect_uris must list between one and ten URIs")
		return
	}
	for _, uri := range request.RedirectURIs {
		if err := checkRedirectURI(uri); err != nil {
			fail("invalid_redirect_uri", err.Error())
			return
		}
	}
	// A client that asked for a secret is registered as a public one and
	// told so, as RFC 7591 lets a server replace what it does not support.
	for _, grant := range request.GrantTypes {
		if grant != "authorization_code" && grant != "refresh_token" {
			fail("invalid_client_metadata", "only the authorization_code and refresh_token grants can be registered")
			return
		}
	}
	for _, response := range request.Responses {
		if response != "code" {
			fail("invalid_client_metadata", "only the code response type can be registered")
			return
		}
	}
	if request.ClientURI != "" {
		if parsed, err := url.Parse(request.ClientURI); err != nil || parsed.Scheme != "https" || parsed.Host == "" {
			request.ClientURI = ""
		}
	}
	id, err := randomToken()
	if err != nil {
		fail("server_error", "the client could not be registered")
		return
	}
	clientID := registeredClientPrefix + id
	document := clientDocument{ClientID: clientID, ClientName: cleanClientName(request.ClientName),
		ClientURI: request.ClientURI, RedirectURIs: slices.Clone(request.RedirectURIs), AuthMethod: authMethodNone}
	issued := s.now()
	if err := s.put(x.Context(), recordClient, clientID, serverRecord{Client: &document, ExpiresAt: issued.Add(registrationPendingTTL)}); err != nil {
		writeOAuthJSON(x, 503, map[string]any{"error": "temporarily_unavailable", "error_description": "the client could not be registered"})
		return
	}
	response := map[string]any{
		"client_id": clientID, "client_id_issued_at": issued.Unix(), "redirect_uris": document.RedirectURIs,
		"token_endpoint_auth_method": authMethodNone, "grant_types": []string{"authorization_code", "refresh_token"},
		"response_types": []string{"code"},
	}
	if document.ClientName != "" {
		response["client_name"] = document.ClientName
	}
	if document.ClientURI != "" {
		response["client_uri"] = document.ClientURI
	}
	writeOAuthJSON(x, 201, response)
}

// cleanClientName keeps a self-chosen name short and printable. It is shown
// only as a claim, beside the host the client returns to.
func cleanClientName(name string) string {
	var cleaned strings.Builder
	count := 0
	for _, r := range strings.TrimSpace(name) {
		if count == clientNameMaxRunes {
			break
		}
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			continue
		}
		cleaned.WriteRune(r)
		count++
	}
	return cleaned.String()
}

func writeOAuthJSON(x Exchange, status int, value any) {
	encoded, _ := json.Marshal(value)
	x.SetHeader("Content-Type", "application/json")
	x.SetHeader("Cache-Control", "no-store")
	x.Write(status, encoded)
}
