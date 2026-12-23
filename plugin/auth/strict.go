package auth

import (
	"fmt"
	"strings"

	"github.com/shibukawa/popcornweb/pwconfig"
)

// refuseLaxVerification refuses, outside development, every setting that
// authenticates people but loosens how their credentials are verified.
//
// A deployment may choose not to authenticate at all: an open website is a
// legitimate thing to serve. What it may not do outside development is turn
// authentication on and then weaken it, because a weakened check reads as
// protection that is not there. Each of these settings exists so that a
// local identity provider on http://localhost works under pw dev. That is
// also the only place it belongs.
//
// Admitting a token unverified, which a pw dev build does for a loopback
// request, has its own and stricter gate: it exists only in that build
// (jwtdev_pwdev.go), so no setting can open it anywhere else.
func refuseLaxVerification(config Config, development bool) error {
	if development {
		return nil
	}
	for _, setting := range []struct {
		on  bool
		key string
	}{
		{config.usesJWT() && config.JWT.AllowLoopbackHTTP, "auth.jwt.allow_loopback_http"},
		{config.usesOIDC() && config.OIDC.AllowLoopbackHTTP, "auth.oidc.allow_loopback_http"},
		{config.usesOAuth() && config.OAuth.AllowLoopbackHTTP, "auth.oauth.allow_loopback_http"},
	} {
		if setting.on {
			return fmt.Errorf("%s accepts an issuer over plain http, which loosens verification; it is allowed only in development (%s=%s), and %s is %q here",
				setting.key, pwconfig.EnvVar, pwconfig.EnvDevelopment, pwconfig.EnvVar, pwconfig.Env())
		}
	}
	// The built-in authorization server issues tokens bound to these URLs. Over
	// plain http a token, and the code that buys it, crosses the wire in the
	// clear, so the localhost exception checkIssuerURL makes is development's.
	if config.Server.Enabled {
		check := func(key, value string) error {
			if !strings.HasPrefix(strings.ToLower(value), "http://") {
				return nil
			}
			return fmt.Errorf("%s %q is plain http; it is allowed only in development (%s=%s), and %s is %q here",
				key, value, pwconfig.EnvVar, pwconfig.EnvDevelopment, pwconfig.EnvVar, pwconfig.Env())
		}
		if err := check("auth.server.issuer", config.Server.Issuer); err != nil {
			return err
		}
		if err := check("auth.server.id_jag.issuer", config.Server.IDJAG.Issuer); err != nil {
			return err
		}
		for _, resource := range config.Server.Resources {
			if err := check("auth.server.resources", resource); err != nil {
				return err
			}
		}
	}
	return nil
}
