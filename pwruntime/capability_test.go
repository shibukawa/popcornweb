package pwruntime

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// These schemas are written in the shape tinybind's WantSchema produces:
// standalone 2020-12, a pointer as anyOf with null.
const (
	userInputSchema = `{"$schema":"https://json-schema.org/draft/2020-12/schema","type":"object",` +
		`"properties":{"id":{"type":"integer","minimum":1}},"required":["id"]}`
	searchInputSchema = `{"type":"object","properties":{` +
		`"q":{"type":"string"},` +
		`"limit":{"anyOf":[{"type":"integer"},{"type":"null"}]},` +
		`"active":{"type":"boolean"},` +
		`"ratio":{"type":"number"},` +
		`"tags":{"type":"array","items":{"type":"string"}},` +
		`"ids":{"type":"array","items":{"type":"integer"}}}}`
)

func readNothing(context.Context, []byte) ([]byte, error) { return []byte(`{}`), nil }

func callNothing(context.Context, []byte) (ToolOutcome, error) { return ToolOutcome{}, nil }

func TestURITemplateParsing(t *testing.T) {
	for _, testCase := range []struct {
		template string
		wantErr  string
	}{
		{"users/{id}", ""},
		{"users{?q,limit}", ""},
		{"orgs/{org}/users/{id}{?fields}", ""},
		{"settings", ""},
		{"users/{id", "unclosed"},
		{"users/{+path}", "only {name}"},
		{"users/{id}/{#frag}", "only {name}"},
		{"users{?q}/more", "must come last"},
		{"users/{a}{b}", "literal text between"},
		{"users/{id}/{id}", "appears twice"},
		{"users/{}", "only {name}"},
		{"users{?bad-name}", "bad variable"},
	} {
		t.Run(testCase.template, func(t *testing.T) {
			_, err := parseURITemplate(testCase.template)
			switch {
			case testCase.wantErr == "" && err != nil:
				t.Errorf("unexpected error: %v", err)
			case testCase.wantErr != "" && (err == nil || !strings.Contains(err.Error(), testCase.wantErr)):
				t.Errorf("error %v, want one containing %q", err, testCase.wantErr)
			}
		})
	}
}

func TestMatchResourceBuildsTypedArguments(t *testing.T) {
	set := &CapabilitySet{}
	set.RegisterResource(Resource{Name: "users.get", URITemplate: "users/{id}", InputSchema: userInputSchema, Read: readNothing})
	set.RegisterResource(Resource{Name: "users.me", URITemplate: "users/me", InputSchema: `{"type":"object"}`, Read: readNothing})
	set.RegisterResource(Resource{Name: "users.search", URITemplate: "users{?q,limit,active,ratio,tags,ids}", InputSchema: searchInputSchema, Read: readNothing})

	for _, testCase := range []struct {
		uri      string
		wantName string
		wantArgs string
		wantErr  string
	}{
		{"users/42", "users.get", `{"id":42}`, ""},
		{"users/007", "users.get", `{"id":7}`, ""},
		{"users/abc", "users.get", `{"id":"abc"}`, ""}, // passed on as a string, so the binder rejects it
		{"users/a%20b", "users.get", `{"id":"a b"}`, ""},
		{"users/me", "users.me", `{}`, ""}, // the more literal template wins
		{"users", "users.search", `{}`, ""},
		{"users?q=ann&limit=5&active=true&ratio=0.5", "users.search", `{"active":true,"limit":5,"q":"ann","ratio":0.5}`, ""},
		{"users?tags=a&tags=b", "users.search", `{"tags":["a","b"]}`, ""},
		{"users?tags=a,b&ids=1,2", "users.search", `{"ids":[1,2],"tags":["a","b"]}`, ""},
		{"users?limit=many", "users.search", `{"limit":"many"}`, ""},
		{"users?active=yes", "users.search", `{"active":"yes"}`, ""},
		{"users?nope=1", "", "", `unknown query parameter "nope"`},
		{"users?q=a&q=b", "", "", "takes one value"},
		{"users/42/teams", "", "", "resource not found"},
		{"users/", "", "", "resource not found"},
		{"users/42?q=x", "", "", "resource not found"}, // users/{id} has no query block
		{"orgs", "", "", "resource not found"},
	} {
		t.Run(testCase.uri, func(t *testing.T) {
			resource, args, err := set.MatchResource(testCase.uri)
			if testCase.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), testCase.wantErr) {
					t.Fatalf("error %v, want one containing %q", err, testCase.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if resource.Name != testCase.wantName || string(args) != testCase.wantArgs {
				t.Errorf("matched %s with %s, want %s with %s", resource.Name, args, testCase.wantName, testCase.wantArgs)
			}
		})
	}
}

func TestMatchResourceReportsBadValuesAsArgumentErrors(t *testing.T) {
	set := &CapabilitySet{}
	set.RegisterResource(Resource{Name: "users.search", URITemplate: "users{?q}", InputSchema: searchInputSchema, Read: readNothing})
	_, _, err := set.MatchResource("users?other=1")
	var argumentErr *ArgumentError
	if !errors.As(err, &argumentErr) {
		t.Errorf("error %v is not an ArgumentError", err)
	}
}

