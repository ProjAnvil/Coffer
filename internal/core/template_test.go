package core

import (
	"strings"
	"testing"
)

func TestGetTemplate(t *testing.T) {
	tpl, err := GetTemplate("llm")
	if err != nil {
		t.Fatal(err)
	}
	if tpl.ID != "llm" || tpl.Version != 1 || len(tpl.Fields) != 4 {
		t.Fatalf("template = %+v", tpl)
	}
	want := []string{"mode", "baseUrl", "api-key", "model"}
	for i, f := range tpl.Fields {
		if f.ID != want[i] {
			t.Fatalf("field %d = %s, want %s", i, f.ID, want[i])
		}
	}
	if _, err := GetTemplate("nope"); err == nil {
		t.Fatal("expected unknown template error")
	}
}

func TestTemplateField(t *testing.T) {
	tpl, _ := GetTemplate("llm")
	f, err := tpl.Field("api-key")
	if err != nil {
		t.Fatal(err)
	}
	if f.Type != "secret" {
		t.Fatalf("type = %s", f.Type)
	}
	if _, err := tpl.Field("unknown"); err == nil {
		t.Fatal("expected unknown field error")
	}
}

func TestFieldValidateMode(t *testing.T) {
	tpl, _ := GetTemplate("llm")
	f, _ := tpl.Field("mode")
	for _, v := range []string{"openai", "anthropic"} {
		if err := f.Validate([]byte(v)); err != nil {
			t.Fatalf("%s: %v", v, err)
		}
	}
	for _, v := range []string{"", "OpenAI", "azure", "openai "} {
		if err := f.Validate([]byte(v)); err == nil {
			t.Fatalf("expected error for %q", v)
		}
	}
}

func TestFieldValidateBaseURL(t *testing.T) {
	tpl, _ := GetTemplate("llm")
	f, _ := tpl.Field("baseUrl")
	for _, v := range []string{"https://api.deepseek.com/v1", "http://localhost:4000/v1"} {
		if err := f.Validate([]byte(v)); err != nil {
			t.Fatalf("%s: %v", v, err)
		}
	}
	for _, v := range []string{"", "ftp://x.com", "https://", "api.deepseek.com", "https://x.com/?a=1", "https://x.com/#f"} {
		if err := f.Validate([]byte(v)); err == nil {
			t.Fatalf("expected error for %q", v)
		}
	}
}

func TestFieldValidateAPIKeyAndModel(t *testing.T) {
	tpl, _ := GetTemplate("llm")
	key, _ := tpl.Field("api-key")
	model, _ := tpl.Field("model")
	if err := key.Validate([]byte("sk-12345678")); err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"short", strings.Repeat("k", 513)} {
		if err := key.Validate([]byte(v)); err == nil {
			t.Fatalf("expected error for key length %d", len(v))
		}
	}
	if err := model.Validate([]byte("deepseek-v4")); err != nil {
		t.Fatal(err)
	}
	if err := model.Validate([]byte("")); err == nil {
		t.Fatal("expected error for empty model")
	}
	if err := model.Validate([]byte(strings.Repeat("m", 129))); err == nil {
		t.Fatal("expected error for long model")
	}
}
