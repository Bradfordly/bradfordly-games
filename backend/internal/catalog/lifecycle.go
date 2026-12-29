package catalog

import (
	"encoding/json"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

// Lifecycle holds the idle settings that every server has (ADR-0004, "Settings vocabulary").
type Lifecycle struct {
	IdleEmptyMinutes  int
	IdleNoJoinMinutes int
	PeerMinPackets    int
}

// idleDefaults is the projection's signals.idleDefaults. A nil field has no package default.
type idleDefaults struct {
	EmptyMinutes   *int `json:"emptyMinutes"`
	NoJoinMinutes  *int `json:"noJoinMinutes"`
	PeerMinPackets *int `json:"peerMinPackets"`
}

// The ranges are ADR-0004's lifecycle bounds.
var (
	idleEmptyMinutesSchema  = integerBetween(5, 60)
	idleNoJoinMinutesSchema = integerBetween(10, 60)
	peerMinPacketsSchema    = integerBetween(10, 1000)
)

func integerBetween(minimum, maximum int) *jsonschema.Schema {
	schema, err := compile(map[string]any{"type": "integer", "minimum": minimum, "maximum": maximum})
	if err != nil {
		panic(err) // The fragment is constant, so any test run would show this.
	}
	return schema
}

// Lifecycle resolves each value separately: the record's override, then the package's
// idleDefaults, then fallback. It skips an override that is out of range and reports it.
func (p *Package) Lifecycle(record *Record, fallback Lifecycle) (Lifecycle, []FieldError) {
	var failures []FieldError
	resolve := func(key string, schema *jsonschema.Schema, packageDefault *int, fallback int) int {
		if override, ok := record.lifecycle[key]; ok {
			failed := fieldErrors(key, schema, override)
			if failed == nil {
				// The schema accepts only small whole numbers, but in any notation, such as 3e1.
				number, _ := override.(json.Number).Float64()
				return int(number)
			}
			failures = append(failures, failed...)
		}
		if packageDefault != nil {
			return *packageDefault
		}
		return fallback
	}

	defaults := p.idleDefaults
	resolved := Lifecycle{
		IdleEmptyMinutes:  resolve("idleEmptyMinutes", idleEmptyMinutesSchema, defaults.EmptyMinutes, fallback.IdleEmptyMinutes),
		IdleNoJoinMinutes: resolve("idleNoJoinMinutes", idleNoJoinMinutesSchema, defaults.NoJoinMinutes, fallback.IdleNoJoinMinutes),
		PeerMinPackets:    resolve("peerMinPackets", peerMinPacketsSchema, defaults.PeerMinPackets, fallback.PeerMinPackets),
	}
	return resolved, failures
}
