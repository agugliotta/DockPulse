package control

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/dockpulse/dockpulse/internal/domain"
)

func TestIncompatibleAgentBlocksWorkloadsButAllowsSelfUpdate(t *testing.T) {
	s, st := reviewServer(t, []domain.Container{{DockerID: "one", Name: "app", RuntimeStatus: "running", ManagementKind: "docker-run", Manageable: true}})
	if err := st.Heartbeat(t.Context(), domain.Heartbeat{AgentID: "a", Protocol: 2, SentAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	calls := 0
	s.client = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Path != "/self-update" {
			t.Fatal("unexpected dispatch", r.URL)
		}
		var req domain.SelfUpdateRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.TargetVersion != "0.3.12" {
			t.Fatalf("%+v %v", req, err)
		}
		return &http.Response{StatusCode: 202, Body: io.NopCloser(bytes.NewBufferString(`{"job_id":"agent-job"}`))}, nil
	})}
	for _, action := range []string{"dry-run", "update"} {
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, httptest.NewRequest("POST", "/api/v1/containers/a:one/"+action, bytes.NewBufferString(`{"confirm":true}`)))
		if w.Code != 409 || calls != 0 {
			t.Fatalf("%s %d %s", action, w.Code, w.Body)
		}
	}
	a, _ := st.Agent(t.Context(), "a")
	c, _ := st.Container(t.Context(), "a:one")
	pf := buildPreflight(c, a, "container")
	if pf.CanUpdate || pf.CanDryRun {
		t.Fatal(pf)
	}
	s.release = map[string]releaseInfo{"control": {Version: "0.4.0"}, "agent": {Version: "0.3.12"}}
	s.releaseExpires = time.Now().Add(time.Minute)
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, httptest.NewRequest("POST", "/api/v1/agents/a/self-update", bytes.NewBufferString(`{"confirm":true}`)))
	if w.Code != 202 || calls != 1 {
		t.Fatalf("%d %s calls=%d", w.Code, w.Body, calls)
	}
}

func TestSelfUpdateRejectsUnknownLatestBeforeCreatingJob(t *testing.T) {
	s, st := reviewServer(t, nil)
	s.release = map[string]releaseInfo{"agent": {Error: "unavailable"}}
	s.releaseExpires = time.Now().Add(time.Minute)
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, httptest.NewRequest("POST", "/api/v1/agents/a/self-update", bytes.NewBufferString(`{"confirm":true}`)))
	jobs, err := st.Jobs(t.Context(), 10)
	if w.Code != 503 || err != nil || len(jobs) != 0 {
		t.Fatalf("%d %s jobs=%v err=%v", w.Code, w.Body, jobs, err)
	}
}
