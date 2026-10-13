package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/benelferink/nft-market/backend"
	"github.com/benelferink/nft-market/backend/internal/store"
	"math"
	"regexp"
	"strings"
)

var contract map[string]any

func init() {
	if err := json.Unmarshal(backend.OpenAPI, &contract); err != nil {
		panic(err)
	}
}
func object(v any) map[string]any { d, _ := v.(map[string]any); return d }
func contractRef(raw string) map[string]any {
	var value any = contract
	for _, part := range strings.Split(strings.TrimPrefix(raw, "#/"), "/") {
		value = object(value)[part]
	}
	return object(value)
}
func projectResponse(pattern string, value any) (any, error) {
	method, route, ok := strings.Cut(pattern, " ")
	if !ok {
		return value, nil
	}
	paths := object(contract["paths"])
	operation := object(object(paths[route])[strings.ToLower(method)])
	schema := object(object(object(object(object(operation["responses"])["200"])["content"])["application/json"])["schema"])
	if schema == nil {
		return value, nil
	}
	d := json.NewDecoder(bytes.NewReader(store.JSON(value)))
	d.UseNumber()
	var wire any
	if err := d.Decode(&wire); err != nil {
		return nil, err
	}
	return project(schema, wire)
}
func project(schema map[string]any, value any) (any, error) {
	if ref, ok := schema["$ref"].(string); ok {
		return project(contractRef(ref), value)
	}
	if variants, ok := schema["oneOf"].([]any); ok {
		for _, variant := range variants {
			if out, err := project(object(variant), value); err == nil {
				return out, nil
			}
		}
		return nil, errors.New("response violates union contract")
	}
	if enum, ok := schema["enum"].([]any); ok {
		found := false
		for _, v := range enum {
			if fmt.Sprint(v) == fmt.Sprint(value) {
				found = true
				break
			}
		}
		if !found {
			return nil, errors.New("response has unsupported enum value")
		}
	}
	kind, _ := schema["type"].(string)
	if variants, ok := schema["type"].([]any); ok {
		for _, v := range variants {
			copy := map[string]any{}
			for k, s := range schema {
				copy[k] = s
			}
			copy["type"] = v
			if out, err := project(copy, value); err == nil {
				return out, nil
			}
		}
		return nil, errors.New("response type mismatch")
	}
	switch kind {
	case "null":
		if value != nil {
			return nil, errors.New("response must be null")
		}
		return nil, nil
	case "string":
		if _, ok := value.(string); !ok {
			return nil, errors.New("response must contain a string")
		}
		if pattern, ok := schema["pattern"].(string); ok {
			if !regexp.MustCompile(pattern).MatchString(value.(string)) {
				return nil, errors.New("response violates its string pattern")
			}
		}
	case "boolean":
		if _, ok := value.(bool); !ok {
			return nil, errors.New("response must contain a boolean")
		}
	case "number", "integer":
		n, ok := value.(json.Number)
		if !ok {
			return nil, errors.New("response must contain a number")
		}
		f, err := n.Float64()
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) || kind == "integer" && math.Trunc(f) != f {
			return nil, errors.New("invalid response number")
		}
	case "array":
		rows, ok := value.([]any)
		if !ok {
			return nil, errors.New("response must contain an array")
		}
		out := []any{}
		for _, row := range rows {
			v, err := project(object(schema["items"]), row)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		return out, nil
	case "object":
		data, ok := value.(map[string]any)
		if !ok {
			return nil, errors.New("response must contain an object")
		}
		properties := object(schema["properties"])
		required := map[string]bool{}
		if fields, ok := schema["required"].([]any); ok {
			for _, f := range fields {
				required[fmt.Sprint(f)] = true
			}
		}
		out := map[string]any{}
		for k, shape := range properties {
			v, present := data[k]
			if !present || v == nil && !required[k] {
				if required[k] {
					return nil, fmt.Errorf("missing response field %s", k)
				}
				continue
			}
			v, err := project(object(shape), v)
			if err != nil {
				return nil, fmt.Errorf("response field %s: %w", k, err)
			}
			out[k] = v
		}
		if additional, ok := schema["additionalProperties"].(map[string]any); ok {
			for k, v := range data {
				if _, known := properties[k]; known {
					continue
				}
				v, err := project(additional, v)
				if err != nil {
					return nil, err
				}
				out[k] = v
			}
		}
		return out, nil
	}
	return value, nil
}
