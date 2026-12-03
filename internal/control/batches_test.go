package control

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/dockpulse/dockpulse/internal/domain"
	"github.com/dockpulse/dockpulse/internal/store"
)

func batchFixture(t *testing.T) (*Server, *store.Store) {
	t.Helper()
	c := domain.Container{DockerID: "one", Name: "one", Image: "nginx", RuntimeStatus: "running", ManagementKind: "docker-run", Manageable: true, UpdateAvailable: true, CurrentDigest: "old", RemoteDigest: "new"}
	c2 := c
	c2.DockerID = "two"
	c2.Name = "two"
	s, st := reviewServer(t, []domain.Container{c, c2})
	if err := st.RegisterAgent(t.Context(), domain.Agent{ID: "b", Name: "other", BaseURL: "http://other"}, []byte("abcdefghijklmnopqrstuvwxyz123456")); err != nil {
		t.Fatal(err)
	}
	c.DockerID = "three"
	c.Name = "three"
	if err := st.UpsertInventory(t.Context(), domain.Inventory{AgentID: "b", SyncedAt: time.Now(), Containers: []domain.Container{c}}); err != nil {
		t.Fatal(err)
	}
	return s, st
}
func submitBatch(t *testing.T, s *Server, request string, ids []string) (domain.Batch, int) {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"request_id": request, "container_ids": ids, "confirm": true})
	res := httptest.NewRecorder()
	s.Handler().ServeHTTP(res, httptest.NewRequest("POST", "/api/v1/batches", bytes.NewReader(body)))
	var b domain.Batch
	_ = json.Unmarshal(res.Body.Bytes(), &b)
	return b, res.Code
}
func tick(t *testing.T, s *Server) {
	t.Helper()
	if err := s.advanceBatch(t.Context()); err != nil {
		t.Fatal(err)
	}
}
func readBatch(t *testing.T, st *store.Store, id string) domain.Batch {
	t.Helper()
	b, e := st.Batch(t.Context(), id)
	if e != nil {
		t.Fatal(e)
	}
	return b
}
func successTransport(calls *[]domain.ActionRequest) http.RoundTripper {
	return roundTripFunc(func(r *http.Request) (*http.Response, error) {
		var req domain.ActionRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		*calls = append(*calls, req)
		return &http.Response{StatusCode: 202, Header: make(http.Header), Body: io.NopCloser(bytes.NewBufferString(`{"job_id":"agent-job"}`))}, nil
	})
}
func TestBatchSurvivesRunnerRestartWithoutRedispatch(t *testing.T) {
	s, st := batchFixture(t)
	calls := []domain.ActionRequest{}
	s.client = &http.Client{Transport: successTransport(&calls)}
	b, status := submitBatch(t, s, "request-first", []string{"a:one", "a:two", "b:three"})
	if status != 202 {
		t.Fatal(status)
	}
	tick(t, s)
	if len(calls) != 1 {
		t.Fatal(calls)
	}
	restarted := New(st, "bootstrap", "", s.log)
	restarted.client = s.client
	tick(t, restarted)
	if len(calls) != 1 {
		t.Fatal("restart redispatched", calls)
	}
	b = readBatch(t, st, b.ID)
	if err := st.UpdateJob(t.Context(), b.Entries[0].JobID, domain.StatusFailed, "", "pull failed"); err != nil {
		t.Fatal(err)
	}
	tick(t, restarted)
	tick(t, restarted)
	if len(calls) != 2 || calls[1].ContainerID != "two" {
		t.Fatal(calls)
	}
	b = readBatch(t, st, b.ID)
	_ = st.UpdateJob(t.Context(), b.Entries[1].JobID, domain.StatusSucceeded, "", "")
	tick(t, restarted)
	tick(t, restarted)
	b = readBatch(t, st, b.ID)
	_ = st.UpdateJob(t.Context(), b.Entries[2].JobID, domain.StatusSucceeded, "", "")
	tick(t, restarted)
	tick(t, restarted)
	b = readBatch(t, st, b.ID)
	if b.Status != "finished" || b.Entries[0].Status != "failed" || b.Entries[2].Status != "succeeded" || len(calls) != 3 {
		t.Fatalf("%+v calls=%d", b, len(calls))
	}
	j, _ := st.Job(t.Context(), b.Entries[2].JobID)
	if j.CorrelationID != b.ID {
		t.Fatal("missing batch backlink")
	}
}
func TestBatchUncertainDispatchPausesOnlyItsAgent(t *testing.T) {
	s, st := batchFixture(t)
	calls := []domain.ActionRequest{}
	s.client = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "agent" {
			return nil, context.DeadlineExceeded
		}
		return successTransport(&calls).RoundTrip(r)
	})}
	b, _ := submitBatch(t, s, "request-uncertain", []string{"a:one", "a:two", "b:three"})
	tick(t, s)
	tick(t, s)
	b = readBatch(t, st, b.ID)
	if b.Entries[0].Status != "unknown" || b.Entries[1].Status != "paused" || b.Entries[2].Status != "running" || len(calls) != 1 {
		t.Fatalf("%+v calls=%v", b, calls)
	}
}
func TestBatchStopDoesNotLoseCurrentJobOrOverwriteStop(t *testing.T) {
	s, st := batchFixture(t)
	calls := []domain.ActionRequest{}
	s.client = &http.Client{Transport: successTransport(&calls)}
	b, _ := submitBatch(t, s, "request-stop", []string{"a:one", "a:two"})
	tick(t, s)
	b = readBatch(t, st, b.ID)
	if err := st.StopBatch(t.Context(), b.ID); err != nil {
		t.Fatal(err)
	}
	tick(t, s)
	if len(calls) != 1 {
		t.Fatal(calls)
	}
	_ = st.UpdateJob(t.Context(), b.Entries[0].JobID, domain.StatusSucceeded, "", "")
	tick(t, s)
	tick(t, s)
	b = readBatch(t, st, b.ID)
	if !b.StopRequested || b.Status != "stopped" || b.Entries[1].Status != "not-started" || len(calls) != 1 {
		t.Fatalf("%+v", b)
	}
}
func TestBatchAdmissionIsIdempotentAndOnlyOneQueueRuns(t *testing.T) {
	s, _ := batchFixture(t)
	first, status := submitBatch(t, s, "request-unique", []string{"a:one"})
	if status != 202 {
		t.Fatal(status)
	}
	again, status := submitBatch(t, s, "request-unique", []string{"a:one"})
	if status != 200 || first.ID != again.ID {
		t.Fatal(status, again)
	}
	_, status = submitBatch(t, s, "request-unique", []string{"a:two"})
	if status != 409 {
		t.Fatal(status)
	}
	_, status = submitBatch(t, s, "request-another", []string{"a:two"})
	if status != 409 {
		t.Fatal(status)
	}
}
func TestBatchInterruptedBeforeJobCreationDoesNotReplay(t *testing.T) {
	s, st := batchFixture(t)
	calls := []domain.ActionRequest{}
	s.client = &http.Client{Transport: successTransport(&calls)}
	b, _ := submitBatch(t, s, "request-crash", []string{"a:one", "a:two", "b:three"})
	b.Entries[0].Status = "dispatching"
	b.Entries[0].JobID = "not-created"
	if err := st.SaveBatch(t.Context(), b); err != nil {
		t.Fatal(err)
	}
	tick(t, s)
	tick(t, s)
	b = readBatch(t, st, b.ID)
	if b.Entries[0].Status != "unknown" || b.Entries[1].Status != "paused" || len(calls) != 1 || calls[0].ContainerID != "three" {
		t.Fatalf("%+v calls=%v", b, calls)
	}
}
func TestBatchRechecksPoliciesBeforeDispatch(t *testing.T) {
	s, st := batchFixture(t)
	calls := []domain.ActionRequest{}
	s.client = &http.Client{Transport: successTransport(&calls)}
	b, _ := submitBatch(t, s, "request-policy", []string{"a:one", "a:two"})
	_ = st.SetContainerFlag(t.Context(), "a:one", "protected", true)
	tick(t, s)
	tick(t, s)
	b = readBatch(t, st, b.ID)
	if b.Entries[0].Status != "failed" || len(calls) != 1 || calls[0].ContainerID != "two" {
		t.Fatalf("%+v calls=%v", b, calls)
	}
}

