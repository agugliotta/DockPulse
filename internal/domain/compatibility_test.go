package domain

import "testing"

func TestAgentCompatibility(t *testing.T) {
	for _, tc := range []struct {
		protocol      int
		version, want string
	}{
		{1, "9.0.0", "compatible"}, {1, "0.1.0", "compatible"},
		{0, "0.3.10", "compatible"}, {0, "0.3.11", "compatible"},
		{0, "0.3.99", "unknown"}, {0, "dev", "unknown"},
		{2, "0.3.10", "incompatible"}, {-1, "0.3.12", "incompatible"},
	} {
		if got := AgentCompatibility(tc.protocol, tc.version); got.Status != tc.want || got.Reason == "" {
			t.Fatalf("%+v: %+v", tc, got)
		}
	}
}
