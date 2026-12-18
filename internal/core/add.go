package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Add encrypts one profile and uploads it. meta is written last as the completion marker.
func Add(c *Client, tpl Template, profile string, values map[string][]byte) error {
	if err := ValidateProfile(profile); err != nil {
		return err
	}
	defer func() {
		for _, v := range values {
			clear(v)
		}
	}()

	_, err := c.Get(MetaPath(profile), c.Branch)
	if err == nil {
		return fmt.Errorf("profile %q already exists", profile)
	}
	if !errors.Is(err, ErrNotFound) {
		return err
	}

	wd, err := os.Getwd()
	if err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(wd, MetaPath(profile))); err == nil {
		return fmt.Errorf("local draft %q already exists", MetaPath(profile))
	}

	recipients, err := LoadRecipients()
	if err != nil {
		return err
	}
	for _, f := range tpl.Fields {
		v, ok := values[f.ID]
		if !ok {
			return fmt.Errorf("missing value for field %q", f.ID)
		}
		if err := f.Validate(v); err != nil {
			return fmt.Errorf("%s: %w", f.ID, err)
		}
		cipher, err := EncryptValue(recipients, profile, f.ID, v, 1)
		if err != nil {
			return err
		}
		if err := c.Put(Path(profile, f.ID), "add "+Path(profile, f.ID), "", cipher); err != nil {
			return err
		}
	}

	b, err := json.Marshal(NewMeta(tpl, profile))
	if err != nil {
		return err
	}
	return c.Put(MetaPath(profile), "add "+MetaPath(profile), "", b)
}
