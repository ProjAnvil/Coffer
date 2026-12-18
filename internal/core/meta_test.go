package core

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestNewMeta(t *testing.T) {
	tpl, _ := GetTemplate("llm")
	m := NewMeta(tpl, "deepseek-v4")
	if m.SchemaVersion != 1 || m.Version != 1 || m.Profile != "deepseek-v4" {
		t.Fatalf("meta = %+v", m)
	}
	if m.Template.ID != "llm" || m.Template.Version != 1 {
		t.Fatalf("template = %+v", m.Template)
	}
	if strings.Join(m.Template.Fields, ",") != "mode,baseUrl,api-key,model" {
		t.Fatalf("fields = %v", m.Template.Fields)
	}
	if m.CreatedAt == "" {
		t.Fatal("missing created_at")
	}
}

func TestParseMeta(t *testing.T) {
	tpl, _ := GetTemplate("llm")
	b, err := json.Marshal(NewMeta(tpl, "p"))
	if err != nil {
		t.Fatal(err)
	}
	m, err := ParseMeta(b, "p")
	if err != nil {
		t.Fatal(err)
	}
	if m.Profile != "p" || len(m.Template.Fields) != 4 {
		t.Fatalf("meta = %+v", m)
	}
}

func TestParseMetaErrors(t *testing.T) {
	if _, err := ParseMeta([]byte("not json"), "p"); err == nil {
		t.Fatal("expected parse error")
	}
	b, _ := json.Marshal(NewMeta(Templates["llm"], "p"))
	if _, err := ParseMeta(b, "other"); err == nil {
		t.Fatal("expected profile mismatch")
	}
}
