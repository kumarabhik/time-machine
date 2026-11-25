package manifest

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

// ErrInvalid means a manifest does not satisfy contracts/manifest.schema.json.
var ErrInvalid = errors.New("manifest: does not match contracts/manifest.schema.json")

// Validator checks manifests against the contract schema.
type Validator struct{ schema *jsonschema.Schema }

// NewValidator compiles <repoRoot>/contracts/manifest.schema.json.
func NewValidator(repoRoot string) (*Validator, error) {
	path := filepath.Join(repoRoot, "contracts", "manifest.schema.json")
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open manifest schema: %w", err)
	}
	defer f.Close()
	doc, err := jsonschema.UnmarshalJSON(f)
	if err != nil {
		return nil, fmt.Errorf("parse manifest schema: %w", err)
	}
	c := jsonschema.NewCompiler()
	c.AssertFormat()
	if err := c.AddResource(path, doc); err != nil {
		return nil, err
	}
	s, err := c.Compile(path)
	if err != nil {
		return nil, fmt.Errorf("compile manifest schema: %w", err)
	}
	return &Validator{schema: s}, nil
}

// Validate checks m against the schema.
func (v *Validator) Validate(m Manifest) error {
	b, err := Canonical(m)
	if err != nil {
		return err
	}
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(b))
	if err != nil {
		return err
	}
	if err := v.schema.Validate(inst); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	return nil
}
