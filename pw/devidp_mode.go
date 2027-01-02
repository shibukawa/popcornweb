//go:build !pwdev

package pw

import "net/http"

// developmentIdentityProvider serves nothing outside the pwdev build mode: no
// development identity provider is reachable through this build, and
// /_pw/idp stays closed like the rest of the reserved namespace.
func developmentIdentityProvider(next http.Handler) http.Handler { return next }
