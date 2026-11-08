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
	var d Document
	if err := json.Unmarshal(raw, &d); err != nil {
		return err
	}
	if _, exists := d["metadata"]; exists {
		var selected struct {
			Metadata json.RawMessage `json:"metadata"`
		}
		if err := json.Unmarshal(raw, &selected); err != nil {
			return err
		}
		decoder := json.NewDecoder(bytes.NewReader(selected.Metadata))
		decoder.UseNumber()
		var metadata any
		if err := decoder.Decode(&metadata); err != nil {
			return err
		}
		d["metadata"] = metadata
	}
	*s.target = d
	return nil
}
