package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/shibukawa/popcornweb/contrib/jwt"
)

// Client ID Metadata Documents (CIMD), the registration MCP 2026-07-28
// prefers: a client's ID is an https URL, and the document at that URL names
// the client and its redirect URIs. Nothing is registered ahead of time.
//
// Fetching a URL a caller chose is a server-side request forgery risk (threat
// model A4), so the fetch:
//   - accepts https only (http to loopback in development)
//   - refuses any address that is not public: loopback, private, link-local
//     (which holds cloud metadata services), multicast and unspecified
//   - checks the address after resolution, at dial time, so DNS rebinding
//     cannot swap it
//   - follows no redirect
//   - bounds the time and the size

const (
	authMethodNone          = "none"
	authMethodPrivateKeyJWT = "private_key_jwt"
)

const (
	clientFetchTimeout = 5 * time.Second
	clientDocumentMax  = 64 << 10
	clientCacheTTL     = 5 * time.Minute
)

// clientDocument is the part of a client's metadata this server reads.
type clientDocument struct {
	ClientID     string   `json:"client_id"`
	ClientName   string   `json:"client_name"`
	ClientURI    string   `json:"client_uri"`
	RedirectURIs []string `json:"redirect_uris"`
	AuthMethod   string   `json:"token_endpoint_auth_method"`
	// JWKS or JWKSURI carry the keys of a private_key_jwt client, inline or
	// at an https URL.
	JWKS    json.RawMessage `json:"jwks"`
	JWKSURI string          `json:"jwks_uri"`
	// registered is true for a client that registered itself here, whose ID
	// names no host.
	registered bool
}

// Host is the client ID's host, which the consent page shows a person in
// place of a name the client chose for itself (threat model A5).
func (c clientDocument) Host() string {
	parsed, _ := url.Parse(c.ClientID)
	if parsed == nil {
		return ""
	}
	return parsed.Host
}

// errClientFetchLimited is a fetch refused because the process has made too
// many uncached ones in this window.
var errClientFetchLimited = errors.New("client metadata fetches are over their limit")

type clientResolver struct {
	development bool
	// admitFetch, when set, is asked before every uncached fetch.
	admitFetch func(context.Context) bool
	http       *http.Client
	mu         sync.Mutex
	cache      map[string]cachedClient
	keyCache   map[string]cachedKeys
}

type cachedClient struct {
	document clientDocument
	until    time.Time
}

func newClientResolver(development bool) *clientResolver {
	resolver := &clientResolver{development: development, cache: map[string]cachedClient{}, keyCache: map[string]cachedKeys{}}
	dialer := &net.Dialer{Timeout: clientFetchTimeout}
	transport := &http.Transport{
		Proxy: nil, // a proxy would make the address check meaningless
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(address)
			if err != nil {
				return nil, err
			}
			addresses, err := net.DefaultResolver.LookupIPAddr(ctx, host)
			if err != nil {
				return nil, err
			}
			for _, candidate := range addresses {
				if resolver.forbidden(candidate.IP) {
					continue
				}
				return dialer.DialContext(ctx, network, net.JoinHostPort(candidate.IP.String(), port))
			}
			return nil, fmt.Errorf("client metadata host %s has no public address", host)
		},
		TLSHandshakeTimeout:    clientFetchTimeout,
		ResponseHeaderTimeout:  clientFetchTimeout,
		MaxResponseHeaderBytes: 16 << 10,
	}
	resolver.http = &http.Client{
		Transport: transport,
		Timeout:   clientFetchTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return errors.New("client metadata may not redirect")
		},
	}
	return resolver
}

// forbidden refuses every address that is not a public unicast one. In
// development a client on this machine (an MCP inspector, a CLI) is allowed,
// and nothing else is.
func (r *clientResolver) forbidden(ip net.IP) bool {
	if ip.IsLoopback() {
		return !r.development
	}
	return ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsInterfaceLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() ||
		// 100.64.0.0/10, carrier-grade NAT, is not covered by IsPrivate.
		(ip.To4() != nil && ip.To4()[0] == 100 && ip.To4()[1]&0xc0 == 64)
}

// checkClientID accepts an https URL with a path, as CIMD requires, or an
// http URL on loopback in development.
func (r *clientResolver) checkClientID(clientID string) error {
	parsed, err := url.Parse(clientID)
	if err != nil || parsed.Host == "" || parsed.User != nil || parsed.Fragment != "" {
		return errors.New("client_id must be the URL of the client's metadata document")
	}
	switch {
	case parsed.Scheme == "https":
	case parsed.Scheme == "http" && r.development && isLoopbackHost(parsed.Hostname()):
	default:
		return errors.New("client_id must be an https URL")
	}
	if parsed.Path == "" || parsed.Path == "/" {
		return errors.New("client_id must name a document, not a bare origin")
	}
	return nil
}

// resolve fetches and validates a client's metadata, from cache when fresh.
func (r *clientResolver) resolve(ctx context.Context, clientID string) (clientDocument, error) {
	if err := r.checkClientID(clientID); err != nil {
		return clientDocument{}, err
	}
	r.mu.Lock()
	if cached, ok := r.cache[clientID]; ok && time.Now().Before(cached.until) {
		r.mu.Unlock()
		return cached.document, nil
	}
	r.mu.Unlock()
	if r.admitFetch != nil && !r.admitFetch(ctx) {
		return clientDocument{}, errClientFetchLimited
	}

	body, err := r.fetch(ctx, clientID)
	if err != nil {
		return clientDocument{}, err
	}
	var document clientDocument
	if err := json.Unmarshal(body, &document); err != nil {
		return clientDocument{}, errors.New("client metadata is not a JSON object")
	}
	if err := validateClientDocument(clientID, document); err != nil {
		return clientDocument{}, err
	}
	r.mu.Lock()
	if len(r.cache) > 1024 {
		r.cache = map[string]cachedClient{}
	}
	r.cache[clientID] = cachedClient{document: document, until: time.Now().Add(clientCacheTTL)}
	r.mu.Unlock()
	return document, nil
}

