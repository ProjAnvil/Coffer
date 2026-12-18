package core

import (
	"fmt"
	"net/url"
)

// Field is one entry in a template.
type Field struct {
	ID     string
	Prompt string
	Type   string // enum, string, secret
}

// Template is a built-in field list.
type Template struct {
	ID      string
	Version int
	Fields  []Field
}

// Templates is the compile-time registry. Repo content never controls CLI behavior.
var Templates = map[string]Template{
	"llm": {
		ID:      "llm",
		Version: 1,
		Fields: []Field{
			{ID: "mode", Prompt: "mode [openai|anthropic]", Type: "enum"},
			{ID: "baseUrl", Prompt: "baseUrl", Type: "string"},
			{ID: "api-key", Prompt: "api-key", Type: "secret"},
			{ID: "model", Prompt: "model", Type: "string"},
		},
	},
}

// GetTemplate returns a built-in template by id.
func GetTemplate(id string) (Template, error) {
	t, ok := Templates[id]
	if !ok {
		return Template{}, fmt.Errorf("unknown template %q", id)
	}
	return t, nil
}

// Field returns the field definition, or an error for unknown fields.
func (t Template) Field(id string) (Field, error) {
	for _, f := range t.Fields {
		if f.ID == id {
			return f, nil
		}
	}
	return Field{}, fmt.Errorf("field %q not in template %s", id, t.ID)
}

// Validate checks one field value.
func (f Field) Validate(value []byte) error {
	switch f.ID {
	case "mode":
		if string(value) != "openai" && string(value) != "anthropic" {
			return fmt.Errorf("mode must be openai or anthropic")
		}
	case "baseUrl":
		u, err := url.Parse(string(value))
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.RawQuery != "" || u.Fragment != "" || u.Host == "" {
			return fmt.Errorf("invalid baseUrl")
		}
	case "api-key":
		if len(value) < 8 || len(value) > 512 {
			return fmt.Errorf("api-key length must be 8..512")
		}
	case "model":
		if len(value) < 1 || len(value) > 128 {
			return fmt.Errorf("model length must be 1..128")
		}
	}
	return nil
}
