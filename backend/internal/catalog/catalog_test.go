package catalog_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Bradfordly/bradfordly-games/backend/internal/catalog"
)

func parsePackage(t *testing.T, projection string) *catalog.Package {
	t.Helper()
	pkg, err := catalog.ParsePackage([]byte(projection))
	if err != nil {
		t.Fatalf("ParsePackage: %v", err)
	}
	return pkg
}

func hytale(t *testing.T) *catalog.Package {
	t.Helper()
	return parsePackage(t, string(readFile(t, filepath.Join(catalogDir, "hytale.json"))))
}

func assertJSON(t *testing.T, got any, want string) {
	t.Helper()
	encoded, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	var gotDoc, wantDoc any
	if err := json.Unmarshal(encoded, &gotDoc); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(want), &wantDoc); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotDoc, wantDoc) {
		t.Errorf("got  %s\nwant %s", encoded, want)
	}
}

func TestParseRecordFillsDefaultsAndIgnoresUnknownKeys(t *testing.T) {
	const hytaleDefaults = `{"serverName":"Bradfordly Hytale","motd":"","maxPlayers":10,"password":"","allowOp":false,"gameMode":"Adventure","viewRadius":12,"ignoreBrokenMods":false}`
	tests := map[string]struct{ record, want string }{
		"a stored value and an unknown setting": {
			`{"v":1,"values":{"maxPlayers":8,"oldKey":"x"}}`,
			`{"serverName":"Bradfordly Hytale","motd":"","maxPlayers":8,"password":"","allowOp":false,"gameMode":"Adventure","viewRadius":12,"ignoreBrokenMods":false}`,
		},
		"no values":             {`{"v":1}`, hytaleDefaults},
		"an unknown record key": {`{"v":1,"extra":{"a":1},"values":{}}`, hytaleDefaults},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			record, err := hytale(t).ParseRecord([]byte(test.record))
			if err != nil {
				t.Fatalf("ParseRecord: %v", err)
			}
			assertJSON(t, record.Values, test.want)
		})
	}
}

// secretProjection is a package with one setting and one secret.
const secretProjection = `{"settings":[
	{"key":"motd","schema":{"type":"string","maxLength":9,"default":"hi"}},
	{"key":"rconPassword","secret":true,"schema":{"type":"string","minLength":12,"maxLength":64,"pattern":"^[a-z]+$"}}]}`

func TestParseRecordIgnoresASecretStoredInValues(t *testing.T) {
	record, err := parsePackage(t, secretProjection).ParseRecord([]byte(`{"v":1,"values":{"rconPassword":"abc"}}`))
	if err != nil {
		t.Fatalf("ParseRecord: %v", err)
	}
	assertJSON(t, record.Values, `{"motd":"hi"}`)
}

func TestParsePackageRejects(t *testing.T) {
	tests := map[string]string{
		"a duplicate top-level key":           `{"settings":[],"settings":[]}`,
		"a duplicate key in a schema":         `{"settings":[{"key":"a","schema":{"type":"string","type":"integer"}}]}`,
		"a duplicate key in an unknown field": `{"runtime":{"ports":[{"port":1,"port":2}]},"settings":[]}`,
		"malformed JSON":                      `{"settings":[}`,
		"data after the value":                `{"settings":[]} {}`,
		"a value that isn't an object":        `null`,
		"a setting without a schema":          `{"settings":[{"key":"a"}]}`,
		"a pattern that isn't RE2":            `{"settings":[{"key":"a","schema":{"type":"string","maxLength":9,"pattern":"(?=a)","default":""}}]}`,
	}
	for name, projection := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := catalog.ParsePackage([]byte(projection)); err == nil {
				t.Error("no error")
			}
		})
	}
}

func TestParsePackageSaysWhyASchemaDoesNotCompile(t *testing.T) {
	_, err := catalog.ParsePackage([]byte(
		`{"settings":[{"key":"motd","schema":{"type":"string","maxLength":9,"pattern":"(?=a)","default":""}}]}`))
	if err == nil {
		t.Fatal("no error")
	}
	for _, want := range []string{"motd", "(?=a)", "invalid or unsupported Perl syntax"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("%q doesn't contain %q", err, want)
		}
	}
}