func validateClientDocument(clientID string, document clientDocument) error {
	// The document must claim the URL it was fetched from, so one client's
	// document cannot stand in for another's.
	if document.ClientID != clientID {
		return errors.New("client metadata names a different client_id")
	}
	if len(document.RedirectURIs) == 0 {
		return errors.New("client metadata lists no redirect_uris")
	}
	// A public client (none), which is what most MCP clients are, or one that
	// signs a client assertion with a key it publishes (private_key_jwt). A
	// client that expects another method is refused, rather than served
	// without the authentication it expects.
	switch document.AuthMethod {
	case "", authMethodNone:
	case authMethodPrivateKeyJWT:
		if (len(document.JWKS) == 0) == (document.JWKSURI == "") {
			return errors.New("client metadata for private_key_jwt must carry exactly one of jwks and jwks_uri")
		}
		if document.JWKSURI != "" {
			parsed, err := url.Parse(document.JWKSURI)
			if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil || parsed.Fragment != "" {
				return errors.New("client metadata jwks_uri must be an https URL")
			}
		}
	default:
		return errors.New("client metadata asks for token_endpoint_auth_method " + document.AuthMethod + "; only none and private_key_jwt are supported")
	}
	for _, uri := range document.RedirectURIs {
		if err := checkRedirectURI(uri); err != nil {
			return err
		}
	}
	return nil
}

// checkRedirectURI applies OAuth 2.1's rule: https, or http to a loopback
// address for a native app, or a private-use scheme for a native app. Never a
// fragment.
func checkRedirectURI(uri string) error {
	parsed, err := url.Parse(uri)
	if err != nil || parsed.Fragment != "" || parsed.Scheme == "" {
		return fmt.Errorf("redirect_uri %q is not a valid URI", uri)
	}
	switch {
	case parsed.Scheme == "https" && parsed.Host != "":
	case parsed.Scheme == "http" && isLoopbackHost(parsed.Hostname()):
	case strings.Contains(parsed.Scheme, ".") && parsed.Scheme != "http" && parsed.Scheme != "https":
		// A private-use scheme in reverse-domain form (RFC 8252 section 7.1).
	default:
		return fmt.Errorf("redirect_uri %q must be https, http to loopback, or a reverse-domain scheme", uri)
	}
	return nil
}

// allowsRedirect matches a requested redirect URI exactly against the client's
// list (threat model A2). A loopback http URI may differ in port, as RFC 8252
// section 7.3 requires, because a native app picks its port at run time.
func (c clientDocument) allowsRedirect(requested string) bool {
	for _, registered := range c.RedirectURIs {
		if requested == registered {
			return true
		}
		want, err1 := url.Parse(registered)
		got, err2 := url.Parse(requested)
		if err1 != nil || err2 != nil || want.Scheme != "http" || got.Scheme != "http" ||
			!isLoopbackHost(want.Hostname()) || want.Hostname() != got.Hostname() {
			continue
		}
		if want.Path == got.Path && want.RawQuery == got.RawQuery {
			return true
		}
	}
	return false
}

// keys returns a private_key_jwt client's verification keys: its inline JWKS,
// or the one at its jwks_uri, fetched as its metadata is (same address
// checks, no redirects, bounded) and cached as long.
func (r *clientResolver) keys(ctx context.Context, document clientDocument) (*jwt.JWKS, error) {
	options := jwt.JWKSOptions{MaxBytes: clientDocumentMax, MaxKeys: 16}
	if len(document.JWKS) > 0 {
		return jwt.ParseJWKS(document.JWKS, options)
	}
	r.mu.Lock()
	if cached, ok := r.keyCache[document.JWKSURI]; ok && time.Now().Before(cached.until) {
		r.mu.Unlock()
		return cached.keys, nil
	}
	r.mu.Unlock()
	if r.admitFetch != nil && !r.admitFetch(ctx) {
		return nil, errClientFetchLimited
	}
	body, err := r.fetch(ctx, document.JWKSURI)
	if err != nil {
		return nil, err
	}
	keys, err := jwt.ParseJWKS(body, options)
	if err != nil {
		return nil, errors.New("client jwks_uri is not a usable JWKS")
	}
	r.mu.Lock()
	if len(r.keyCache) > 1024 {
		r.keyCache = map[string]cachedKeys{}
	}
	r.keyCache[document.JWKSURI] = cachedKeys{keys: keys, until: time.Now().Add(clientCacheTTL)}
	r.mu.Unlock()
	return keys, nil
}

type cachedKeys struct {
	keys  *jwt.JWKS
	until time.Time
}

// fetch GETs one document a client named, through the guarded transport.
func (r *clientResolver) fetch(ctx context.Context, target string) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Accept", "application/json")
	response, err := r.http.Do(request)
	if err != nil {
		return nil, fmt.Errorf("client metadata could not be fetched: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("client metadata answered %d", response.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, clientDocumentMax+1))
	if err != nil {
		return nil, err
	}
	if len(body) > clientDocumentMax {
		return nil, errors.New("client metadata is too large")
	}
	return body, nil
}
