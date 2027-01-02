package auth

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/shibukawa/popcornweb/pwruntime"
)

// Without an AccountLookup an agent's token names the account alone, which
// startup says; with one it says nothing.
func TestStartupSaysWhenNoAccountLookupNamesAgents(t *testing.T) {
	warned := func() string {
		var buffer bytes.Buffer
		backend := pwruntime.NewLogBackend(pwruntime.LevelInfo, pwruntime.NewSlogSink(slog.NewJSONHandler(&buffer, nil)))
		warnWithoutAccountLookup(pwruntime.WithLogBackend(context.Background(), backend))
		return buffer.String()
	}
	SetAccountLookup(nil)
	t.Cleanup(func() { SetAccountLookup(nil) })
	if got := warned(); !strings.Contains(got, "no display name or email") || !strings.Contains(got, "auth.SetAccountLookup") {
		t.Errorf("no warning without a lookup: %q", got)
	}
	SetAccountLookup(func(_ context.Context, id string) (Account, error) { return Account{ID: id}, nil })
	if got := warned(); got != "" {
		t.Errorf("a warning with a lookup installed: %q", got)
	}
}
