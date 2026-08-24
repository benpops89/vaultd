package frontmatter

import (
	"strings"
	"testing"
	"time"
)

const sample = `---
generated-by: claude
created: 2026-08-01T10:00:00Z
tags: [running, fitness]
area: Vitality
topic: Running
pace: "5:30"
---
# Tempo Run

Body text here.
`

func TestParseReadsManagedAndCustomKeys(t *testing.T) {
	fm, body, err := Parse([]byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	if fm.GeneratedBy != "claude" {
		t.Errorf("generated-by = %q, want claude", fm.GeneratedBy)
	}
	if !fm.Created.Equal(time.Date(2026, 8, 1, 10, 0, 0, 0, time.UTC)) {
		t.Errorf("created = %v", fm.Created)
	}
	if fm.Fields["pace"] != "5:30" {
		t.Errorf("pace = %v, want 5:30", fm.Fields["pace"])
	}
	if !strings.Contains(string(body), "# Tempo Run") {
		t.Errorf("body missing content: %q", body)
	}
	if strings.Contains(string(body), "generated-by") {
		t.Errorf("body contains frontmatter: %q", body)
	}
}

func TestParseNoFrontmatter(t *testing.T) {
	data := []byte("just a note\nno frontmatter")
	fm, body, err := Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	if fm.GeneratedBy != "" || fm.Created.IsZero() == false {
		t.Errorf("expected empty managed fields, got %+v", fm)
	}
	if string(body) != string(data) {
		t.Errorf("body = %q, want original", body)
	}
}

func TestTagsAreaTopic(t *testing.T) {
	fm, _, err := Parse([]byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	if got := fm.Tags(); len(got) != 2 || got[0] != "running" {
		t.Errorf("Tags() = %v", got)
	}
	if fm.Area() != "Vitality" || fm.Topic() != "Running" {
		t.Errorf("Area/Topic = %q/%q", fm.Area(), fm.Topic())
	}
}

func TestMarshalRoundTripPreservesCustomFields(t *testing.T) {
	fm, body, err := Parse([]byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	fm.Updated = time.Date(2026, 8, 10, 9, 0, 0, 0, time.UTC)
	out, err := Marshal(fm, body)
	if err != nil {
		t.Fatal(err)
	}
	fm2, body2, err := Parse(out)
	if err != nil {
		t.Fatal(err)
	}
	if fm2.GeneratedBy != "claude" || fm2.Fields["pace"] != "5:30" {
		t.Errorf("round trip lost fields: %+v", fm2)
	}
	if !fm2.Updated.Equal(fm.Updated) {
		t.Errorf("updated lost: %v", fm2.Updated)
	}
	if string(body2) != string(body) {
		t.Errorf("body changed:\n%s\n---want---\n%s", body2, body)
	}
}

func TestStripLastKeyDropsEmptyBlock(t *testing.T) {
	data := []byte("---\ngenerated-by: claude\n---\n# Body only\n")
	out, err := StripGeneratedBy(data)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "{}") || strings.HasPrefix(string(out), "---") {
		t.Errorf("empty frontmatter block not dropped: %q", out)
	}
	if !strings.Contains(string(out), "# Body only") {
		t.Errorf("body lost: %q", out)
	}
}

func TestStripGeneratedBy(t *testing.T) {
	out, err := StripGeneratedBy([]byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	fm, _, err := Parse(out)
	if err != nil {
		t.Fatal(err)
	}
	if fm.GeneratedBy != "" {
		t.Errorf("generated-by = %q, want empty", fm.GeneratedBy)
	}
	if fm.Fields["pace"] != "5:30" {
		t.Errorf("strip removed custom field: %v", fm.Fields)
	}
}
