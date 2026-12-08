// Package files stores uploaded file contents in a NATS JetStream object
// store, next to the event stream. Only metadata goes into events.
package files

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/google/uuid"
	"github.com/nats-io/nats.go/jetstream"
)

// Bucket is the JetStream object store bucket holding file contents.
const Bucket = "WHATEVER_FILES"

// ErrTooLarge is returned by Put when the content exceeds the size limit.
var ErrTooLarge = errors.New("file too large")

// ErrNotFound is returned by Get when no object exists for the id.
var ErrNotFound = errors.New("file not found")

type Store struct {
	obs jetstream.ObjectStore
}

// New opens the files bucket, creating it if needed.
func New(ctx context.Context, js jetstream.JetStream) (*Store, error) {
	obs, err := js.CreateOrUpdateObjectStore(ctx, jetstream.ObjectStoreConfig{
		Bucket:      Bucket,
		Description: "note file uploads",
		Storage:     jetstream.FileStorage,
	})
	if err != nil {
		return nil, fmt.Errorf("object store %s: %w", Bucket, err)
	}
	return &Store{obs: obs}, nil
}

// Put stores the contents of r under id and returns its size. If r holds
// more than max bytes, nothing is kept and ErrTooLarge is returned.
func (s *Store) Put(ctx context.Context, id uuid.UUID, r io.Reader, max int64) (int64, error) {
	name := id.String()
	info, err := s.obs.Put(ctx, jetstream.ObjectMeta{Name: name}, &io.LimitedReader{R: r, N: max + 1})
	if err != nil {
		return 0, err
	}
	if int64(info.Size) > max {
		_ = s.obs.Delete(ctx, name)
		return 0, ErrTooLarge
	}
	return int64(info.Size), nil
}

// Get returns the full contents of the object and its modification time.
// Contents are read into memory so callers can serve byte ranges (video
// seeking); uploads are size-limited, so this stays bounded.
func (s *Store) Get(ctx context.Context, id uuid.UUID) ([]byte, time.Time, error) {
	res, err := s.obs.Get(ctx, id.String())
	if errors.Is(err, jetstream.ErrObjectNotFound) {
		return nil, time.Time{}, ErrNotFound
	}
	if err != nil {
		return nil, time.Time{}, err
	}
	defer res.Close()
	data, err := io.ReadAll(res)
	if err != nil {
		return nil, time.Time{}, err
	}
	info, err := res.Info()
	if err != nil {
		return nil, time.Time{}, err
	}
	return data, info.ModTime, nil
}
