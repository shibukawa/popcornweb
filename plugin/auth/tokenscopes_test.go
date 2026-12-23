package auth

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestTokenScopes(t *testing.T) {
	for _, testCase := range []struct {
		name   string
		claims map[string]string
		want   []string
	}{
		{"RFC 9068 scope", map[string]string{"scope": `"users:read users:write"`}, []string{"users:read", "users:write"}},
		{"Entra scp", map[string]string{"scp": `"User.Read  Mail.Send"`}, []string{"User.Read", "Mail.Send"}},
		{"an array", map[string]string{"scp": `["a","b c"]`}, []string{"a", "b", "c"}},
		{"scope wins over scp", map[string]string{"scope": `"a"`, "scp": `"b"`}, []string{"a"}},
		{"none", map[string]string{}, nil},
		{"a number is not a scope", map[string]string{"scope": `7`}, nil},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			raw := map[string]json.RawMessage{}
			for name, value := range testCase.claims {
				raw[name] = json.RawMessage(value)
			}
			if got := TokenScopes(Claims{raw: raw}); !reflect.DeepEqual(got, testCase.want) {
				t.Errorf("TokenScopes = %q, want %q", got, testCase.want)
			}
		})
	}
}

func TestTokenAudience(t *testing.T) {
	for raw, want := range map[string][]string{
		`"https://app.example.com/mcp"`:             {"https://app.example.com/mcp"},
		`["https://a.example","https://b.example"]`: {"https://a.example", "https://b.example"},
		`7`: nil,
	} {
		got := tokenAudience(Claims{raw: map[string]json.RawMessage{"aud": json.RawMessage(raw)}})
		if !reflect.DeepEqual(got, want) {
			t.Errorf("tokenAudience(%s) = %q, want %q", raw, got, want)
		}
	}
	if got := tokenAudience(Claims{raw: map[string]json.RawMessage{}}); got != nil {
		t.Errorf("no aud: %q", got)
	}
}
