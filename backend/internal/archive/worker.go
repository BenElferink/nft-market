package archive

import (
	"bytes"
	"context"
	"errors"
)

type Worker struct {
	Repository Repository
	Objects    Objects
	Policy     Policy
}

// RunOnce processes one bounded, durably grouped delivery. A failed or interrupted
// upload is retried with the same deterministic object and conditional creation.
func (w Worker) RunOnce(ctx context.Context) (bool, error) {
	if w.Repository == nil || w.Objects == nil {
		return false, errors.New("archive worker dependencies required")
	}
	if err := w.Policy.Validate(); err != nil {
		return false, err
	}
	ctx, cancel := context.WithTimeout(ctx, OperationTimeout)
	defer cancel()
	b, err := w.Repository.Claim(ctx)
	if err != nil || b == nil {
		return false, err
	}
	err = w.deliver(ctx, *b)
	if err != nil {
		// Persist a fixed safe code, never a credential-bearing object/provider error.
		failCtx, failCancel := context.WithTimeout(context.WithoutCancel(ctx), 2e9)
		defer failCancel()
		if failErr := w.Repository.Fail(failCtx, *b, "verification-or-delivery-failed"); failErr != nil {
			return true, errors.Join(err, failErr)
		}
	}
	return true, err
}
func (w Worker) deliver(ctx context.Context, b Batch) error {
	raw, m, err := BuildPack(w.Policy, b.Records)
	if err != nil {
		return err
	}
	obj, err := w.Objects.Create(ctx, m.Bucket, m.Object, raw)
	if err != nil {
		return err
	}
	if obj.Size != int64(len(raw)) || !validGeneration(obj.Generation) {
		return ErrConflict
	}
	m.Generation = obj.Generation
	// Verify the exact immutable generation in bounded record-sized reads. This
	// detects a partial upload, an existing different object, or a lost response.
	for _, entry := range m.Entries {
		got, part, e := w.Objects.Range(ctx, m.Bucket, m.Object, m.Generation, entry.Offset, entry.Length)
		if e != nil {
			return e
		}
		if got != obj || uint64(len(part)) != entry.Length || !bytes.Equal(part, raw[entry.Offset:entry.Offset+entry.Length]) {
			return ErrConflict
		}
	}
	manifest, err := EncodeManifest(m)
	if err != nil {
		return err
	}
	digest := Digest(manifest)
	if _, err = ParseManifest(w.Policy, manifest, digest); err != nil {
		return err
	}
	name := w.Policy.Prefix + "manifests/" + digest + ".json"
	manifestObj, err := w.Objects.Create(ctx, m.Bucket, name, manifest)
	if err != nil {
		return err
	}
	if manifestObj.Size != int64(len(manifest)) || !validGeneration(manifestObj.Generation) {
		return ErrConflict
	}
	got, body, err := w.Objects.Range(ctx, m.Bucket, name, manifestObj.Generation, 0, uint64(len(manifest)))
	if err != nil {
		return err
	}
	if got != manifestObj || !bytes.Equal(body, manifest) {
		return ErrConflict
	}
	return w.Repository.Complete(ctx, b, m, manifest, name, manifestObj)
}
