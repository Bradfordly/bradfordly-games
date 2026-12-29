package catalog_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"regexp/syntax"
	"slices"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/Bradfordly/bradfordly-games/backend/internal/catalog"
)

const (
	catalogDir     = "../../../catalog"
	metaSchemaFile = "package.schema.json"
)

// logSamples are lines from one game's log, without ANSI codes.
type logSamples struct {
	// matches has the lines that each pattern in the manifest's signals must match.
	matches map[string][]string
	// chat has lines that a player can cause. No signal pattern may match them.
	chat []string
}

const hytaleChat = "[2026/10/13 18:00:00   INFO] [World|default] brad: "

// samples has an entry for every package id in catalog/.
var samples = map[string]logSamples{
	// Constructed from ADR-0004's patterns, not captured. Replace them after the first boot (#37).
	"hytale": {
		matches: map[string][]string{
			"readyPattern": {"[2026/10/13 18:00:00   INFO] [HytaleServer] Hytale Server Booted!"},
			"authRequiredPattern": {
				"Please visit: https://oauth.accounts.hytale.com/device?user_code=ABCD-1234",
				"[2026/10/13 18:00:00   WARN] [HytaleServer] No server tokens configured",
			},
		},
		chat: []string{
			hytaleChat + "[HytaleServer] Hytale Server Booted!",
			hytaleChat + "Please visit: https://oauth.accounts.hytale.com/",
			hytaleChat + "[HytaleServer] No server tokens configured",
		},
	},
}

func TestManifests(t *testing.T) {
	metaSchema := compileMetaSchema(t)
	files, err := filepath.Glob(filepath.Join(catalogDir, "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	manifests := 0
	for _, file := range files {
		if filepath.Base(file) == metaSchemaFile {
			continue
		}
		manifests++
		id := strings.TrimSuffix(filepath.Base(file), ".json")
		t.Run(id, func(t *testing.T) { checkManifest(t, metaSchema, id, readFile(t, file)) })
	}
	if manifests == 0 {
		t.Fatalf("no manifest in %s", catalogDir)
	}
}

func checkManifest(t *testing.T, metaSchema *jsonschema.Schema, id string, data []byte) {
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if err := metaSchema.Validate(doc); err != nil {
		t.Fatal(err)
	}

	// This also compiles every setting's pattern with Go's regexp.
	pkg := parsePackage(t, string(data))
	if _, err := pkg.ParseRecord([]byte(`{"v":1}`)); err != nil {
		t.Errorf("defaults: %v", err)
	}

	var manifest struct {
		Signals  map[string]any `json:"signals"`
		Settings []struct {
			Key    string `json:"key"`
			Secret bool   `json:"secret"`
			Schema struct {
				OneOf []struct {
					Const any `json:"const"`
				} `json:"oneOf"`
			} `json:"schema"`
		} `json:"settings"`
	}
	if err := json.Unmarshal(data, &manifest); err != nil {
		t.Fatal(err)
	}
	for _, setting := range manifest.Settings {
		for _, choice := range setting.Schema.OneOf {
			if err := checkChoice(t, pkg, setting.Key, setting.Secret, choice.Const); err != nil {
				t.Errorf("choice %v: %v", choice.Const, err)
			}
		}
	}

	if len(samples[id].chat) == 0 {
		t.Error("samples has no chat line for this package")
	}
	for name, value := range manifest.Signals {
		if strings.HasSuffix(name, "Pattern") {
			checkSignalPattern(t, name, value.(string), samples[id])
		}
	}
}

func checkChoice(t *testing.T, pkg *catalog.Package, key string, secret bool, choice any) error {
	if secret {
		text, ok := choice.(string)
		if !ok {
			t.Fatalf("secret %s has a choice that isn't a string", key)
		}
		return pkg.CheckSecret(key, text)
	}
	record, err := json.Marshal(map[string]any{"v": 1, "values": map[string]any{key: choice}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = pkg.ParseRecord(record)
	return err
}

func checkSignalPattern(t *testing.T, name, pattern string, samples logSamples) {
	compiled, err := regexp.Compile(pattern)
	if err != nil {
		t.Errorf("%s: %v", name, err)
		return
	}
	if !isAnchored(t, pattern) {
		t.Errorf("%s: an alternative doesn't start with an anchor, so a chat message could match it", name)
	}
	if len(samples.matches[name]) == 0 {
		t.Errorf("samples has no line for %s", name)
	}
	for _, line := range samples.matches[name] {
		if !compiled.MatchString(line) {
			t.Errorf("%s doesn't match %q", name, line)
		}
	}
	for _, line := range samples.chat {
		if compiled.MatchString(line) {
			t.Errorf("%s matches the chat line %q", name, line)
		}
	}
}

func TestIsAnchored(t *testing.T) {
	for _, pattern := range []string{`^a`, `^a|^b`, `^(a|b)`, `(^a|^b)`, `(?m)^a`, `\Aa`} {
		if !isAnchored(t, pattern) {
			t.Errorf("%s is anchored", pattern)
		}
	}
	for _, pattern := range []string{`a`, `^a|b`, `(^a|b)`, `(^a)?b`, `^*a`} {
		if isAnchored(t, pattern) {
			t.Errorf("%s isn't anchored", pattern)
		}
	}
}

// isAnchored reports whether every top-level alternative starts with a line or text anchor.
func isAnchored(t *testing.T, pattern string) bool {
	t.Helper()
	tree, err := syntax.Parse(pattern, syntax.Perl) // The flags that regexp.Compile uses.
	if err != nil {
		t.Fatal(err)
	}
	return startsWithAnchor(tree)
}

func startsWithAnchor(node *syntax.Regexp) bool {
	switch node.Op {
	case syntax.OpBeginLine, syntax.OpBeginText:
		return true
	case syntax.OpCapture, syntax.OpConcat:
		return startsWithAnchor(node.Sub[0])
	case syntax.OpAlternate:
		return !slices.ContainsFunc(node.Sub, func(sub *syntax.Regexp) bool { return !startsWithAnchor(sub) })
	default: // Includes repeats, because ^* and (^a)? can match without the anchor.
		return false
	}
}

func compileMetaSchema(t *testing.T) *jsonschema.Schema {
	t.Helper()
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(readFile(t, filepath.Join(catalogDir, metaSchemaFile))))
	if err != nil {
		t.Fatal(err)
	}
	compiler := jsonschema.NewCompiler()
	if err := compiler.AddResource(metaSchemaFile, doc); err != nil {
		t.Fatal(err)
	}
	schema, err := compiler.Compile(metaSchemaFile)
	if err != nil {
		t.Fatal(err)
	}
	return schema
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