func TestParseRecordRejects(t *testing.T) {
	tests := map[string]string{
		"a duplicate top-level key":           `{"v":1,"v":1}`,
		"a duplicate setting":                 `{"v":1,"values":{"motd":"a","motd":"b"}}`,
		"a duplicate key in an ignored value": `{"v":1,"values":{"oldKey":[{"a":1,"a":2}]}}`,
		"malformed JSON":                      `{"v":1,"values":{`,
		"data after the value":                `{"v":1} {}`,
		"a value that isn't an object":        `null`,
		"another version":                     `{"v":2,"values":{}}`,
		"a missing version":                   `{"values":{}}`,
		"null values":                         `{"v":1,"values":null}`,
		"an array of values":                  `{"v":1,"values":[]}`,
		"a null lifecycle":                    `{"v":1,"lifecycle":null}`,
		"a lifecycle that is a number":        `{"v":1,"lifecycle":30}`,
	}
	for name, record := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := hytale(t).ParseRecord([]byte(record)); err == nil {
				t.Error("no error")
			}
		})
	}
}

func TestParseRecordReportsInvalidValues(t *testing.T) {
	long := strings.Repeat("x", 65)
	tests := map[string]struct {
		values string
		want   catalog.ValidationError
	}{
		"maxPlayers 11":       {`{"maxPlayers":11}`, catalog.ValidationError{{"maxPlayers", "maximum"}}},
		"maxPlayers 0":        {`{"maxPlayers":0}`, catalog.ValidationError{{"maxPlayers", "minimum"}}},
		"maxPlayers as text":  {`{"maxPlayers":"8"}`, catalog.ValidationError{{"maxPlayers", "type"}}},
		"empty serverName":    {`{"serverName":""}`, catalog.ValidationError{{"serverName", "minLength"}}},
		"65-character name":   {`{"serverName":"` + long + `"}`, catalog.ValidationError{{"serverName", "maxLength"}}},
		"unknown gameMode":    {`{"gameMode":"Survival"}`, catalog.ValidationError{{"gameMode", "oneOf"}}},
		"null motd":           {`{"motd":null}`, catalog.ValidationError{{"motd", "type"}}},
		"newline":             {`{"motd":"a\nb"}`, catalog.ValidationError{{"motd", "controlCharacters"}}},
		"tab":                 {`{"motd":"a\tb"}`, catalog.ValidationError{{"motd", "controlCharacters"}}},
		"U+0000":              {`{"motd":"a\u0000b"}`, catalog.ValidationError{{"motd", "controlCharacters"}}},
		"U+007F":              {`{"motd":"a\u007fb"}`, catalog.ValidationError{{"motd", "controlCharacters"}}},
		"U+009F":              {`{"motd":"a\u009fb"}`, catalog.ValidationError{{"motd", "controlCharacters"}}},
		"double braces":       {`{"motd":"a{{b"}`, catalog.ValidationError{{"motd", "doubleBraces"}}},
		"two bad settings":    {`{"gameMode":"Survival","maxPlayers":11}`, catalog.ValidationError{{"maxPlayers", "maximum"}, {"gameMode", "oneOf"}}},
		"two failures in one": {`{"motd":"{{\n"}`, catalog.ValidationError{{"motd", "controlCharacters"}, {"motd", "doubleBraces"}}},
		"single braces":       {`{"motd":"a{b{c"}`, nil},
		"non-ASCII text":      {`{"motd":"Grüße 🎮"}`, nil},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := hytale(t).ParseRecord([]byte(`{"v":1,"values":` + test.values + `}`))
			assertFailures(t, err, test.want)
		})
	}
}

