package pwgen

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeTree(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

const toolTypes = `package users

type RetireInput struct{ ID int ` + "`input:\"id\"`" + ` }
type UserDetail struct{ ID int ` + "`json:\"id\"`" + ` }
`

func TestScanCapabilitiesReadsATool(t *testing.T) {
	dir := writeTree(t, map[string]string{
		"types.go": toolTypes,
		"retire.go": `package users

import (
	"context"

	"github.com/shibukawa/popcornweb/pw"
)

// Retire marks a user as retired.
// Their records are kept.
func Retire(ctx context.Context, in RetireInput) (pw.ToolResult[UserDetail], error) { return pw.ToolResult[UserDetail]{}, nil }

var RetireOptions = pw.ToolOptions{Title: "Retire", Scope: "users:write", Effect: pw.EffectAdditive, Idempotent: true, ClosedWorld: true, AppOnly: true, Page: "/users/{id}", PersonalData: true, Approval: true}

func helper() {}
`,
		"helpers.go": "package users\n\nfunc unexported() {}\n",
	})
	capabilities, err := ScanCapabilities(dir, KindTool, "users")
	if err != nil {
		t.Fatal(err)
	}
	if len(capabilities) != 1 {
		t.Fatalf("found %d capabilities", len(capabilities))
	}
	c := capabilities[0]
	want := Capability{
		Kind: KindTool, ID: "users.retire", Func: "Retire", File: c.File,
		Description: "Retire marks a user as retired.\nTheir records are kept.",
		Input:       "RetireInput", Output: "UserDetail", Summary: true,
		Title: "Retire", Scope: "users:write", Destructive: false, Idempotent: true, OpenWorld: false, AppOnly: true,
		Page: "/users/{id}", PersonalData: true, Approval: true,
	}
	if c != want {
		t.Errorf("got  %+v\nwant %+v", c, want)
	}
}

func TestScanCapabilitiesDefaultsAreCautious(t *testing.T) {
	dir := writeTree(t, map[string]string{
		"types.go":  toolTypes,
		"delete.go": "package users\n\nimport \"context\"\n\nfunc Delete(ctx context.Context, in RetireInput) (UserDetail, error) { return UserDetail{}, nil }\n",
	})
	capabilities, err := ScanCapabilities(dir, KindTool, "")
	if err != nil {
		t.Fatal(err)
	}
	c := capabilities[0]
	if c.ID != "delete" || !c.Destructive || c.Idempotent || !c.OpenWorld || c.AppOnly || c.Summary {
		t.Errorf("defaults %+v", c)
	}
}

func TestScanCapabilitiesReadsAResource(t *testing.T) {
	dir := writeTree(t, map[string]string{
		"types.go": "package users\n\ntype ListTeamsInput struct{ ID int `input:\"id\"` }\ntype Teams struct{ Names []string `json:\"names\"` }\n",
		"list_teams.go": `package users

import (
	"context"

	"github.com/shibukawa/popcornweb/pw"
)

const ListTeamsURI = "users/{id}/teams"

func ListTeams(ctx context.Context, in ListTeamsInput) (Teams, error) { return Teams{}, nil }

var ListTeamsOptions = pw.ResourceOptions{Public: true}
`,
	})
	capabilities, err := ScanCapabilities(dir, KindResource, "orgs.users")
	if err != nil {
		t.Fatal(err)
	}
	c := capabilities[0]
	if c.ID != "orgs.users.list_teams" || c.Func != "ListTeams" || c.URI != "users/{id}/teams" || !c.Public || c.Destructive {
		t.Errorf("%+v", c)
	}
}

// Each rule the tree enforces, and the message that tells the author what to
// do about it.
func TestScanCapabilitiesRefusesWhatBreaksTheTreeRules(t *testing.T) {
	signature := func(sig string) string {
		return "package users\n\nimport (\n\t\"context\"\n\n\t\"github.com/shibukawa/popcornweb/pw\"\n)\n\nvar _ = pw.ToolOptions{}\nvar _ context.Context\n\n" + sig + "\n"
	}
	for _, testCase := range []struct {
		name    string
		kind    CapabilityKind
		files   map[string]string
		wantErr string
	}{
		{"a second exported function", KindTool, map[string]string{
			"types.go":  toolTypes,
			"retire.go": signature("func Retire(ctx context.Context, in RetireInput) (UserDetail, error) { return UserDetail{}, nil }\nfunc Helper() {}"),
		}, "exported function Helper is not this file's tool"},
		{"an exported function in a helpers file", KindTool, map[string]string{
			"types.go":   toolTypes,
			"helpers.go": "package users\n\nfunc Format() string { return \"\" }\n",
		}, "exported function Format is not this file's tool"},
		{"no context", KindTool, map[string]string{
			"types.go":  toolTypes,
			"retire.go": signature("func Retire(in RetireInput) (UserDetail, error) { return UserDetail{}, nil }"),
		}, "must have the shape"},
		{"no error result", KindTool, map[string]string{
			"types.go":  toolTypes,
			"retire.go": signature("func Retire(ctx context.Context, in RetireInput) UserDetail { return UserDetail{} }"),
		}, "must have the shape"},
		{"another package's type", KindTool, map[string]string{
			"types.go":  toolTypes,
			"retire.go": signature("func Retire(ctx context.Context, in RetireInput) (context.Context, error) { return nil, nil }"),
		}, "must have the shape"},
		{"a type that is not declared here", KindTool, map[string]string{
			"types.go":  toolTypes,
			"retire.go": signature("func Retire(ctx context.Context, in Missing) (UserDetail, error) { return UserDetail{}, nil }"),
		}, "Missing, which must be a struct type declared in this package"},
		{"a resource returning pw.ToolResult", KindResource, map[string]string{
			"types.go": toolTypes,
			"get.go":   signature("const GetURI = \"users/{id}\"\nfunc Get(ctx context.Context, in RetireInput) (pw.ToolResult[UserDetail], error) { return pw.ToolResult[UserDetail]{}, nil }"),
		}, "pw.ToolResult is a tool's result"},
		{"a resource without a URI", KindResource, map[string]string{
			"types.go": toolTypes,
			"get.go":   signature("func Get(ctx context.Context, in RetireInput) (UserDetail, error) { return UserDetail{}, nil }"),
		}, `needs a URI template: const GetURI = "users/get"`},
		{"a URI template the runtime would refuse", KindResource, map[string]string{
			"types.go": toolTypes,
			"get.go":   signature("const GetURI = \"users/{+id}\"\nfunc Get(ctx context.Context, in RetireInput) (UserDetail, error) { return UserDetail{}, nil }"),
		}, "only {name}"},
		{"options that are not a literal", KindTool, map[string]string{
			"types.go":  toolTypes,
			"retire.go": signature("func Retire(ctx context.Context, in RetireInput) (UserDetail, error) { return UserDetail{}, nil }\nvar scope = \"x\"\nvar RetireOptions = pw.ToolOptions{Scope: scope}"),
		}, "RetireOptions.Scope must be a literal"},
		{"options of the wrong kind", KindTool, map[string]string{
			"types.go":  toolTypes,
			"retire.go": signature("func Retire(ctx context.Context, in RetireInput) (UserDetail, error) { return UserDetail{}, nil }\nvar RetireOptions = pw.ResourceOptions{}"),
		}, "must be a pw.ToolOptions{...} literal"},
		{"a page that is no path of the site", KindTool, map[string]string{
			"types.go":  toolTypes,
			"retire.go": signature("func Retire(ctx context.Context, in RetireInput) (UserDetail, error) { return UserDetail{}, nil }\nvar RetireOptions = pw.ToolOptions{Page: \"users/{id}\"}"),
		}, "RetireOptions.Page must be a path of this site's page tree"},
		{"a resource that asks the person", KindResource, map[string]string{
			"types.go": toolTypes,
			"get.go":   signature("const GetURI = \"users/{id}\"\nfunc Get(ctx context.Context, in RetireInput) (UserDetail, error) { return UserDetail{}, pw.Confirm(ctx, pw.Confirmation{}) }"),
		}, "a Resource cannot call pw.Confirm"},
		{"a resource option on a tool", KindTool, map[string]string{
			"types.go":  toolTypes,
			"retire.go": signature("func Retire(ctx context.Context, in RetireInput) (UserDetail, error) { return UserDetail{}, nil }\nvar RetireOptions = pw.ToolOptions{Public: true}"),
		}, "pw.ToolOptions has no field Public"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			_, err := ScanCapabilities(writeTree(t, testCase.files), testCase.kind, "users")
			if err == nil || !strings.Contains(err.Error(), testCase.wantErr) {
				t.Errorf("error %v, want one containing %q", err, testCase.wantErr)
			}
		})
	}
}

