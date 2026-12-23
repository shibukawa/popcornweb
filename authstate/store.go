// Package authstate provides expiring, single-use state storage for browser
// authentication flows.
package authstate

import (
	"context"
	"errors"
	"time"
)

var (
	ErrNotFound       = errors.New("authstate: state not found")
	ErrExpired        = errors.New("authstate: state expired")
	ErrAlreadyExists  = errors.New("authstate: state already exists")
	ErrLimitExceeded  = errors.New("authstate: store limit exceeded")
	ErrInvalidKey     = errors.New("authstate: invalid key")
	ErrInvalidExpiry  = errors.New("authstate: invalid expiry")
	ErrInvalidOptions = errors.New("authstate: invalid options")
	ErrCodec          = errors.New("authstate: codec failure")
	ErrUnavailable    = errors.New("authstate: backend unavailable")
)

// Store atomically persists and consumes expiring authentication state.
// Implementations must remove a value before a successful Take returns.
type Store[T any] interface {
	Put(ctx context.Context, key string, value T, expiresAt time.Time) error
	Take(ctx context.Context, key string) (T, error)
}

// Reader reads a value without consuming it. It is for state that is checked
// many times rather than redeemed once, such as a revocation list: Take would
// remove the very record that says a token is revoked. An expired value reads
// as ErrExpired or ErrNotFound, exactly as Take reports it.
//
// It is a separate interface so a single-use flow cannot reach it by accident.
// Every store in this module implements it; see AsReader.
type Reader[T any] interface {
	Get(ctx context.Context, key string) (T, error)
}

// AsReader returns the store's Reader, or false when it has none.
func AsReader[T any](store Store[T]) (Reader[T], bool) {
	reader, ok := store.(Reader[T])
	if typed, isTyped := store.(typedStore[T]); isTyped {
		_, ok = typed.raw.(RawReader)
	}
	return reader, ok
}

// Codec explicitly serializes values stored by durable Store implementations.
// Implementations must use a versioned, bounded format and must not include
// value contents in returned errors.
type Codec[T any] interface {
	Encode(value T) ([]byte, error)
	Decode(encoded []byte) (T, error)
}