// assertFailures checks that err is exactly the wanted ValidationError, or nil when want is.
func assertFailures(t *testing.T, err error, want catalog.ValidationError) {
	t.Helper()
	got, ok := errors.AsType[catalog.ValidationError](err)
	if err != nil && !ok {
		t.Fatalf("not a ValidationError: %v", err)
	}
	if !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

// The validator panics on a number whose exponent big.Rat refuses to expand.
func TestParseRecordRejectsHugeExponents(t *testing.T) {
	pkg := parsePackage(t, `{"settings":[{"key":"rate","schema":{"type":"number","minimum":0,"default":1.5}}]}`)
	for _, number := range []string{"1e9999999", "1e-9999999", "[1e9999999]", `{"a":[1e9999999]}`} {
		_, err := pkg.ParseRecord([]byte(`{"v":1,"values":{"rate":` + number + `}}`))
		assertFailures(t, err, catalog.ValidationError{{"rate", "type"}})
	}
}

func TestCheckSecret(t *testing.T) {
	tests := map[string]struct {
		value string
		want  catalog.ValidationError
	}{
		"valid":              {"abcdefghijkl", nil},
		"breaks the pattern": {"hunter2-SECRET", catalog.ValidationError{{"rconPassword", "pattern"}}},
		"has a newline": {"abcdefghijkl\n", catalog.ValidationError{
			{"rconPassword", "pattern"}, {"rconPassword", "controlCharacters"}}},
		"has double braces": {"abcdefghijkl{{", catalog.ValidationError{
			{"rconPassword", "pattern"}, {"rconPassword", "doubleBraces"}}},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			err := parsePackage(t, secretProjection).CheckSecret("rconPassword", test.value)
			assertFailures(t, err, test.want)
		})
	}
}

func TestCheckSecretRejectsOtherKeys(t *testing.T) {
	for _, key := range []string{"motd", "unknown"} {
		if err := parsePackage(t, secretProjection).CheckSecret(key, "abcdefghijkl"); err == nil {
			t.Errorf("no error for %s", key)
		}
	}
}

func TestErrorsNeverRevealAValue(t *testing.T) {
	record := func(format string) func(*testing.T, string) error {
		return func(t *testing.T, value string) error {
			_, err := hytale(t).ParseRecord([]byte(strings.ReplaceAll(format, "VALUE", value)))
			return err
		}
	}
	tests := map[string]func(*testing.T, string) error{
		"a failing secret": func(t *testing.T, value string) error {
			return parsePackage(t, secretProjection).CheckSecret("rconPassword", value)
		},
		"a failing setting":             record(`{"v":1,"values":{"password":"VALUE\n"}}`),
		"a failing choice":              record(`{"v":1,"values":{"gameMode":"VALUE"}}`),
		"a record cut off in password":  record(`{"v":1,"values":{"password":"VALUE`),
		"a bad escape in password":      record(`{"v":1,"values":{"password":"VALUE\q"}}`),
		"a stray value after password":  record(`{"v":1,"values":{"password":"x" VALUE}}`),
		"password twice":                record(`{"v":1,"values":{"password":"VALUE","password":"VALUE"}}`),
		"a duplicate key named a value": record(`{"v":1,"VALUE":1,"VALUE":1}`),
		"a version that is a value":     record(`{"v":"VALUE"}`),
	}
	for name, fail := range tests {
		t.Run(name, func(t *testing.T) {
			hunter, other := errorForms(t, fail(t, "hunter2-SECRET")), errorForms(t, fail(t, "other-SECRET-9"))
			if !slices.Equal(hunter, other) {
				t.Errorf("the error depends on the value:\n%q\n%q", hunter, other)
			}
			for _, form := range hunter {
				if strings.Contains(form, "hunter2") {
					t.Errorf("the error reveals the value: %s", form)
				}
			}
		})
	}
}

// errorForms renders err and every error it unwraps to in each way a caller might log it.
func errorForms(t *testing.T, err error) []string {
	t.Helper()
	if err == nil {
		t.Fatal("no error")
	}
	encoded, jsonErr := json.Marshal(err)
	if jsonErr != nil {
		t.Fatal(jsonErr)
	}
	forms := []string{string(encoded)}
	for _, verb := range []string{"%v", "%+v", "%#v"} {
		forms = append(forms, fmt.Sprintf(verb, err))
	}
	switch wrapper := err.(type) {
	case interface{ Unwrap() error }:
		if inner := wrapper.Unwrap(); inner != nil {
			forms = append(forms, errorForms(t, inner)...)
		}
	case interface{ Unwrap() []error }:
		for _, inner := range wrapper.Unwrap() {
			forms = append(forms, errorForms(t, inner)...)
		}
	}
	return forms
}
