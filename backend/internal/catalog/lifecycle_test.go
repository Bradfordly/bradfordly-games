package catalog_test

import (
	"slices"
	"testing"

	"github.com/Bradfordly/bradfordly-games/backend/internal/catalog"
)

func TestLifecycle(t *testing.T) {
	const (
		noDefaults   = `{"settings":[]}`
		emptyDefault = `{"settings":[],"signals":{"idleDefaults":{"emptyMinutes":10}}}`
		allDefaults  = `{"settings":[],"signals":{"idleDefaults":{"emptyMinutes":10,"noJoinMinutes":25,"peerMinPackets":100}}}`
	)
	fallback := catalog.Lifecycle{IdleEmptyMinutes: 15, IdleNoJoinMinutes: 20, PeerMinPackets: 60}
	tests := map[string]struct {
		projection string
		overrides  string
		want       catalog.Lifecycle
		failures   []catalog.FieldError
	}{
		"no idleDefaults":           {noDefaults, `{}`, catalog.Lifecycle{15, 20, 60}, nil},
		"one idle default":          {emptyDefault, `{}`, catalog.Lifecycle{10, 20, 60}, nil},
		"every idle default":        {allDefaults, `{}`, catalog.Lifecycle{10, 25, 100}, nil},
		"an override":               {emptyDefault, `{"idleEmptyMinutes":30}`, catalog.Lifecycle{30, 20, 60}, nil},
		"an override over fallback": {noDefaults, `{"peerMinPackets":70}`, catalog.Lifecycle{15, 20, 70}, nil},
		"an unknown key":            {emptyDefault, `{"emptyMinutes":30}`, catalog.Lifecycle{10, 20, 60}, nil},

		"empty 5":    {emptyDefault, `{"idleEmptyMinutes":5}`, catalog.Lifecycle{5, 20, 60}, nil},
		"empty 60":   {emptyDefault, `{"idleEmptyMinutes":60}`, catalog.Lifecycle{60, 20, 60}, nil},
		"empty 4":    {emptyDefault, `{"idleEmptyMinutes":4}`, catalog.Lifecycle{10, 20, 60}, []catalog.FieldError{{"idleEmptyMinutes", "minimum"}}},
		"empty 61":   {emptyDefault, `{"idleEmptyMinutes":61}`, catalog.Lifecycle{10, 20, 60}, []catalog.FieldError{{"idleEmptyMinutes", "maximum"}}},
		`empty "30"`: {emptyDefault, `{"idleEmptyMinutes":"30"}`, catalog.Lifecycle{10, 20, 60}, []catalog.FieldError{{"idleEmptyMinutes", "type"}}},
		"empty 5.5":  {emptyDefault, `{"idleEmptyMinutes":5.5}`, catalog.Lifecycle{10, 20, 60}, []catalog.FieldError{{"idleEmptyMinutes", "type"}}},
		"empty null": {emptyDefault, `{"idleEmptyMinutes":null}`, catalog.Lifecycle{10, 20, 60}, []catalog.FieldError{{"idleEmptyMinutes", "type"}}},
		"empty 3e1":  {emptyDefault, `{"idleEmptyMinutes":3e1}`, catalog.Lifecycle{30, 20, 60}, nil},

		"no-join 10": {allDefaults, `{"idleNoJoinMinutes":10}`, catalog.Lifecycle{10, 10, 100}, nil},
		"no-join 60": {allDefaults, `{"idleNoJoinMinutes":60}`, catalog.Lifecycle{10, 60, 100}, nil},
		"no-join 9":  {allDefaults, `{"idleNoJoinMinutes":9}`, catalog.Lifecycle{10, 25, 100}, []catalog.FieldError{{"idleNoJoinMinutes", "minimum"}}},
		"no-join 61": {allDefaults, `{"idleNoJoinMinutes":61}`, catalog.Lifecycle{10, 25, 100}, []catalog.FieldError{{"idleNoJoinMinutes", "maximum"}}},

		"packets 10":   {allDefaults, `{"peerMinPackets":10}`, catalog.Lifecycle{10, 25, 10}, nil},
		"packets 1000": {allDefaults, `{"peerMinPackets":1000}`, catalog.Lifecycle{10, 25, 1000}, nil},
		"packets 9":    {allDefaults, `{"peerMinPackets":9}`, catalog.Lifecycle{10, 25, 100}, []catalog.FieldError{{"peerMinPackets", "minimum"}}},
		"packets 1001": {allDefaults, `{"peerMinPackets":1001}`, catalog.Lifecycle{10, 25, 100}, []catalog.FieldError{{"peerMinPackets", "maximum"}}},

		"one bad override beside a good one": {emptyDefault, `{"idleEmptyMinutes":4,"idleNoJoinMinutes":30}`,
			catalog.Lifecycle{10, 30, 60}, []catalog.FieldError{{"idleEmptyMinutes", "minimum"}}},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			pkg := parsePackage(t, test.projection)
			record, err := pkg.ParseRecord([]byte(`{"v":1,"lifecycle":` + test.overrides + `}`))
			if err != nil {
				t.Fatalf("ParseRecord: %v", err)
			}
			got, failures := pkg.Lifecycle(record, fallback)
			if got != test.want {
				t.Errorf("got %+v, want %+v", got, test.want)
			}
			if !slices.Equal(failures, test.failures) {
				t.Errorf("got failures %v, want %v", failures, test.failures)
			}
		})
	}
}