func TestBatchDoesNotOverlapAnExistingAgentMutation(t *testing.T) {
	s, st := batchFixture(t)
	calls := []domain.ActionRequest{}
	s.client = &http.Client{Transport: successTransport(&calls)}
	if err := st.CreateJob(t.Context(), domain.Job{ID: "prior", AgentID: "a", ContainerID: "a:one", TargetKey: "a:one", Action: "update", Status: domain.StatusRunning, CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	b, _ := submitBatch(t, s, "request-overlap", []string{"a:two", "b:three"})
	tick(t, s)
	tick(t, s)
	b = readBatch(t, st, b.ID)
	if b.Entries[0].Status != "paused" || len(calls) != 1 || calls[0].ContainerID != "three" {
		t.Fatalf("%+v calls=%v", b, calls)
	}
}
func TestBatchTimeoutAfterRestartPausesOnlyTheAffectedHost(t *testing.T) {
	s, st := batchFixture(t)
	calls := []domain.ActionRequest{}
	s.client = &http.Client{Transport: successTransport(&calls)}
	b, _ := submitBatch(t, s, "request-timeout", []string{"a:one", "a:two", "b:three"})
	tick(t, s)
	b = readBatch(t, st, b.ID)
	old := time.Now().Add(-26 * time.Minute)
	b.Entries[0].AttemptedAt = &old
	if err := st.SaveBatch(t.Context(), b); err != nil {
		t.Fatal(err)
	}
	tick(t, s)
	tick(t, s)
	b = readBatch(t, st, b.ID)
	if b.Entries[0].Status != "unknown" || b.Entries[1].Status != "paused" || len(calls) != 2 || calls[1].ContainerID != "three" {
		t.Fatalf("%+v calls=%v", b, calls)
	}
}

func TestBatchLostResponseUsesAlreadyRecordedTerminalResult(t *testing.T) {
	s, st := batchFixture(t)
	s.client = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		var req domain.ActionRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		if err := st.UpdateJob(t.Context(), req.ControlJobID, domain.StatusSucceeded, "", ""); err != nil {
			t.Fatal(err)
		}
		return nil, context.DeadlineExceeded
	})}
	b, _ := submitBatch(t, s, "request-fast-completion", []string{"a:one", "a:two"})
	tick(t, s)
	tick(t, s)
	tick(t, s)
	b = readBatch(t, st, b.ID)
	if b.Status != "finished" || b.Entries[0].Status != "succeeded" || b.Entries[1].Status != "succeeded" {
		t.Fatalf("%+v", b)
	}
}

