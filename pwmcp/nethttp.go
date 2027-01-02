package pwmcp

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
)

// MaxBodyBytes bounds the body of one request. A JSON-RPC request names a
// tool and its arguments. Large data reaches a tool as a signed upload URL, not
// inline, so a few megabytes covers every legitimate request and refuses the
// rest before they are buffered.
const MaxBodyBytes = 4 << 20

// HTTPHandler serves the MCP endpoint over net/http. It only reads the request
// and writes the response. Every decision is Serve's, so the fasthttp
// transport, which wraps Serve the same way, answers identically.
//
// It does not check the Origin header. Endpoint, which knows the deployment's
// origin, does; an application serves an Endpoint, not a bare Server.
func (s *Server) HTTPHandler() http.Handler {
	return serveOverHTTP(s.Serve)
}

func serveOverHTTP(serve func(context.Context, Request) Response) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body []byte
		if r.Method == http.MethodPost {
			read, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxBodyBytes))
			if err != nil {
				var tooLarge *http.MaxBytesError
				if errors.As(err, &tooLarge) {
					w.WriteHeader(http.StatusRequestEntityTooLarge)
					return
				}
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			body = read
		}
		response := serve(r.Context(), Request{Method: r.Method, Header: r.Header.Get, Body: body})
		WriteHTTP(w, response)
	})
}

// WriteHTTP writes a Response to a net/http ResponseWriter.
//
// The body is already complete, so its length is declared. Without it net/http
// sends anything past its small buffer chunked, and a client behind a proxy
// that mishandles chunked JSON reads a cut-off tools/list it cannot tell from a
// whole one. The fasthttp transport declares the length through SetBody.
func WriteHTTP(w http.ResponseWriter, response Response) {
	if response.ContentType != "" {
		w.Header().Set("Content-Type", response.ContentType)
	}
	if response.Allow != "" {
		w.Header().Set("Allow", response.Allow)
	}
	if response.WWWAuthenticate != "" {
		w.Header().Set("WWW-Authenticate", response.WWWAuthenticate)
		w.Header().Set("Cache-Control", "no-store")
	}
	if response.AllowAnyOrigin {
		w.Header().Set("Access-Control-Allow-Origin", "*")
	}
	if response.CacheControl != "" {
		w.Header().Set("Cache-Control", response.CacheControl)
	}
	if response.RetryAfter != "" {
		w.Header().Set("Retry-After", response.RetryAfter)
	}
	if response.SessionID != "" {
		w.Header().Set(HeaderSessionID, response.SessionID)
	}
	if response.Location != "" {
		w.Header().Set("Location", response.Location)
	}
	if len(response.Body) > 0 {
		w.Header().Set("Content-Length", strconv.Itoa(len(response.Body)))
	}
	w.WriteHeader(response.Status)
	if len(response.Body) > 0 {
		_, _ = w.Write(response.Body)
	}
}

// DirectHTTPHandler serves the endpoint's direct entries, GET /_r/… and
// POST /_tool/…, over net/http.
func (e *Endpoint) DirectHTTPHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body []byte
		if r.Method == http.MethodPost {
			read, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxBodyBytes))
			if err != nil {
				var tooLarge *http.MaxBytesError
				if errors.As(err, &tooLarge) {
					w.WriteHeader(http.StatusRequestEntityTooLarge)
					return
				}
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			body = read
		}
		WriteHTTP(w, e.ServeDirect(r.Context(), DirectRequest{
			Method: r.Method, Path: r.URL.Path, RawQuery: r.URL.RawQuery, Header: r.Header.Get, Body: body,
		}))
	})
}
