package core

import (
	"encoding/json"
	"fmt"
	"time"
)

// Meta is the plaintext metadata file for one profile.
type Meta struct {
	SchemaVersion int        `json:"schema_version"`
	Profile       string     `json:"profile"`
	Template      MetaTpl    `json:"template"`
	CreatedAt     string     `json:"created_at"`
	Version       int        `json:"version"`
}

// MetaTpl is the template snapshot stored in meta.
type MetaTpl struct {
	ID      string   `json:"id"`
	Version int      `json:"version"`
	Fields  []string `json:"fields"`
}

// NewMeta builds a meta document from a template.
func NewMeta(tpl Template, profile string) Meta {
	fields := make([]string, 0, len(tpl.Fields))
	for _, f := range tpl.Fields {
		fields = append(fields, f.ID)
	}
	return Meta{
		SchemaVersion: 1,
		Profile:       profile,
		Template: MetaTpl{
			ID:      tpl.ID,
			Version: tpl.Version,
			Fields:  fields,
		},
		CreatedAt: time.Now().UTC().Format(time.RFC3339),
		Version:   1,
	}
}

// ParseMeta decodes a meta document and checks its profile.
func ParseMeta(b []byte, profile string) (*Meta, error) {
	var m Meta
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("parse meta: %w", err)
	}
	if m.Profile != profile {
		return nil, fmt.Errorf("meta profile mismatch: got %s, want %s", m.Profile, profile)
	}
	return &m, nil
}