// A definition that breaks the rules is a generator bug, so registration
// panics and names it.
func TestRegistrationRefusesBrokenDefinitions(t *testing.T) {
	for _, testCase := range []struct {
		name     string
		register func(*CapabilitySet)
		wantErr  string
	}{
		{"a tool with no name", func(s *CapabilitySet) {
			s.RegisterTool(Tool{InputSchema: `{"type":"object"}`, Call: callNothing})
		}, "1 to 128"},
		{"a tool name with a space", func(s *CapabilitySet) {
			s.RegisterTool(Tool{Name: "users retire", InputSchema: `{"type":"object"}`, Call: callNothing})
		}, "may not contain"},
		{"a tool with no Call", func(s *CapabilitySet) {
			s.RegisterTool(Tool{Name: "users.retire", InputSchema: `{"type":"object"}`})
		}, "no Call"},
		{"a tool whose input schema is not an object", func(s *CapabilitySet) {
			s.RegisterTool(Tool{Name: "users.retire", InputSchema: `{"type":"string"}`, Call: callNothing})
		}, `"type": "object"`},
		{"a tool with no input schema", func(s *CapabilitySet) {
			s.RegisterTool(Tool{Name: "users.retire", Call: callNothing})
		}, "is empty"},
		{"a tool that is read-only and destructive", func(s *CapabilitySet) {
			s.RegisterTool(Tool{Name: "users.retire", InputSchema: `{"type":"object"}`, Call: callNothing,
				Annotations: Annotations{ReadOnly: true, Destructive: true}})
		}, "read-only and destructive"},
		{"a resource with no Read", func(s *CapabilitySet) {
			s.RegisterResource(Resource{Name: "users.get", URITemplate: "users/{id}", InputSchema: userInputSchema})
		}, "no Read"},
		{"a resource whose variable is not in its schema", func(s *CapabilitySet) {
			s.RegisterResource(Resource{Name: "users.get", URITemplate: "users/{uid}", InputSchema: userInputSchema, Read: readNothing})
		}, "{uid} is not a property"},
		{"a resource whose variable is an object", func(s *CapabilitySet) {
			s.RegisterResource(Resource{Name: "users.get", URITemplate: "users{?filter}", Read: readNothing,
				InputSchema: `{"type":"object","properties":{"filter":{"type":"object"}}}`})
		}, "scalar or an array of scalars"},
		{"a resource whose variable is an array of arrays", func(s *CapabilitySet) {
			s.RegisterResource(Resource{Name: "users.get", URITemplate: "users{?grid}", Read: readNothing,
				InputSchema: `{"type":"object","properties":{"grid":{"type":"array","items":{"type":"array"}}}}`})
		}, "scalar or an array of scalars"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			defer func() {
				recovered := recover()
				if recovered == nil || !strings.Contains(recovered.(string), testCase.wantErr) {
					t.Errorf("panic %v, want one containing %q", recovered, testCase.wantErr)
				}
			}()
			testCase.register(&CapabilitySet{})
		})
	}
}

func TestRegisteringAgainReplaces(t *testing.T) {
	set := &CapabilitySet{}
	set.RegisterTool(Tool{Name: "b", Title: "first", InputSchema: `{"type":"object"}`, Call: callNothing})
	set.RegisterTool(Tool{Name: "a", InputSchema: `{"type":"object"}`, Call: callNothing})
	set.RegisterTool(Tool{Name: "b", Title: "second", InputSchema: `{"type":"object"}`, Call: callNothing})
	tools := set.Tools()
	if len(tools) != 2 || tools[0].Name != "a" || tools[1].Title != "second" {
		t.Errorf("tools %+v", tools)
	}
	if tool, ok := set.Tool("b"); !ok || tool.Title != "second" {
		t.Errorf("Tool(b) = %+v, %v", tool, ok)
	}
	set.Reset()
	if len(set.Tools()) != 0 {
		t.Error("Reset left tools behind")
	}
}

func TestResourceMimeTypeDefaultsToJSON(t *testing.T) {
	set := &CapabilitySet{}
	set.RegisterResource(Resource{Name: "users.get", URITemplate: "users/{id}", InputSchema: userInputSchema, Read: readNothing})
	if got := set.Resources()[0].MimeType; got != "application/json" {
		t.Errorf("mime type %q", got)
	}
	if _, ok := set.Resources()[0].ConcreteURI(); ok {
		t.Error("a template with a path variable is not concrete")
	}
}

func TestToolFailureCarriesItsMessage(t *testing.T) {
	err := ToolFailure("that user is already retired")
	if message, ok := ToolFailureMessage(errors.Join(errors.New("context"), err)); !ok || message != "that user is already retired" {
		t.Errorf("message %q, %v", message, ok)
	}
	if _, ok := ToolFailureMessage(errors.New("SELECT failed")); ok {
		t.Error("an ordinary error has no caller-facing message")
	}
}
