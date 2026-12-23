package pwmcp

import (
	"encoding/json"
	"io"
	"log/slog"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/shibukawa/popcornweb/pwruntime"
)

func skillServer(t *testing.T) *Server {
	t.Helper()
	set := &pwruntime.CapabilitySet{}
	set.RegisterSkill("billing/refunds", `{"name":"refunds","description":"How to refund."}`, fstest.MapFS{
		"billing/refunds/SKILL.md":     {Data: []byte("---\nname: refunds\n---\n# Refunds\n")},
		"billing/refunds/assets/a.png": {Data: []byte{0x89, 'P', 'N', 'G', 0xff}},
	}, "billing/refunds", "SKILL.md", "assets/a.png")
	s := NewServer(Implementation{Name: "app", Version: "1"}, WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))))
	Mount(s, set, MountOptions{ResourceBase: resourceBase})
	return s
}

func TestSkillsAreDeclaredAndListed(t *testing.T) {
	s := skillServer(t)
	discover := request(t, s, MethodDiscover, "", false)
	if !strings.Contains(string(discover.Result["capabilities"]), `"io.modelcontextprotocol/skills":{}`) {
		t.Errorf("capabilities %s", discover.Result["capabilities"])
	}
	listed := request(t, s, MethodSkillsList, "", false)
	var skills []struct {
		URI         string          `json:"uri"`
		Frontmatter json.RawMessage `json:"frontmatter"`
		Resources   []struct {
			URI, Digest string
			Size        int
		} `json:"resources"`
	}
	if err := json.Unmarshal(listed.Result["skills"], &skills); err != nil || len(skills) != 1 {
		t.Fatalf("skills %s: %v", listed.Result["skills"], err)
	}
	skill := skills[0]
	if skill.URI != "skill://billing/refunds/SKILL.md" || string(skill.Frontmatter) != `{"name":"refunds","description":"How to refund."}` {
		t.Errorf("skill %+v", skill)
	}
	// The manifest is complete, SKILL.md included, with sizes and digests.
	if len(skill.Resources) != 2 || skill.Resources[0].URI != "skill://billing/refunds/SKILL.md" ||
		skill.Resources[1].URI != "skill://billing/refunds/assets/a.png" || skill.Resources[1].Size != 5 ||
		!strings.HasPrefix(skill.Resources[1].Digest, "sha256:") {
		t.Errorf("manifest %+v", skill.Resources)
	}
	if string(listed.Result["cacheScope"]) != `"public"` || string(listed.Result["resultType"]) != `"complete"` {
		t.Errorf("listing %v", listed.Result)
	}
}

func TestSkillsGet(t *testing.T) {
	s := skillServer(t)
	got := request(t, s, MethodSkillsGet, `"uri":"skill://billing/refunds/SKILL.md"`, false)
	if got.Error != nil || !strings.Contains(string(got.Result["skill"]), `"uri":"skill://billing/refunds/SKILL.md"`) {
		t.Errorf("get %+v %v", got.Error, got.Result)
	}
	unknown := request(t, s, MethodSkillsGet, `"uri":"skill://billing/returns/SKILL.md"`, false)
	if unknown.Error == nil || unknown.Error.Code != CodeInvalidParams {
		t.Errorf("unknown skill: %+v", unknown.Error)
	}
}

func TestSkillFilesAreReadAsResources(t *testing.T) {
	s := skillServer(t)
	text := request(t, s, MethodResourcesRead, `"uri":"skill://billing/refunds/SKILL.md"`, false)
	if !strings.Contains(string(text.Result["contents"]), `"mimeType":"text/markdown","text":"---\nname: refunds\n---\n# Refunds\n"`) {
		t.Errorf("SKILL.md %s", text.Result["contents"])
	}
	binary := request(t, s, MethodResourcesRead, `"uri":"skill://billing/refunds/assets/a.png"`, false)
	if !strings.Contains(string(binary.Result["contents"]), `"mimeType":"image/png","blob":"iVBOR/8="`) {
		t.Errorf("a binary file %s", binary.Result["contents"])
	}
	missing := request(t, s, MethodResourcesRead, `"uri":"skill://billing/refunds/missing.md"`, false)
	if missing.Error == nil || missing.Error.Code != CodeInvalidParams {
		t.Errorf("a missing file: %+v", missing.Error)
	}
}

func TestNoSkillsNoExtension(t *testing.T) {
	s := mountedServer(t, nil)
	if strings.Contains(string(request(t, s, MethodDiscover, "", false).Result["capabilities"]), "skills") {
		t.Error("the skills extension was declared with no skills to serve")
	}
	if got := request(t, s, MethodSkillsList, "", false); got.Error == nil || got.Error.Code != CodeMethodNotFound {
		t.Errorf("skills/list without skills: %+v", got.Error)
	}
}
