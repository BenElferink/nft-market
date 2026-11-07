package rehearsal

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"
)

type Report struct {
	SchemaVersion int       `json:"schemaVersion"`
	Kind          string    `json:"kind"`
	VerifiedAt    time.Time `json:"verifiedAt"`

	Snapshot                 Snapshot              `json:"snapshot"`
	Checks                   []string              `json:"checks"`
	Gaps                     []string              `json:"gatesStillOpen"`
	RecoveryContinuation     *RecoveryContinuation `json:"providerRecoveryContinuation,omitempty"`
	RecoveryMutationControls []string              `json:"recoveryMutationControls,omitempty"`
}

func WriteReport(name string, r Report) error {
	b, e := json.MarshalIndent(r, "", "  ")
	if e != nil {
		return e
	}
	b = append(b, '\n')
	f, e := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return e
	}
	_, e = f.Write(b)
	if e == nil {
		e = f.Sync()
	}
	return errors.Join(e, f.Close())
}
func ReadReport(name string) (Report, error) {
	var r Report
	s, e := os.Stat(name)
	if e != nil || s.Size() > 4*1024*1024 {
		return r, errors.New("bounded private preparation report required")
	}
	b, e := os.ReadFile(name)
	if e != nil {
		return r, e
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	e = d.Decode(&r)
	if e != nil || d.Decode(new(any)) != io.EOF || r.SchemaVersion != 1 || r.Kind != "local-pg18-fixture" {
		return r, errors.New("invalid preparation report")
	}
	return r, nil
}
func ArtifactPath(dir, name string) (string, error) {
	s, e := os.Lstat(dir)
	if e != nil || !s.IsDir() || s.Mode().Perm()&0077 != 0 || s.Mode()&os.ModeSymlink != 0 {
		return "", errors.New("private output directory required")
	}
	if filepath.Base(name) != name {
		return "", errors.New("invalid artifact name")
	}
	return filepath.Join(dir, name), nil
}
