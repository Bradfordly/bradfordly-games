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
	"strconv"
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

// Package is one game, parsed from its projection.
type Package struct {
	Runtime  Runtime
	Files    []File
	Settings []Setting // In the package's order.

	idleDefaults idleDefaults
}

// Runtime holds the runtime fields that prepare uses.
type Runtime struct {
	DataOwner Owner             `json:"dataOwner"`
	Env       map[string]string `json:"env"`
}

// Owner is the user and group that a game's container runs as.
type Owner struct {
	UID int `json:"uid"`
	GID int `json:"gid"`
}

// File is a file with managed keys. Its path is relative to the server's world directory.
type File struct {
	ID   string `json:"id"`
	Path string `json:"path"`
}

// Setting is one value that an admin can set.
type Setting struct {
	Key      string
	Secret   bool
	Required bool // Only for a secret: the server can't start without it.
	Target   Target

	schema       *jsonschema.Schema
	integer      bool
	defaultValue any
}

// Target says where a setting's value goes: to Env, or to Pointer in the file with the id File.
type Target struct {
	Env string `json:"env"`
	// True and False replace the texts of a boolean, when set.
	True  *string `json:"true"`
	False *string `json:"false"`

	File    string           `json:"file"`
	Pointer jsontext.Pointer `json:"pointer"`
}

// Record is a server record that passed its package's schema.
type Record struct {
	// Values holds every non-secret setting. Numbers are json.Number in their canonical form:
	// whole numbers in plain decimal, others in Go's shortest form without an exponent.
	Values map[string]any

	// lifecycle holds the stored overrides, unchecked until Package.Lifecycle reads them.
	lifecycle map[string]any
}

// ParsePackage reads a package projection. It trusts synth's checks and ignores fields it doesn't
// use, so it also accepts a full manifest.
func ParsePackage(data []byte) (*Package, error) {
	var projection struct {
		Runtime  Runtime `json:"runtime"`
		Files    []File  `json:"files"`
		Settings []struct {
			Key      string         `json:"key"`
			Secret   bool           `json:"secret"`
			Required bool           `json:"required"`
			Target   Target         `json:"target"`
			Schema   jsontext.Value `json:"schema"`
		} `json:"settings"`
		Signals struct {
			IdleDefaults idleDefaults `json:"idleDefaults"`
		} `json:"signals"`
	}
	if jsontext.Value(data).Kind() != jsontext.KindBeginObject || jsonv2.Unmarshal(data, &projection) != nil {
		return nil, errPackage
	}

	pkg := &Package{
		Runtime:      projection.Runtime,
		Files:        projection.Files,
		idleDefaults: projection.Signals.IdleDefaults,
	}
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
		pkg.Settings = append(pkg.Settings, Setting{
			Key:          s.Key,
			Secret:       s.Secret,
			Required:     s.Required,
			Target:       s.Target,
			schema:       schema,
			integer:      fragment["type"] == "integer",
			defaultValue: fragment["default"],
		})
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
	for _, s := range p.Settings {
		if s.Secret {
			continue
		}
		value, ok := stored[s.Key]
		if !ok {
			value = s.defaultValue
		}
		if failed := fieldErrors(s.Key, s.schema, value); failed != nil {
			failures = append(failures, failed...)
			continue
		}
		if number, ok := value.(json.Number); ok {
			if value, ok = canonicalNumber(number, s.integer); !ok {
				failures = append(failures, FieldError{s.Key, "type"})
			}
		}
		values[s.Key] = value
	}
	if failures != nil {
		return nil, failures
	}
	return &Record{Values: values, lifecycle: lifecycle}, nil
}

// CheckSecret checks the value of a secret setting.
func (p *Package) CheckSecret(key, value string) error {
	for _, s := range p.Settings {
		if s.Key != key || !s.Secret {
			continue
		}
		if failures := fieldErrors(key, s.schema, value); failures != nil {
			return ValidationError(failures)
		}
		return nil
	}
	return errNotSecret
}

// canonicalNumber rewrites a valid number in the form that Record.Values promises. It returns
// false for one that a float64 can't hold.
func canonicalNumber(number json.Number, integer bool) (json.Number, bool) {
	if integer {
		whole, _ := new(big.Rat).SetString(number.String()) // fieldErrors checked that this works.
		return json.Number(whole.Num().String()), true
	}
	float, err := number.Float64()
	return json.Number(strconv.FormatFloat(float, 'f', -1, 64)), err == nil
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