// A tool that calls pw.Confirm in its file asks the person, under whatever
// name the file imports pw, and one that only mentions another Confirm does
// not.
func TestScanCapabilitiesSeesConfirm(t *testing.T) {
	for _, testCase := range []struct {
		name string
		body string
		asks bool
	}{
		{"pw.Confirm", "import (\n\t\"context\"\n\n\t\"github.com/shibukawa/popcornweb/pw\"\n)\n\nfunc Retire(ctx context.Context, in RetireInput) (UserDetail, error) {\n\treturn UserDetail{}, pw.Confirm(ctx, pw.Confirmation{Summary: \"Retire\"})\n}\n", true},
		{"a renamed import, from a helper", "import (\n\t\"context\"\n\n\tweb \"github.com/shibukawa/popcornweb/pw\"\n)\n\nfunc Retire(ctx context.Context, in RetireInput) (UserDetail, error) { return UserDetail{}, ask(ctx) }\n\nfunc ask(ctx context.Context) error { return web.Confirm(ctx, web.Confirmation{}) }\n", true},
		{"another package's Confirm", "import (\n\t\"context\"\n\n\tpw \"example.com/other\"\n)\n\nfunc Retire(ctx context.Context, in RetireInput) (UserDetail, error) { return UserDetail{}, pw.Confirm(ctx) }\n", false},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			dir := writeTree(t, map[string]string{"types.go": toolTypes, "retire.go": "package users\n\n" + testCase.body})
			capabilities, err := ScanCapabilities(dir, KindTool, "users")
			if err != nil {
				t.Fatal(err)
			}
			if capabilities[0].Asks != testCase.asks {
				t.Errorf("Asks %t, want %t", capabilities[0].Asks, testCase.asks)
			}
		})
	}
}

func TestOperationFunc(t *testing.T) {
	for base, want := range map[string]string{"retire": "Retire", "list_teams": "ListTeams", "set-name": "SetName", "get": "Get"} {
		if got := operationFunc(base); got != want {
			t.Errorf("operationFunc(%q) = %q, want %q", base, got, want)
		}
	}
}

func TestCapabilityRegistrationIsFormattedGo(t *testing.T) {
	source, err := CapabilityRegistration("users", "example.test/app/tools/users", []Capability{
		{Kind: KindTool, ID: "users.retire", Func: "Retire", Input: "RetireInput", Output: "UserDetail", Summary: true, Destructive: true, OpenWorld: true},
		{Kind: KindResource, ID: "users.get", Func: "Get", Input: "GetInput", Output: "UserDetail", URI: "users/{id}"},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"BindObjectRetireInput(arguments)", "RetireInputSchema", "UserDetailSchema",
		"Structured: encode(nil, out.Structured), Text: out.Text",
		`URITemplate:  "users/{id}"`, "BindObjectGetInput(arguments)",
	} {
		if !strings.Contains(string(source), want) {
			t.Errorf("registration lacks %q:\n%s", want, source)
		}
	}
}
