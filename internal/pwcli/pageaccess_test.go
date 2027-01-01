package pwcli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shibukawa/popcornweb/pwruntime"
)

func inDirectory(t *testing.T, root string) {
	t.Helper()
	previous, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(root); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(previous) })
}

// A page's declaration is registered from its own package under its pattern.
func TestPageTreeRegistersAPagesAccess(t *testing.T) {
	root := writePageTreeFixture(t)
	// The fixture's module does not require the framework, so the declaration
	// names local stand-ins: it is read by its syntax, not by its type.
	writeTestFile(t, filepath.Join(root, "pages", "users", "id_", "page.go"), `package id_

type PageAccess struct {
	SignIn int
	Title  string
}

const SignInRequired = 2

var Access = PageAccess{SignIn: SignInRequired, Title: "A user"}

func LoadName(id string) (string, error) { return id, nil }
`)
	inDirectory(t, root)
	var output strings.Builder
	if err := generateCode(context.Background(), &output); err != nil {
		t.Fatalf("%v\n%s", err, output.String())
	}
	generated, err := os.ReadFile(filepath.Join(root, "pages", "users", "id_", "page_access_pw_gen.go"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(generated), `pwruntime.RegisterPageAccess("GET /users/{id}", Access)`) {
		t.Errorf("registration:\n%s", generated)
	}
	if _, err := os.Stat(filepath.Join(root, "pages", "page_access_pw_gen.go")); !os.IsNotExist(err) {
		t.Errorf("a page declaring nothing registered a declaration: %v", err)
	}
}

// The top page always answers, so it cannot be SignInRequired.
func TestPageTreeRefusesASignInRequiredTopPage(t *testing.T) {
	root := writePageTreeFixture(t)
	writeTestFile(t, filepath.Join(root, "pages", "page.go"), `package pages

type PageAccess struct{ SignIn int }

const SignInRequired = 2

var Access = PageAccess{SignIn: SignInRequired}
`)
	inDirectory(t, root)
	var output strings.Builder
	err := generateCode(context.Background(), &output)
	if err == nil || !strings.Contains(err.Error(), "the top page cannot be SignInRequired") {
		t.Errorf("a SignInRequired top page generated: %v\n%s", err, output.String())
	}
}

func TestReadPageAccess(t *testing.T) {
	directory := t.TempDir()
	for _, c := range []struct {
		name, source string
		want         pageAccess
		refused      string
	}{
		{"nothing declared", "package p\n", pageAccess{}, ""},
		{"optional", `package p
import "github.com/shibukawa/popcornweb/pw"
var Access = pw.PageAccess{SignIn: pw.SignInOptional}
`, pageAccess{Declared: true, SignIn: pwruntime.SignInOptional}, ""},
		{"required with scope, title and authorize", `package p
import "github.com/shibukawa/popcornweb/pw"
var Access = pw.PageAccess{SignIn: pw.SignInRequired, Scope: "account:read", Title: "Your bids", Authorize: mine}
`, pageAccess{Declared: true, SignIn: pwruntime.SignInRequired, Scope: "account:read", Title: "Your bids", Authorize: true}, ""},
		{"not a literal", `package p
var Access = access()
`, pageAccess{}, "must be a pw.PageAccess literal"},
		{"a sign-in that is not a constant", `package p
import "github.com/shibukawa/popcornweb/pw"
var Access = pw.PageAccess{SignIn: level}
`, pageAccess{}, "Access.SignIn must be"},
	} {
		file := filepath.Join(directory, strings.ReplaceAll(c.name, " ", "_")+".go")
		writeTestFile(t, file, c.source)
		got, err := readPageAccess(file)
		switch {
		case c.refused != "":
			if err == nil || !strings.Contains(err.Error(), c.refused) {
				t.Errorf("%s: %v, want a refusal containing %q", c.name, err, c.refused)
			}
		case err != nil:
			t.Errorf("%s: %v", c.name, err)
		case got != c.want:
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
}

// Each load that may need an account is one the declaration can draw.
func TestCheckPageAccessHoldsLoadsToTheDeclaration(t *testing.T) {
	resources := map[string]pageResource{
		"m/resources/me.Get":      {ID: "me.get", Scope: "account:read"},
		"m/resources/rooms.List":  {ID: "rooms.list", Public: true},
		"m/resources/notes.Get":   {ID: "notes.get", Authorize: true},
		"m/resources/status.Read": {ID: "status.read"},
	}
	loads := func(optional bool) []pageLoad {
		return []pageLoad{
			{Name: "viewer", Callee: "m/resources/me.Get", Optional: optional},
			{Name: "note", Callee: "m/resources/notes.Get", Optional: optional},
			{Name: "rooms", Callee: "m/resources/rooms.List"},
			{Name: "status", Callee: "m/resources/status.Read"},
		}
	}
	for _, c := range []struct {
		name     string
		access   pageAccess
		loads    []pageLoad
		problems int
		contains string
	}{
		{"SignInNone reading what needs an account", pageAccess{}, loads(false), 2, "declare var Access = pw.PageAccess{SignIn: pw.SignInOptional}"},
		{"SignInOptional with plain loads", pageAccess{SignIn: pwruntime.SignInOptional}, loads(false), 2, "write it `load viewer? = ...`"},
		{"SignInOptional with optional loads", pageAccess{SignIn: pwruntime.SignInOptional}, loads(true), 0, ""},
		{"SignInRequired", pageAccess{SignIn: pwruntime.SignInRequired}, loads(false), 0, ""},
	} {
		problems := checkPageAccess("/rooms", c.access, c.loads, resources)
		if len(problems) != c.problems {
			t.Errorf("%s: %d problems, want %d: %v", c.name, len(problems), c.problems, problems)
			continue
		}
		if c.contains != "" && !strings.Contains(strings.Join(problems, "\n"), c.contains) {
			t.Errorf("%s: %v, want %q", c.name, problems, c.contains)
		}
	}
}
