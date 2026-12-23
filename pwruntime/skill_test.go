package pwruntime

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
	"testing/fstest"
)

func TestRegisterSkillComputesTheManifest(t *testing.T) {
	tree := fstest.MapFS{
		"billing/refunds/SKILL.md":            {Data: []byte("---\nname: refunds\n---\n")},
		"billing/refunds/references/rules.md": {Data: []byte("# Rules\n")},
	}
	set := &CapabilitySet{}
	set.RegisterSkill("billing/refunds", `{"name":"refunds"}`, tree, "billing/refunds", "references/rules.md", "SKILL.md")
	skills := set.Skills()
	if len(skills) != 1 {
		t.Fatalf("skills %+v", skills)
	}
	skill := skills[0]
	if skill.URI() != "skill://billing/refunds/SKILL.md" {
		t.Errorf("URI %s", skill.URI())
	}
	if skill.Files[0].Path != "SKILL.md" || skill.Files[0].MimeType != "text/markdown" {
		t.Errorf("files are not sorted, or SKILL.md is not Markdown: %+v", skill.Files)
	}
	sum := sha256.Sum256([]byte("# Rules\n"))
	if got, want := skill.Files[1].Digest, "sha256:"+hex.EncodeToString(sum[:]); got != want {
		t.Errorf("digest %s, want %s", got, want)
	}
	if len(strings.TrimPrefix(skill.Files[1].Digest, "sha256:")) != 64 {
		t.Errorf("digest %s is not 64 hex digits", skill.Files[1].Digest)
	}
	if _, file, ok := set.SkillFileAt("skill://billing/refunds/references/rules.md"); !ok || string(file.Data) != "# Rules\n" {
		t.Errorf("SkillFileAt = %+v, %v", file, ok)
	}
	if _, _, ok := set.SkillFileAt("skill://billing/refunds/missing.md"); ok {
		t.Error("a file the skill does not have was found")
	}
}

func TestRegisterSkillRefusesWhatTheExtensionForbids(t *testing.T) {
	for _, testCase := range []struct {
		name     string
		register func(*CapabilitySet)
		wantErr  string
	}{
		{"no SKILL.md", func(s *CapabilitySet) {
			s.RegisterSkill("a", `{}`, fstest.MapFS{"a/notes.md": {}}, "a", "notes.md")
		}, "has no SKILL.md"},
		{"too many files", func(s *CapabilitySet) {
			tree := fstest.MapFS{"a/SKILL.md": {}}
			names := []string{"SKILL.md"}
			for i := range MaxSkillFiles {
				name := "f" + strings.Repeat("x", i%7) + string(rune('a'+i%26)) + string(rune('a'+i/26%26)) + ".md"
				tree["a/"+name] = &fstest.MapFile{}
				names = append(names, name)
			}
			s.RegisterSkill("a", `{}`, tree, "a", names...)
		}, "over the extension's limit of 512"},
		{"a missing file", func(s *CapabilitySet) {
			s.RegisterSkill("a", `{}`, fstest.MapFS{"a/SKILL.md": {}}, "a", "SKILL.md", "gone.md")
		}, "gone.md"},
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
