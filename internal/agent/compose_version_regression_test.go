package agent

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/dockpulse/dockpulse/internal/domain"
)

func TestComposeHashMismatchVersionDiagnostic(t *testing.T) {
	// These are hashes of the same short-syntax bind mount from Compose 2.36.2 and 5.8.0.
	// The long form with create_host_path: false is a genuine config change.
	const oldHash = "f84d5e5d4c7304889f23befd95ebe057f0b9ef81a9972266dcc31ba19077e24d"
	const newHash = "68ae209810c1372324df1f000f2a88abb9b08fc34d7c9ae6b0a2f9799a1e4fe9"
	const realDrift = "f19ba064786b15a19c4c91e859158a2bdc04375de17cdcc2bcf60ce0210ee9db"
	cases := []struct {
		name                    string
		deployed, agent         string
		hash                    string
		versionErr              error
		wantLookup, wantDetails bool
		wantSuccess             bool
	}{
		{name: "known representation change", deployed: "2.36.2", agent: "5.8.0\n", hash: newHash, wantLookup: true, wantDetails: true},
		{name: "different version also rejects actual drift", deployed: "2.36.2", agent: "5.8.0", hash: realDrift, wantLookup: true, wantDetails: true},
		{name: "same version with normalized label still rejects", deployed: "v2.36.2", agent: "2.36.2+build.1", hash: realDrift, wantLookup: true},
		{name: "unknown deployed version", deployed: "unknown", agent: "5.8.0", hash: newHash},
		{name: "unrecognizable agent version", deployed: "2.36.2", agent: "unexpected output", hash: newHash, wantLookup: true},
		{name: "version lookup error preserves rejection", deployed: "2.36.2", versionErr: errors.New("Compose unavailable"), hash: newHash, wantLookup: true},
		{name: "matching hash does not look up version", deployed: "2.36.2", agent: "5.8.0", hash: oldHash, wantSuccess: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			var in inspectContainer
			in.Config.Labels = map[string]string{
				"com.docker.compose.project":             "tools",
				"com.docker.compose.service":             "redis",
				"com.docker.compose.project.working_dir": dir,
				"com.docker.compose.config-hash":         oldHash,
				"com.docker.compose.version":             tc.deployed,
			}
			raw, err := json.Marshal([]inspectContainer{in})
			if err != nil {
				t.Fatal(err)
			}
			lookup, mutated := false, false
			u := Updater{AllowedComposeRoots: []string{dir}, Docker: runFunc(func(_ context.Context, args ...string) ([]byte, error) {
				command := strings.Join(args, " ")
				switch {
				case args[0] == "inspect":
					return raw, nil
				case reflect.DeepEqual(args, []string{"compose", "version", "--short"}):
					lookup = true
					return []byte(tc.agent), tc.versionErr
				case strings.HasSuffix(command, "config --format json redis"):
					// Keep the version test separate from the sensitive-workload policy.
					return []byte(`{"services":{"redis":{"image":"redis:8-alpine"}}}`), nil
				case strings.HasSuffix(command, "config --hash redis"):
					return []byte("redis " + tc.hash), nil
				case strings.HasSuffix(command, "pull redis"), strings.HasSuffix(command, "up -d --no-deps redis"):
					mutated = true
					return nil, nil
				default:
					t.Fatalf("unexpected Docker command: %v", args)
					return nil, nil
				}
			})}
			err = u.Execute(t.Context(), domain.ActionRequest{ContainerID: "redis", Confirm: true, SensitivePolicy: map[string]bool{"redis": true}}, func(_, _ string) {})
			if lookup != tc.wantLookup || mutated != tc.wantSuccess {
				t.Fatalf("version lookup = %v, mutated = %v, err = %v", lookup, mutated, err)
			}
			if tc.wantSuccess {
				if err != nil {
					t.Fatalf("matching hash was rejected: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), "Compose configuration differs from deployed service redis") {
				t.Fatalf("expected Compose mismatch rejection, got %v", err)
			}
			const details = "deployed with Compose 2.36.2; agent uses Compose 5.8.0"
			if tc.wantDetails {
				if !strings.Contains(err.Error(), details) || !strings.Contains(err.Error(), "configuration drift cannot be ruled out") {
					t.Fatalf("expected both versions without diagnosing false positive: %v", err)
				}
			} else if strings.Contains(err.Error(), "agent uses Compose") {
				t.Fatalf("unexpected version diagnostic: %v", err)
			}
		})
	}
}
