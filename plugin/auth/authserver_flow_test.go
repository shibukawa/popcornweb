package auth

import (
	"strings"
	"testing"
)

// The consent page says that a grant covers the operations that ask for no
// scope, with or without scopes of its own; "know who you are" undersold it.
func TestConsentItemsNameTheUnscopedAccess(t *testing.T) {
	for _, scope := range []string{"", "rooms:bid"} {
		items := consentItems(scope)
		if !strings.Contains(items, "needs you signed in but asks for no particular permission") {
			t.Errorf("scope %q: %s", scope, items)
		}
		if scope != "" && !strings.Contains(items, "<code>rooms:bid</code>") {
			t.Errorf("the scope is not listed: %s", items)
		}
	}
	if items := consentItems(poppyBrowserScope); !strings.Contains(items, "full access") || strings.Contains(items, "no particular permission") {
		t.Errorf("the browser scope: %s", items)
	}
}
