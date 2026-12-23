package pwgen

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/format"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/goccy/go-yaml"
	"github.com/shibukawa/popcornweb/pwruntime"
)

// A skills/ tree: one directory per skill, holding SKILL.md and its files,
// served by the MCP Skills extension. A skill's path below the root is its
// URI path, skill://<path>/SKILL.md. Its last segment must be the
// frontmatter's name.
//
// The checks here are the extension's and the Agent Skills format's, made at
// generation time, so that a skill a host would refuse never ships:
//   - frontmatter with a name and a description
//   - the name matching its directory
//   - at most 512 files and 16 MiB

// SkillFileName is the registration a skills root gets.
const SkillFileName = "skills_pw_gen.go"

// SkillSource is one skill found in a tree.
type SkillSource struct {
	// Path is relative to the skills root, slash-separated.
	Path string
	// Frontmatter is the YAML frontmatter as a JSON object.
	Frontmatter string
	// Files are relative to the skill's directory, sorted.
	Files []string
}

// skillName is the Agent Skills name rule: lowercase letters, digits and
// single hyphens, at most 64 characters.
var skillName = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

const maxSkillDescription = 1024

// ScanSkills reads a skills root.
func ScanSkills(root string) ([]SkillSource, error) {
	var skills []SkillSource
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() || path == root {
			return nil
		}
		if hidden(entry.Name()) {
			return filepath.SkipDir
		}
		if _, err := os.Stat(filepath.Join(path, "SKILL.md")); err != nil {
			return nil
		}
		skill, err := readSkill(root, path)
		if err != nil {
			return err
		}
		skills = append(skills, skill)
		// A skill's subdirectories are its supporting files. A SKILL.md among
		// them would be a skill inside a skill, which readSkill refuses.
		return filepath.SkipDir
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(skills, func(i, j int) bool { return skills[i].Path < skills[j].Path })
	return skills, nil
}

// hidden is a name go:embed would leave out of a directory pattern, and that
// a skill therefore cannot ship: dot files (.DS_Store) and underscore files.
func hidden(name string) bool {
	return strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_")
}

func readSkill(root, directory string) (SkillSource, error) {
	relative, err := filepath.Rel(root, directory)
	if err != nil {
		return SkillSource{}, err
	}
	skill := SkillSource{Path: filepath.ToSlash(relative)}
	manifest := filepath.Join(directory, "SKILL.md")
	source, err := os.ReadFile(manifest)
	if err != nil {
		return SkillSource{}, err
	}
	frontmatter, err := skillFrontmatter(manifest, source, filepath.Base(directory))
	if err != nil {
		return SkillSource{}, err
	}
	skill.Frontmatter = frontmatter

	total := int64(0)
	err = filepath.WalkDir(directory, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == directory {
			return nil
		}
		if hidden(entry.Name()) {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if entry.IsDir() {
			if _, err := os.Stat(filepath.Join(path, "SKILL.md")); err == nil {
				return fmt.Errorf("%s: a skill inside the skill %s; give each skill its own directory beside the others", path, skill.Path)
			}
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("%s: a skill may hold only regular files", path)
		}
		total += info.Size()
		name, _ := filepath.Rel(directory, path)
		skill.Files = append(skill.Files, filepath.ToSlash(name))
		return nil
	})
	if err != nil {
		return SkillSource{}, err
	}
	if len(skill.Files) > pwruntime.MaxSkillFiles {
		return SkillSource{}, fmt.Errorf("%s: %d files, over the Skills extension's limit of %d", directory, len(skill.Files), pwruntime.MaxSkillFiles)
	}
	if total > pwruntime.MaxSkillBytes {
		return SkillSource{}, fmt.Errorf("%s: %d bytes, over the Skills extension's limit of %d (16 MiB)", directory, total, pwruntime.MaxSkillBytes)
	}
	sort.Strings(skill.Files)
	return skill, nil
}

// skillFrontmatter reads SKILL.md's YAML frontmatter and returns it as JSON.
// The extension hands hosts the frontmatter as an object that must match the
// file, so it is converted here once, and the runtime never parses YAML.
func skillFrontmatter(path string, source []byte, directoryName string) (string, error) {
	source = bytes.TrimPrefix(source, []byte("\uFEFF"))
	normalized := strings.ReplaceAll(string(source), "\r\n", "\n")
	if !strings.HasPrefix(normalized, "---\n") {
		return "", fmt.Errorf("%s: SKILL.md must begin with YAML frontmatter between --- lines, naming the skill and describing when to use it", path)
	}
	body, _, found := strings.Cut(normalized[len("---\n"):], "\n---")
	if !found {
		return "", fmt.Errorf("%s: the frontmatter has no closing --- line", path)
	}
	var fields map[string]any
	if err := yaml.Unmarshal([]byte(body), &fields); err != nil {
		return "", fmt.Errorf("%s: frontmatter: %w", path, err)
	}
	name, _ := fields["name"].(string)
	description, _ := fields["description"].(string)
	switch {
	case name == "":
		return "", fmt.Errorf("%s: frontmatter needs a name", path)
	case len(name) > 64 || !skillName.MatchString(name):
		return "", fmt.Errorf("%s: name %q must be lowercase letters, digits and single hyphens, at most 64 characters", path, name)
	case name != directoryName:
		return "", fmt.Errorf("%s: name %q must match its directory %q, because a host reads the name from the URI", path, name, directoryName)
	case strings.TrimSpace(description) == "":
		return "", fmt.Errorf("%s: frontmatter needs a description, which is what a host shows the model to decide whether to use the skill", path)
	case len(description) > maxSkillDescription:
		return "", fmt.Errorf("%s: description is %d characters, over %d", path, len(description), maxSkillDescription)
	}
	encoded, err := json.Marshal(fields)
	if err != nil {
		return "", fmt.Errorf("%s: frontmatter cannot be written as JSON: %w", path, err)
	}
	return string(encoded), nil
}

// SkillRegistration writes the Go file that embeds a skills root and
// registers each skill. packageName is the root directory's package.
func SkillRegistration(packageName string, skills []SkillSource) ([]byte, error) {
	var b bytes.Buffer
	b.WriteString("// Code generated by pw generate; DO NOT EDIT.\n\n")
	fmt.Fprintf(&b, "package %s\n\n", packageName)
	b.WriteString("import (\n\t\"embed\"\n\n\t\"github.com/shibukawa/popcornweb/pwruntime\"\n)\n\n")
	b.WriteString("//go:embed")
	for _, skill := range skills {
		for _, file := range skill.Files {
			b.WriteString(" " + strconv.Quote(skill.Path+"/"+file))
		}
	}
	b.WriteString("\nvar skillFiles embed.FS\n\nfunc init() {\n")
	for _, skill := range skills {
		fmt.Fprintf(&b, "\tpwruntime.RegisterSkill(%q, %s, skillFiles, %q", skill.Path, strconv.Quote(skill.Frontmatter), skill.Path)
		for _, file := range skill.Files {
			fmt.Fprintf(&b, ", %q", file)
		}
		b.WriteString(")\n")
	}
	b.WriteString("}\n")
	return format.Source(b.Bytes())
}

// SkillPackageName is the package a skills root's registration declares: the
// directory's name, made into an identifier.
func SkillPackageName(directory string) string {
	name := strings.ToLower(filepath.Base(directory))
	var b strings.Builder
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		default:
			b.WriteRune('_')
		}
	}
	identifier := b.String()
	if identifier == "" || (identifier[0] >= '0' && identifier[0] <= '9') {
		identifier = "skills_" + identifier
	}
	return identifier
}
