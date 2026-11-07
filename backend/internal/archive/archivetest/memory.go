// Package archivetest provides an immutable version ID fixture, never a cloud
// client. It is shared by archive, SQL and consumer integration regressions.
package archivetest

import (
	"context"
	"errors"
	"strconv"
	"sync"

	"github.com/benelferink/nft-market/backend/internal/archive"
	"github.com/benelferink/nft-market/backend/internal/evidence"
)

type data struct {
	object archive.Object
	body   []byte
}
type Memory struct {
	mu              sync.Mutex
	objects         map[string]data
	next            int64
	Creates, Ranges int
	FailCreate      bool
	PartialRead     bool
	WrongVersionID  bool
	BeforeRange     func()
}

func (m *Memory) Create(ctx context.Context, bucket, name string, body []byte) (archive.Object, error) {
	if err := ctx.Err(); err != nil {
		return archive.Object{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.Creates++
	if m.FailCreate {
		return archive.Object{}, errors.New("fixture interrupted upload")
	}
	if m.objects == nil {
		m.objects = map[string]data{}
	}
	key := bucket + "/" + name
	if old, ok := m.objects[key]; ok {
		return old.object, nil
	}
	m.next++
	obj := archive.Object{VersionID: "opaque-S3.+/" + strconv.FormatInt(m.next, 10), Size: int64(len(body))}
	m.objects[key] = data{object: obj, body: append([]byte(nil), body...)}
	return obj, nil
}
func (m *Memory) Range(ctx context.Context, bucket, name, versionId string, offset, length uint64) (archive.Object, []byte, error) {
	if m.BeforeRange != nil {
		m.BeforeRange()
	}
	if err := ctx.Err(); err != nil {
		return archive.Object{}, nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.Ranges++
	item, ok := m.objects[bucket+"/"+name]
	if !ok || item.object.VersionID != versionId {
		return archive.Object{}, nil, evidence.ErrUnavailable
	}
	if offset > uint64(len(item.body)) || length > uint64(len(item.body))-offset {
		return item.object, nil, errors.New("fixture invalid range")
	}
	raw := append([]byte(nil), item.body[offset:offset+length]...)
	if m.PartialRead && len(raw) > 0 {
		raw = raw[:len(raw)-1]
	}
	obj := item.object
	if m.WrongVersionID {
		obj.VersionID = "999999"
	}
	return obj, raw, nil
}
func (m *Memory) Corrupt(bucket, name string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	item := m.objects[bucket+"/"+name]
	if len(item.body) > 0 {
		item.body[0] ^= 0xff
		m.objects[bucket+"/"+name] = item
	}
}
func (m *Memory) Remove(bucket, name string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.objects, bucket+"/"+name)
}
func (m *Memory) Count() int { m.mu.Lock(); defer m.mu.Unlock(); return len(m.objects) }
