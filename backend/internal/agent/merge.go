package agent

import (
	"bytes"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"slices"
)

// The decoder's own errors quote the file, so these replace them.
var errNotObject = errors.New("the file is not a JSON object: malformed JSON, a duplicate key or another type")

// member is one name and value of a JSON object, both as raw JSON.
type member struct{ name, value jsontext.Value }

// mergePatch sets each managed key in a JSON object and keeps every other value's text and place.
// It also returns the keys whose existing value changed.
func mergePatch(existing []byte, patch []patchEntry) (merged []byte, overridden []string, err error) {
	object := jsontext.Value(existing)
	for _, entry := range patch {
		var old jsontext.Value
		object, old, err = setValue(object, slices.Collect(entry.Pointer.Tokens()), entry.Value)
		if err != nil {
			return nil, nil, fmt.Errorf("setting %s: %w", entry.Key, err)
		}
		if old != nil && !sameValue(old, entry.Value) {
			overridden = append(overridden, entry.Key)
		}
	}
	if err := object.Indent(jsontext.WithIndent("  ")); err != nil {
		return nil, nil, errNotObject
	}
	return append(object, '\n'), overridden, nil
}

// setValue sets the value at path and creates missing objects on the way. It returns the new
// object and the value that was there before, or nil.
func setValue(object jsontext.Value, path []string, value jsontext.Value) (merged, old jsontext.Value, err error) {
	if len(path) == 0 {
		return nil, nil, errors.New("the pointer is empty")
	}
	members, err := decodeMembers(object)
	if err != nil {
		return nil, nil, err
	}
	i := slices.IndexFunc(members, func(m member) bool {
		name, err := jsontext.AppendUnquote(nil, m.name)
		return err == nil && string(name) == path[0]
	})
	if i >= 0 {
		old = members[i].value
	}
	if len(path) > 1 {
		child := old
		if child == nil {
			child = jsontext.Value("{}")
		}
		if child.Kind() != jsontext.KindBeginObject {
			return nil, nil, errors.New("a value on the way to it is not an object")
		}
		if value, old, err = setValue(child, path[1:], value); err != nil {
			return nil, nil, err
		}
	}
	if i >= 0 {
		members[i].value = value
	} else {
		name, err := jsontext.AppendQuote(nil, path[0])
		if err != nil {
			return nil, nil, errors.New("the pointer is not valid UTF-8")
		}
		members = append(members, member{name, value})
	}
	return encodeMembers(members), old, nil
}

func decodeMembers(object jsontext.Value) ([]member, error) {
	decoder := jsontext.NewDecoder(bytes.NewReader(object))
	if start, err := decoder.ReadToken(); err != nil || start.Kind() != jsontext.KindBeginObject {
		return nil, errNotObject
	}
	var members []member
	for decoder.PeekKind() != jsontext.KindEndObject {
		name, err := decoder.ReadValue()
		if err != nil {
			return nil, errNotObject
		}
		name = name.Clone() // The next read reuses its memory.
		value, err := decoder.ReadValue()
		if err != nil {
			return nil, errNotObject
		}
		members = append(members, member{name, value.Clone()})
	}
	return members, nil
}

func encodeMembers(members []member) jsontext.Value {
	object := jsontext.Value("{")
	for i, m := range members {
		if i > 0 {
			object = append(object, ',')
		}
		object = append(append(append(object, m.name...), ':'), m.value...)
	}
	return append(object, '}')
}

// sameValue compares the values, not their texts, so 8 is the same as 8.0.
func sameValue(a, b jsontext.Value) bool {
	a, b = a.Clone(), b.Clone()
	return a.Canonicalize() == nil && b.Canonicalize() == nil && bytes.Equal(a, b)
}
