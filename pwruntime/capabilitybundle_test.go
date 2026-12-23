package pwruntime

import (
	"reflect"
	"strings"
	"testing"
)

func TestTierOf(t *testing.T) {
	for _, testCase := range []struct {
		annotations Annotations
		want        ToolTier
	}{
		{Annotations{ReadOnly: true}, TierRead},
		{Annotations{Destructive: true}, TierDanger},
		{Annotations{}, TierWrite},
		{Annotations{Idempotent: true, OpenWorld: true}, TierWrite},
	} {
		if got := TierOf(testCase.annotations); got != testCase.want {
			t.Errorf("TierOf(%+v) = %s, want %s", testCase.annotations, got, testCase.want)
		}
	}
}

func TestExposeTools(t *testing.T) {
	operations := []OperationRef{
		{Name: "users.get", Tier: TierRead},
		{Name: "users.list", Tier: TierRead},
		{Name: "users.invite", Tier: TierWrite},
		{Name: "users.update", Tier: TierWrite},
		{Name: "users.retire", Tier: TierDanger}, // alone in its tier
		{Name: "users.reorder", Tier: TierWrite, AppOnly: true},
		{Name: "teams.get", Tier: TierRead},
		{Name: "ping", Tier: TierRead},
		{Name: "status", Tier: TierRead},
	}
	names := func(exposed []ExposedTool) []string {
		var out []string
		for _, tool := range exposed {
			out = append(out, tool.Name+"="+strings.Join(tool.Members, "+"))
		}
		return out
	}

	got := names(ExposeTools(operations, true))
	want := []string{
		"read=ping+status", // a tree root's group is empty
		"teams.get=teams.get",
		"users.read=users.get+users.list",
		"users.retire=users.retire", // a bundle of one keeps the operation's own name
		"users.write=users.invite+users.update",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("bundled:\n got %v\nwant %v", got, want)
	}

	got = names(ExposeTools(operations, false))
	want = []string{
		"ping=ping", "status=status", "teams.get=teams.get", "users.get=users.get", "users.invite=users.invite",
		"users.list=users.list", "users.retire=users.retire", "users.update=users.update",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("unbundled:\n got %v\nwant %v", got, want)
	}
}

func TestExposureConflict(t *testing.T) {
	read := func(name string) Resource {
		return Resource{Name: name, URITemplate: strings.ReplaceAll(name, ".", "/"), InputSchema: `{"type":"object"}`, Read: readNothing}
	}
	write := func(name string, annotations Annotations) Tool {
		return Tool{Name: name, InputSchema: `{"type":"object"}`, Call: callNothing, Annotations: annotations}
	}

	clean := &CapabilitySet{}
	clean.RegisterResource(read("users.get"))
	clean.RegisterTool(write("users.retire", Annotations{Destructive: true}))
	if message, conflict := ExposureConflict(clean); conflict {
		t.Errorf("a clean set conflicts: %s", message)
	}

	twin := &CapabilitySet{}
	twin.RegisterResource(read("users.get"))
	twin.RegisterTool(write("users.get", Annotations{}))
	if message, conflict := ExposureConflict(twin); !conflict || !strings.Contains(message, "users.get is both") {
		t.Errorf("a tool named like a resource: %q, %v", message, conflict)
	}

	bundle := &CapabilitySet{}
	bundle.RegisterTool(write("users.invite", Annotations{}))
	bundle.RegisterTool(write("users.update", Annotations{}))
	bundle.RegisterTool(write("users.write", Annotations{Destructive: true}))
	if message, conflict := ExposureConflict(bundle); !conflict || !strings.Contains(message, "the bundle of users.invite, users.update") {
		t.Errorf("a tool named like a bundle: %q, %v", message, conflict)
	}
}
