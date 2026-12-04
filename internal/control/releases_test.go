package control

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestLatestRelease(t *testing.T) {
	for _, tc := range []struct {
		name, body, control, agent string
		status                     int
	}{
		{"independent", `[{"tag_name":"agent-v0.3.12"},{"tag_name":"control-v0.4.0"},{"tag_name":"v99.0.0"},{"tag_name":"control-v0.3.9"}]`, "0.4.0", "0.3.12", 200},
		{"skip drafts and prereleases", `[{"tag_name":"agent-v1.0.0","draft":true},{"tag_name":"control-v1.0.0","prerelease":true},{"tag_name":"control-v1.0.0-rc1"}]`, "", "", 200},
		{"one component", `[{"tag_name":"agent-v0.3.12"}]`, "", "0.3.12", 200},
		{"rate limited", `[]`, "", "", 403},
		{"malformed", `no`, "", "", 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			s := &Server{client: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				calls++
				if r.URL.Query().Get("per_page") != "100" {
					t.Fatal(r.URL)
				}
				if d, ok := r.Context().Deadline(); !ok || time.Until(d) > 5*time.Second {
					t.Fatal("missing timeout")
				}
				return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
			})}}
			for component, want := range map[string]string{"control": tc.control, "agent": tc.agent} {
				got := s.latestRelease(t.Context(), component)
				if got.Version != want || (got.Error != "") != (want == "") || got.CheckedAt.IsZero() {
					t.Fatalf("%s: %+v", component, got)
				}
			}
			if calls != 1 {
				t.Fatal(calls)
			}
			s.releaseExpires = time.Time{}
			s.latestRelease(t.Context(), "control")
			if calls != 2 {
				t.Fatal(calls)
			}
		})
	}
}

func TestReleasePagination(t *testing.T) {
	s := &Server{client: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		body := `[{"tag_name":"agent-v0.3.12"}]`
		if r.URL.Query().Get("page") == "1" {
			body = "[" + strings.Repeat(`{"tag_name":"control-v0.4.0"},`, 99) + `{"tag_name":"control-v0.4.0"}]`
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}}
	if got := s.latestRelease(t.Context(), "agent"); got.Version != "0.3.12" {
		t.Fatal(got)
	}
}

func TestFailedLookupClearsStaleVersion(t *testing.T) {
	s := &Server{release: map[string]releaseInfo{"agent": {Version: "0.3.12"}}, client: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) { return nil, fmt.Errorf("unavailable") })}}
	if got := s.latestRelease(t.Context(), "agent"); got.Version != "" || got.Error == "" {
		t.Fatal(got)
	}
}
