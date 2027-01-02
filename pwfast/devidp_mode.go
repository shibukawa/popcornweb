//go:build !pwdev

package pwfast

import "github.com/shibukawa/tinygodriver/fasthttp"

// developmentIdentityProvider serves nothing outside the pwdev build mode: no
// development identity provider is reachable through this build.
func developmentIdentityProvider(next fasthttp.RequestHandler) fasthttp.RequestHandler { return next }
