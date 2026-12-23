package auth

import (
	"strings"
	"testing"
)

func TestLaxVerificationIsRefusedOutsideDevelopment(t *testing.T) {
	for _, testCase := range []struct {
		name   string
		config Config
		key    string
	}{
		{"an http JWT issuer", Config{Mode: ModeJWTOnly, JWT: JWTConfig{AllowLoopbackHTTP: true}}, "auth.jwt.allow_loopback_http"},
		{"an http OIDC issuer", Config{Mode: ModeOIDCOnly, OIDC: OIDCConfig{AllowLoopbackHTTP: true}}, "auth.oidc.allow_loopback_http"},
		{"an http OAuth provider", Config{Mode: ModeOAuthOnly, OAuth: OAuthConfig{AllowLoopbackHTTP: true}}, "auth.oauth.allow_loopback_http"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			err := refuseLaxVerification(testCase.config, false)
			if err == nil || !strings.Contains(err.Error(), testCase.key) || !strings.Contains(err.Error(), "only in development") {
				t.Errorf("error %v", err)
			}
			if err := refuseLaxVerification(testCase.config, true); err != nil {
				t.Errorf("development refused it: %v", err)
			}
		})
	}
	// A relaxation the selected mode does not read is not one this
	// deployment uses, so it is not refused here; validateShape reports it.
	if err := refuseLaxVerification(Config{Mode: ModeOIDCOnly, JWT: JWTConfig{AllowLoopbackHTTP: true}}, false); err != nil {
		t.Errorf("an unread setting: %v", err)
	}
	if err := refuseLaxVerification(Config{Mode: ModeOIDCOnly}, false); err != nil {
		t.Errorf("a strict configuration: %v", err)
	}
}
