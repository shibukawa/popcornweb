//go:build !pwdev

package auth

// devRelaxationBuilt reports whether this binary contains the development
// relaxation. It is the build lock of policy:dev-token-relaxation, and it is the
// only one of the four that is structural: in this build the relaxed verifier is
// not code that fails to run, it is code that is not here.
const devRelaxationBuilt = false

// devAdmits is the relaxed path. In this build there is none, so every caller
// falls through to ordinary verification.
func (v *bearerVerifier) devAdmits(Exchange) (Identity, bool) {
	return Identity{}, false
}

// markDevResponse is a no-op here, because no response in this build was
// admitted without verification.
func markDevResponse(Exchange) {}
