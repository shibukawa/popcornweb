package pwmcp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"unicode/utf8"

	"github.com/shibukawa/popcornweb/pwruntime"
)

// SkillsExtension is the MCP Skills extension identifier.
const SkillsExtension = "io.modelcontextprotocol/skills"

// The Skills extension's methods.
const (
	MethodSkillsList = "skills/list"
	MethodSkillsGet  = "skills/get"
)

// mountSkills serves the set's skills, when it has any. The extension needs
// the resources capability too, because a skill's files are read with
// resources/read. Mount always declares that capability.
//
// Directory reads (resources/directory/read) are not offered: every file is
// already listed in the skill's manifest, which is what a host reads first.
func (m *mounted) mountSkills(server *Server) {
	if len(m.set.Skills()) == 0 {
		return
	}
	if server.capabilities.Extensions == nil {
		server.capabilities.Extensions = map[string]json.RawMessage{}
	}
	server.capabilities.Extensions[SkillsExtension] = json.RawMessage(`{}`)
	server.Route(MethodSkillsList, m.listSkills)
	server.Route(MethodSkillsGet, m.getSkill)
}

type wireSkillResource struct {
	URI    string `json:"uri"`
	Digest string `json:"digest"`
	Size   int    `json:"size"`
}

type wireSkill struct {
	URI         string              `json:"uri"`
	Frontmatter json.RawMessage     `json:"frontmatter"`
	Resources   []wireSkillResource `json:"resources"`
}

func skillWire(skill pwruntime.Skill) wireSkill {
	entry := wireSkill{URI: skill.URI(), Frontmatter: json.RawMessage(skill.Frontmatter)}
	for _, file := range skill.Files {
		entry.Resources = append(entry.Resources, wireSkillResource{URI: skill.FileURI(file), Digest: file.Digest, Size: len(file.Data)})
	}
	return entry
}

// Skills are the same for every caller and fixed for the life of the binary,
// so their listings are public. The TTL stays zero, as for every other
// listing, because a development server rebuilds them.
func (m *mounted) listSkills(_ context.Context, call *Call) (json.RawMessage, error) {
	if err := noCursor(call); err != nil {
		return nil, err
	}
	skills := []wireSkill{}
	for _, skill := range m.set.Skills() {
		skills = append(skills, skillWire(skill))
	}
	return json.Marshal(struct {
		Skills     []wireSkill `json:"skills"`
		TTLMs      int64       `json:"ttlMs"`
		CacheScope CacheScope  `json:"cacheScope"`
	}{skills, 0, CachePublic})
}

func (m *mounted) getSkill(_ context.Context, call *Call) (json.RawMessage, error) {
	var params struct {
		URI string `json:"uri"`
	}
	if err := call.DecodeParams(&params); err != nil {
		return nil, err
	}
	for _, skill := range m.set.Skills() {
		if skill.URI() == params.URI {
			return json.Marshal(struct {
				Skill      wireSkill  `json:"skill"`
				TTLMs      int64      `json:"ttlMs"`
				CacheScope CacheScope `json:"cacheScope"`
			}{skillWire(skill), 0, CachePublic})
		}
	}
	return nil, InvalidParams("unknown skill: " + params.URI)
}

type skillContents struct {
	URI      string `json:"uri"`
	MimeType string `json:"mimeType"`
	Text     string `json:"text,omitempty"`
	Blob     string `json:"blob,omitempty"`
}

// readSkillFile answers resources/read for a skill:// URI. A file that is
// valid UTF-8 is sent as text and anything else as base64. Reading SKILL.md
// does not activate the skill; that is the host's decision.
func (m *mounted) readSkillFile(uri string) (json.RawMessage, error) {
	_, file, ok := m.set.SkillFileAt(uri)
	if !ok {
		return nil, InvalidParams("resource not found: " + uri)
	}
	contents := skillContents{URI: uri, MimeType: file.MimeType}
	if utf8.Valid(file.Data) {
		contents.Text = string(file.Data)
	} else {
		contents.Blob = base64.StdEncoding.EncodeToString(file.Data)
	}
	return json.Marshal(struct {
		Contents   []skillContents `json:"contents"`
		TTLMs      int64           `json:"ttlMs"`
		CacheScope CacheScope      `json:"cacheScope"`
	}{[]skillContents{contents}, 0, CachePublic})
}
