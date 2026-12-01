// Package wirejson decodes bounded JSON into API types without aliases.
package wirejson

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"strings"
)

var rawJSONType = reflect.TypeFor[json.RawMessage]()

// Decode accepts canonical DTO fields and rejects duplicate keys at any
// depth. Names in dynamic maps and opaque node configuration stay case-sensitive.
func Decode(body []byte, target any) bool {
	scanner := json.NewDecoder(bytes.NewReader(body))
	scanner.UseNumber()
	if !scanJSON(scanner, reflect.TypeOf(target), 0) {
		return false
	}
	if _, err := scanner.Token(); !errors.Is(err, io.EOF) {
		return false
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	return decoder.Decode(target) == nil
}

func scanJSON(decoder *json.Decoder, valueType reflect.Type, depth int) bool {
	if depth > 32 {
		return false
	}
	for valueType != nil && valueType.Kind() == reflect.Pointer {
		valueType = valueType.Elem()
	}
	if valueType == rawJSONType {
		valueType = nil
	}
	value, err := decoder.Token()
	if err != nil {
		return false
	}
	switch value {
	case json.Delim('{'):
		keys := make(map[string]bool)
		for decoder.More() {
			token, err := decoder.Token()
			key, ok := token.(string)
			if err != nil || !ok || keys[key] {
				return false
			}
			keys[key] = true
			child, recognized := objectField(valueType, key)
			if !recognized || !scanJSON(decoder, child, depth+1) {
				return false
			}
		}
		end, err := decoder.Token()
		return err == nil && end == json.Delim('}')
	case json.Delim('['):
		var child reflect.Type
		if valueType != nil && valueType.Kind() == reflect.Slice {
			child = valueType.Elem()
		}
		for decoder.More() {
			if !scanJSON(decoder, child, depth+1) {
				return false
			}
		}
		end, err := decoder.Token()
		return err == nil && end == json.Delim(']')
	default:
		return true
	}
}

func objectField(valueType reflect.Type, key string) (reflect.Type, bool) {
	if valueType == nil {
		return nil, true
	}
	switch valueType.Kind() {
	case reflect.Map:
		return valueType.Elem(), true
	case reflect.Struct:
		for i := 0; i < valueType.NumField(); i++ {
			field := valueType.Field(i)
			name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
			if name == key {
				return field.Type, true
			}
		}
	}
	return nil, false
}
