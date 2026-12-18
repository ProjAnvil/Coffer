package core

import "fmt"

// Set rotates one field. It rewrites only that .coffer file; meta stays unchanged.
func Set(c *Client, tpl Template, profile, field string, value []byte) error {
	if err := ValidateProfile(profile); err != nil {
		return err
	}
	if err := ValidateField(field); err != nil {
		return err
	}
	defer clear(value)

	if _, err := tpl.Field(field); err != nil {
		return err
	}
	f := findField(tpl, field)
	if err := f.Validate(value); err != nil {
		return fmt.Errorf("%s: %w", field, err)
	}

	if _, err := c.Get(MetaPath(profile), c.Branch); err != nil {
		return fmt.Errorf("meta for %q: %w", profile, err)
	}

	remote, err := c.Get(Path(profile, field), c.Branch)
	if err != nil {
		return err
	}
	raw, err := c.GetBlob(remote.SHA)
	if err != nil {
		return err
	}
	identities, err := LoadIdentities()
	if err != nil {
		return err
	}
	env, err := DecryptValue(identities, raw, profile, field)
	if err != nil {
		return err
	}
	if env.Version < 1 {
		return fmt.Errorf("invalid envelope version %d", env.Version)
	}

	recipients, err := LoadRecipients()
	if err != nil {
		return err
	}
	cipher, err := EncryptValue(recipients, profile, field, value, env.Version+1)
	if err != nil {
		return err
	}
	return c.Put(Path(profile, field), "rotate "+Path(profile, field), remote.SHA, cipher)
}

func findField(tpl Template, id string) Field {
	for _, f := range tpl.Fields {
		if f.ID == id {
			return f
		}
	}
	return Field{ID: id}
}
