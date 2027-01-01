package pwcli

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/shibukawa/popcornweb/internal/pwcheck"
)

// pw check reads each page's declaration against the rest of the project.
func TestPageAccessIsChecked(t *testing.T) {
	root := writeScaffoldedProject(t, initOptions{Name: "fixture", Database: true, Auth: authOIDC})
	for path, content := range map[string]string{
		"site/layout.pw.html": "package site\n\nexport component Layout(children: html): html {\n<main>{children}</main>\n}\n",
		"site/page.pw.html": `package site

export component Page(): html {
<form server-action="rooms.bid"><button type="submit">Bid</button></form>
}
`,
		"site/page.go":              "package site\n\nimport \"github.com/shibukawa/popcornweb/pw\"\n\nvar Access = pw.PageAccess{SignIn: pw.SignInRequired}\n",
		"site/me/bids/page.pw.html": "package bids\n\nexport component Page(): html {\n<h1>bids</h1>\n}\n",
		"site/me/bids/page.go":      "package bids\n\nimport \"github.com/shibukawa/popcornweb/pw\"\n\nvar Access = pw.PageAccess{SignIn: pw.SignInRequired}\n",
		"site/rooms/page.pw.html": `package rooms

export component Page(): html {
<form server-action="rooms.bid"><button type="submit">Bid</button></form>
}
`,
		"site/rooms/page.go": "package rooms\n\nimport \"github.com/shibukawa/popcornweb/pw\"\n\nvar Access = pw.PageAccess{SignIn: pw.SignInOptional}\n",
		"tools/rooms/bid.go": `package rooms

import (
	"context"

	"github.com/shibukawa/popcornweb/pw"
)

type BidInput struct{}

type Bid struct{}

var BidOptions = pw.ToolOptions{Effect: pw.EffectAdditive, Scope: "rooms:bid"}

// Bid places a bid.
func Bid(_ context.Context, in BidInput) (Bid, error) { return Bid{}, nil }
`,
	} {
		target := filepath.Join(root, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			t.Fatal(err)
		}
		writeTestFile(t, target, content)
	}
	rewrite(t, filepath.Join(root, "config.dev.toml"), `(?m)^protection\.include = .*$`, `protection.include = ["/me/**"]`)
	manifest := filepath.Join(root, "popcornweb.toml")
	project, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatal(err)
	}
	project = regexp.MustCompile(`(?m)^tools = .*$`).ReplaceAll(project, []byte(`tools = ["tools"]`))
	project = regexp.MustCompile(`(?m)^pages = .*$`).ReplaceAll(project, []byte(`pages = ["site"]`))
	if err := os.WriteFile(manifest, project, 0o600); err != nil {
		t.Fatal(err)
	}
	found := findingsFor(diagnoseFor(t, root, doctorOptions{Envs: []string{"dev"}}), "dev")
	for _, id := range []string{pwcheck.TopPageRequiresSignIn, pwcheck.PageAccessUntitled, pwcheck.ProtectionCoversPage, pwcheck.OptionalPageUnguardedForm} {
		if finding, reported := found[id]; !reported {
			t.Errorf("%s was not reported", id)
		} else {
			t.Logf("%s: %s (%s)", id, finding.Message, finding.Evidence)
		}
	}
}

func rewrite(t *testing.T, file, pattern, replacement string) {
	t.Helper()
	content, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	matcher := regexp.MustCompile(pattern)
	if !matcher.Match(content) {
		t.Fatalf("%s has no line matching %s", file, pattern)
	}
	if err := os.WriteFile(file, matcher.ReplaceAll(content, []byte(replacement)), 0o600); err != nil {
		t.Fatal(err)
	}
}
