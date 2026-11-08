package store

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
)

// ScanDocument keeps existing root-field decoding while preserving exact JSON
// numbers inside the reserved semantic metadata subtree. Use it for catalogue
// documents read before metadata merging as well as public projection reads.
func ScanDocument(target *Document) sql.Scanner { return &documentScanner{target: target} }

type documentScanner struct{ target *Document }

func (s *documentScanner) Scan(value any) error {
	if s.target == nil {
		return errors.New("nil document target")
	}
	if value == nil {
		*s.target = nil
		return nil
	}
	var raw []byte
	switch v := value.(type) {
	case []byte:
		raw = v
	case string:
		raw = []byte(v)
	default:
		return errors.New("invalid document encoding")
	}
	// Decode root fields as raw JSON first: a semantic number such as 1e400
	// is valid JSONB but cannot pass through an intermediate float64 decode.
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return err
	}
	var d Document
	if fields != nil {
		d = make(Document, len(fields))
	}
	for key, value := range fields {
		var decoded any
		if key == "metadata" {
			decoder := json.NewDecoder(bytes.NewReader(value))
			decoder.UseNumber()
			if err := decoder.Decode(&decoded); err != nil {
				return err
			}
		} else if err := json.Unmarshal(value, &decoded); err != nil {
			return err
		}
		d[key] = decoded
	}
	*s.target = d
	return nil
}