func TestBatchDeduplicatesComposeReplicasOnTheServer(t *testing.T) {
	c := domain.Container{DockerID: "one", Name: "one", Image: "nginx", RuntimeStatus: "running", ManagementKind: "compose", ComposeProject: "stack", ComposeService: "web", ComposeWorkingDir: "/opt/stack", Manageable: true, UpdateAvailable: true, CurrentDigest: "old", RemoteDigest: "new"}
	replica := c
	replica.DockerID = "replica"
	replica.Name = "replica"
	s, st := reviewServer(t, []domain.Container{c, replica})
	calls := []domain.ActionRequest{}
	s.client = &http.Client{Transport: successTransport(&calls)}
	b, status := submitBatch(t, s, "request-replicas", []string{"a:one", "a:replica"})
	if status != 202 {
		t.Fatal(status)
	}
	tick(t, s)
	b = readBatch(t, st, b.ID)
	_ = st.UpdateJob(t.Context(), b.Entries[0].JobID, domain.StatusSucceeded, "", "")
	tick(t, s)
	tick(t, s)
	b = readBatch(t, st, b.ID)
	if b.Status != "finished" || b.Entries[1].Status != "excluded" || len(calls) != 1 {
		t.Fatalf("%+v calls=%v", b, calls)
	}
}
