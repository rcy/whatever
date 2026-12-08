package files

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/rcy/evoke"
)

func newTestStore(t *testing.T) *Store {
	t.Helper()
	es, err := evoke.NewEmbeddedNATSStore(t.TempDir(), evoke.NATSStoreConfig{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { es.Close() })
	s, err := New(context.Background(), es.JetStream())
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestPutGet(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	// Bigger than one 128KB chunk, to exercise chunking.
	want := bytes.Repeat([]byte("0123456789"), 50_000)
	id := uuid.New()
	size, err := s.Put(ctx, id, bytes.NewReader(want), int64(len(want)))
	if err != nil {
		t.Fatal(err)
	}
	if size != int64(len(want)) {
		t.Errorf("size %d, want %d", size, len(want))
	}
	got, mod, err := s.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("contents differ: got %d bytes", len(got))
	}
	if mod.IsZero() {
		t.Error("zero mod time")
	}
}

func TestPutTooLarge(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	id := uuid.New()
	if _, err := s.Put(ctx, id, strings.NewReader("12345"), 4); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("err %v, want ErrTooLarge", err)
	}
	if _, _, err := s.Get(ctx, id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("oversized object kept: %v", err)
	}

	// Exactly at the limit is fine.
	if _, err := s.Put(ctx, id, strings.NewReader("1234"), 4); err != nil {
		t.Fatal(err)
	}
}

func TestGetMissing(t *testing.T) {
	s := newTestStore(t)
	if _, _, err := s.Get(context.Background(), uuid.New()); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err %v, want ErrNotFound", err)
	}
}
