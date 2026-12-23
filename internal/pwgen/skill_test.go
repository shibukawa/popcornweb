package pwgen

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeSkillTree(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, body := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

const refundSkill = "---\nname: refunds\ndescription: How to refund an order with the billing tools.\nmetadata:\n  owner: billing\n---\n\n# Refunds\n"

func TestScanSkills(t *testing.T) {
	root := writeSkillTree(t, map[string]string{
		"billing/refunds/SKILL.md":            refundSkill,
		"billing/refunds/references/rules.md": "# Rules\n",
		"billing/refunds/.DS_Store":           "junk",
		"onboarding/SKILL.md":                 "\ufeff---\r\nname: onboarding\r\ndescription: Onboarding steps.\r\n---\r\nbody\r\n",
		"README.md":                           "not a skill",
	})
	skills, err := ScanSkills(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(skills) != 2 {
		t.Fatalf("skills %+v", skills)
	}
	refunds := skills[0]
	if refunds.Path != "billing/refunds" || strings.Join(refunds.Files, ",") != "SKILL.md,references/rules.md" {
		t.Errorf("refunds %+v", refunds)
	}
	if refunds.Frontmatter != `{"description":"How to refund an order with the billing tools.","metadata":{"owner":"billing"},"name":"refunds"}` {
		t.Errorf("frontmatter %s", refunds.Frontmatter)
	}
	if skills[1].Path != "onboarding" {
		t.Errorf("a SKILL.md with a BOM and CRLF line ends was not read: %+v", skills[1])
	}
}

func TestScanSkillsRefusesWhatAHostWouldRefuse(t *testing.T) {
	for _, testCase := range []struct {
		name    string
		files   map[string]string
		wantErr string
	}{
		{"no frontmatter", map[string]string{"a/SKILL.md": "# A\n"}, "must begin with YAML frontmatter"},
		{"unclosed frontmatter", map[string]string{"a/SKILL.md": "---\nname: a\n"}, "no closing ---"},
		{"no name", map[string]string{"a/SKILL.md": "---\ndescription: x\n---\n"}, "needs a name"},
		{"a name with capitals", map[string]string{"Refunds/SKILL.md": "---\nname: Refunds\ndescription: x\n---\n"}, "lowercase letters"},
		{"a name that is not its directory", map[string]string{"refunds/SKILL.md": "---\nname: returns\ndescription: x\n---\n"}, `must match its directory "refunds"`},
		{"no description", map[string]string{"a/SKILL.md": "---\nname: a\n---\n"}, "needs a description"},
		{"a description too long", map[string]string{"a/SKILL.md": "---\nname: a\ndescription: " + strings.Repeat("x", 1025) + "\n---\n"}, "over 1024"},
		{"a skill inside a skill", map[string]string{"a/SKILL.md": "---\nname: a\ndescription: x\n---\n", "a/b/SKILL.md": "---\nname: b\ndescription: y\n---\n"}, "a skill inside the skill a"},
		{"broken YAML", map[string]string{"a/SKILL.md": "---\nname: [a\n---\n"}, "frontmatter"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			_, err := ScanSkills(writeSkillTree(t, testCase.files))
			if err == nil || !strings.Contains(err.Error(), testCase.wantErr) {
				t.Errorf("error %v, want one containing %q", err, testCase.wantErr)
			}
		})
	}
}

func TestSkillRegistrationEmbedsEveryFile(t *testing.T) {
	source, err := SkillRegistration("skills", []SkillSource{
		{Path: "billing/refunds", Frontmatter: `{"name":"refunds"}`, Files: []string{"SKILL.md", "references/a b.md"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`//go:embed "billing/refunds/SKILL.md" "billing/refunds/references/a b.md"`,
		`pwruntime.RegisterSkill("billing/refunds", "{\"name\":\"refunds\"}", skillFiles, "billing/refunds", "SKILL.md", "references/a b.md")`,
	} {
		if !strings.Contains(string(source), want) {
			t.Errorf("registration lacks %s:\n%s", want, source)
		}
	}
}

func TestSkillPackageName(t *testing.T) {
	for directory, want := range map[string]string{"/app/skills": "skills", "/app/agent-skills": "agent_skills", "/app/2026": "skills_2026"} {
		if got := SkillPackageName(directory); got != want {
			t.Errorf("SkillPackageName(%q) = %q, want %q", directory, got, want)
		}
	}
}
