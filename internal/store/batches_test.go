package store

import (
	"encoding/base64"
	"github.com/dockpulse/dockpulse/internal/domain"
	"path/filepath"
	"testing"
	"time"
)

func TestBatchPersistsAcrossDatabaseReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "batch.db")
	key := base64.StdEncoding.EncodeToString(make([]byte, 32))
	s, err := Open(path, key)
	if err != nil {
		t.Fatal(err)
	}
	b := domain.Batch{ID: "batch-persist", RequestID: "request-persist", Status: "running", CreatedAt: time.Now(), Entries: []domain.BatchEntry{{ContainerID: "a:one", Status: "running", JobID: "known-job"}, {ContainerID: "a:two", Status: "pending"}}}
	if err := s.CreateBatch(t.Context(), b); err != nil {
		t.Fatal(err)
	}
	if err := s.StopBatch(t.Context(), b.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveBatch(t.Context(), b); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s, err = Open(path, key)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, err := s.ActiveBatch(t.Context())
	if err != nil || !got.StopRequested || len(got.Entries) != 2 || got.Entries[0].JobID != "known-job" {
		t.Fatalf("%+v %v", got, err)
	}
}
