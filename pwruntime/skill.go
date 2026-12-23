package pwruntime

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"sort"
	"strings"
)

// Skills are instructions for the agents that use the application: which tools
// to call, in which order, and why. They are served by the MCP Skills
// extension (io.modelcontextprotocol/skills), and they cost a model nothing
// until its host activates one. That is why they are where a bundle's usage
// notes and an application's workflows belong, not the tool descriptions.
//
// pw generate validates a skills/ tree and writes the registration. The
// frontmatter arrives already converted to JSON, so nothing here parses YAML.
// Digests are computed here, at init, from the embedded bytes, so the
// manifest always describes exactly what is served.

// SkillScheme is the URI scheme skills are served under, as the extension
// recommends.
const SkillScheme = "skill://"

// Skill limits, from the extension: a host must support at least these, and
// a server should not serve a skill over them.
const (
	MaxSkillFiles = 512
	MaxSkillBytes = 16 << 20
)

// Skill is one skill: a directory holding SKILL.md and its supporting files.
type Skill struct {
	// Path is the skill's path below the skills root, such as
	// "billing/refunds". Its last segment is the skill's name.
	Path string
	// Frontmatter is SKILL.md's YAML frontmatter as a JSON object.
	Frontmatter string
	Files       []SkillFile
}

// SkillFile is one file of a skill.
type SkillFile struct {
	// Path is relative to the skill, such as "SKILL.md" or "references/forms.md".
	Path     string
	MimeType string
	Data     []byte
	// Digest is "sha256:" and 64 lowercase hex digits of Data.
	Digest string
}

// URI is the skill's URI: its SKILL.md.
func (s Skill) URI() string { return SkillScheme + s.Path + "/SKILL.md" }

// FileURI is the URI of one of the skill's files.
func (s Skill) FileURI(file SkillFile) string { return SkillScheme + s.Path + "/" + file.Path }

// RegisterSkill adds a skill whose files are read from an embedded tree. root
// is the skill's directory in that tree, and names are its files relative to
// root. Like the other registrations, a definition that breaks the rules is a
// generator bug, so it panics and names the rule.
func (s *CapabilitySet) RegisterSkill(path, frontmatter string, tree fs.FS, root string, names ...string) {
	skill := Skill{Path: path, Frontmatter: frontmatter}
	total := 0
	for _, name := range names {
		data, err := fs.ReadFile(tree, root+"/"+name)
		if err != nil {
			panic(fmt.Sprintf("pwruntime: skill %s: %v", path, err))
		}
		sum := sha256.Sum256(data)
		skill.Files = append(skill.Files, SkillFile{
			Path: name, MimeType: SkillMimeType(name), Data: data, Digest: "sha256:" + hex.EncodeToString(sum[:]),
		})
		total += len(data)
	}
	if err := validateSkill(skill, total); err != nil {
		panic("pwruntime: " + err.Error())
	}
	sort.Slice(skill.Files, func(i, j int) bool { return skill.Files[i].Path < skill.Files[j].Path })
	s.update(func(next *capabilitySnapshot) {
		for i := range next.skills {
			if next.skills[i].Path == skill.Path {
				next.skills[i] = skill
				return
			}
		}
		next.skills = append(next.skills, skill)
		sort.Slice(next.skills, func(i, j int) bool { return next.skills[i].Path < next.skills[j].Path })
	})
}

// RegisterSkill adds a skill to the application's table.
func RegisterSkill(path, frontmatter string, tree fs.FS, root string, names ...string) {
	DefaultCapabilities.RegisterSkill(path, frontmatter, tree, root, names...)
}

func validateSkill(skill Skill, total int) error {
	if skill.Path == "" || strings.HasPrefix(skill.Path, "/") || strings.HasSuffix(skill.Path, "/") {
		return fmt.Errorf("skill %q: bad path", skill.Path)
	}
	hasSkillFile := false
	for _, file := range skill.Files {
		if file.Path == "SKILL.md" {
			hasSkillFile = true
		}
	}
	if !hasSkillFile {
		return fmt.Errorf("skill %s has no SKILL.md", skill.Path)
	}
	if len(skill.Files) > MaxSkillFiles {
		return fmt.Errorf("skill %s has %d files, over the extension's limit of %d", skill.Path, len(skill.Files), MaxSkillFiles)
	}
	if total > MaxSkillBytes {
		return fmt.Errorf("skill %s is %d bytes, over the extension's limit of %d", skill.Path, total, MaxSkillBytes)
	}
	if !strings.HasPrefix(strings.TrimSpace(skill.Frontmatter), "{") {
		return fmt.Errorf("skill %s: frontmatter must be a JSON object", skill.Path)
	}
	return nil
}

// Skills returns every skill, sorted by path. The slice is shared and must not
// be modified.
func (s *CapabilitySet) Skills() []Skill { return s.load().skills }

// SkillFileAt finds the file a skill:// URI names.
func (s *CapabilitySet) SkillFileAt(uri string) (Skill, SkillFile, bool) {
	for _, skill := range s.load().skills {
		prefix := SkillScheme + skill.Path + "/"
		relative, ok := strings.CutPrefix(uri, prefix)
		if !ok {
			continue
		}
		for _, file := range skill.Files {
			if file.Path == relative {
				return skill, file, true
			}
		}
	}
	return Skill{}, SkillFile{}, false
}

// SkillMimeType is the MIME type a skill file is served with. SKILL.md and
// other Markdown are text/markdown, as the extension asks.
func SkillMimeType(name string) string {
	extension := ""
	if i := strings.LastIndexByte(name, '.'); i >= 0 {
		extension = strings.ToLower(name[i:])
	}
	switch extension {
	case ".md", ".markdown":
		return "text/markdown"
	case ".txt":
		return "text/plain"
	case ".json":
		return "application/json"
	case ".yaml", ".yml":
		return "application/yaml"
	case ".py":
		return "text/x-python"
	case ".sh":
		return "text/x-shellscript"
	case ".js", ".mjs":
		return "text/javascript"
	case ".ts":
		return "text/x-typescript"
	case ".go":
		return "text/x-go"
	case ".html":
		return "text/html"
	case ".csv":
		return "text/csv"
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".svg":
		return "image/svg+xml"
	case ".pdf":
		return "application/pdf"
	}
	return "application/octet-stream"
}
