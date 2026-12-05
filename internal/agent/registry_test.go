package agent

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestDigestAcceptsMultiPlatformManifests(t *testing.T) {
	for _, mediaType := range []string{
		"application/vnd.oci.image.index.v1+json",
		"application/vnd.docker.distribution.manifest.list.v2+json",
	} {
		t.Run(mediaType, func(t *testing.T) {
			manifestRequests := 0
			r := &RegistryClient{Client: &http.Client{Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
				res := &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(""))}
				if req.URL.Host == "auth.example.com" {
					res.Body = io.NopCloser(strings.NewReader(`{"token":"test-token"}`))
					return res, nil
				}
				manifestRequests++
				if req.Method != http.MethodHead || req.URL.Path != "/v2/linuxserver/bazarr/manifests/latest" {
					t.Fatalf("unexpected manifest request: %s %s", req.Method, req.URL)
				}
				if !strings.Contains(req.Header.Get("Accept"), mediaType) {
					res.StatusCode = http.StatusNotFound
					return res, nil
				}
				if req.Header.Get("Authorization") != "Bearer test-token" {
					res.StatusCode = http.StatusUnauthorized
					res.Header.Set("WWW-Authenticate", `Bearer realm="https://auth.example.com/token",service="registry.example.com",scope="repository:linuxserver/bazarr:pull"`)
					return res, nil
				}
				res.Header.Set("Docker-Content-Digest", "sha256:index")
				return res, nil
			})}}
			digest, err := r.Digest(t.Context(), "registry.example.com/linuxserver/bazarr:latest")
			if err != nil || digest != "sha256:index" || manifestRequests != 2 {
				t.Fatalf("digest=%q err=%v manifest requests=%d", digest, err, manifestRequests)
			}
		})
	}
}
