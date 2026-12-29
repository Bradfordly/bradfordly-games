// Package catalog reads package projections and server records (ADR-0004, "Validation").
package catalog

import (
	"bytes"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"unicode"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

// These replace the JSON decoder's own errors, which quote the input.
var (
	errPackage = errors.New("package projection is not valid: malformed JSON, a duplicate key or an unexpected type")
	errRecord  = errors.New("server record is not valid: malformed JSON, a duplicate key or an unexpected type")
	errVersion = errors.New("server record version is not 1")

	errNotSecret = errors.New("the package has no secret setting with this key")
)

// Package is one game's settings, parsed from its projection.
type Package struct {
	settings     []setting
	idleDefaults idleDefaults
}

type setting struct {
	key          string
	secret       bool
	schema       *jsonschema.Schema
	defaultValue any
}

// Record is a server record that passed its package's schema.
type Record struct {
	// Values holds every non-secret setting. Numbers are json.Number, so none loses precision.
	Values map[string]any

	// lifecycle holds the stored overrides, unchecked until Package.Lifecycle reads them.
	lifecycle map[string]any
}

// ParsePackage reads a package projection. It trusts synth's checks and ignores fields it doesn't
// use, so it also accepts a full manifest.
func ParsePackage(data []byte) (*Package, error) {
	var projection struct {
		Settings []struct {
			Key    string         `json:"key"`
			Secret bool           `json:"secret"`
			Schema jsontext.Value `json:"schema"`
		} `json:"settings"`
		Signals struct {
			IdleDefaults idleDefaults `json:"idleDefaults"`
		} `json:"signals"`
	}
	if jsontext.Value(data).Kind() != jsontext.KindBeginObject || jsonv2.Unmarshal(data, &projection) != nil {
		return nil, errPackage
	}

	pkg := &Package{idleDefaults: projection.Signals.IdleDefaults}
	for _, s := range projection.Settings {
		fragment, ok := decodeObject(s.Schema)
		if !ok {
			return nil, errPackage
		}
		schema, err := compile(fragment)
		if err != nil {
			// This error quotes only the package's own schema, never a stored value.
			return nil, fmt.Errorf("setting %s: schema does not compile: %w", s.Key, err)
		}
		pkg.settings = append(pkg.settings, setting{s.Key, s.Secret, schema, fragment["default"]})
	}
	return pkg, nil
}

// ParseRecord reads a server record, ignores unknown keys, fills absent values from the package's
// defaults and validates every value. A bad lifecycle override doesn't fail it: see Lifecycle.
// It doesn't limit the size of data, so a caller that takes data from a request must.
func (p *Package) ParseRecord(data []byte) (*Record, error) {
	doc, ok := decodeObject(data)
	if !ok {
		return nil, errRecord
	}
	if doc["v"] != json.Number("1") {
		return nil, errVersion
	}
	stored, ok := optionalObject(doc, "values")
	if !ok {
		return nil, errRecord
	}
	lifecycle, ok := optionalObject(doc, "lifecycle")
	if !ok {
		return nil, errRecord
	}

	values := map[string]any{}
	var failures ValidationError
	for _, s := range p.settings {
		if s.secret {
			continue
		}
		value, ok := stored[s.key]
		if !ok {
			value = s.defaultValue
		}
		values[s.key] = value
		failures = append(failures, fieldErrors(s.key, s.schema, value)...)
	}
	if failures != nil {
		return nil, failures
	}
	return &Record{Values: values, lifecycle: lifecycle}, nil
}

// CheckSecret checks the value of a secret setting.
func (p *Package) CheckSecret(key, value string) error {
	for _, s := range p.settings {
		if s.key != key || !s.secret {
			continue
		}
		if failures := fieldErrors(key, s.schema, value); failures != nil {
			return ValidationError(failures)
		}
		return nil
	}
	return errNotSecret
}

func compile(fragment map[string]any) (*jsonschema.Schema, error) {
	const url = "urn:setting"
	compiler := jsonschema.NewCompiler()
	if err := compiler.AddResource(url, fragment); err != nil {
		return nil, err
	}
	return compiler.Compile(url)
}

// decodeObject decodes one JSON object the way the validator expects it. Unlike encoding/json, it
// rejects duplicate keys.
func decodeObject(data []byte) (map[string]any, bool) {
	if !jsontext.Value(data).IsValid() {
		return nil, false
	}
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
	object, ok := doc.(map[string]any)
	return object, ok && err == nil
}

// optionalObject returns nil for a missing key, and false for a value that isn't an object.
func optionalObject(doc map[string]any, key string) (map[string]any, bool) {
	value, ok := doc[key]
	if !ok {
		return nil, true
	}
	object, ok := value.(map[string]any)
	return object, ok
}

// ValidationError lists every invalid value, in settings order.
type ValidationError []FieldError

// FieldError names a setting and the rule that its value breaks. It never holds the value.
type FieldError struct {
	SettingKey string `json:"settingKey"`
	Keyword    string `json:"keyword"`
}

func (e ValidationError) Error() string {
	parts := make([]string, len(e))
	for i, field := range e {
		parts[i] = field.SettingKey + " fails " + field.Keyword
	}
	return "invalid settings: " + strings.Join(parts, ", ")
}

// fieldErrors checks one value against its schema and the string rules. It keeps only the failing
// keywords, because the validator's own errors quote the value.
func fieldErrors(key string, schema *jsonschema.Schema, value any) []FieldError {
	var failures []FieldError
	fail := func(keyword string) { failures = append(failures, FieldError{key, keyword}) }

	if number, ok := value.(json.Number); ok {
		// The validator panics on an exponent that big.Rat won't expand, such as 1e9999999.
		if _, ok := new(big.Rat).SetString(number.String()); !ok {
			fail("type")
			return failures
		}
	}
	if err := schema.Validate(value); err != nil {
		for _, cause := range err.(*jsonschema.ValidationError).Causes {
			fail(strings.Join(cause.ErrorKind.KeywordPath(), "/"))
		}
	}
	if text, ok := value.(string); ok {
		if strings.ContainsFunc(text, unicode.IsControl) {
			fail("controlCharacters")
		}
		if strings.Contains(text, "{{") {
			fail("doubleBraces")
		}
	}
	return failures
}
