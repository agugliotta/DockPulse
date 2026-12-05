package control

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
)

type releaseInfo struct {
	Tag       string    `json:"tag"`
	Version   string    `json:"version"`
	CheckedAt time.Time `json:"checked_at"`
	Error     string    `json:"error,omitempty"`
}

var stableReleaseTag = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)

func (s *Server) latestRelease(ctx context.Context, component string) releaseInfo {
	s.releaseMu.Lock()
	defer s.releaseMu.Unlock()
	if time.Now().Before(s.releaseExpires) {
		return s.release[component]
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	releases, err := s.fetchLatestReleases(ctx)
	info := releaseInfo{CheckedAt: time.Now().UTC()}
	ttl := 5 * time.Minute
	if err != nil {
		info.Error = "Could not check the latest release. Try again shortly."
		ttl = 30 * time.Second
	}
	s.release = map[string]releaseInfo{}
	for _, c := range []string{"control", "agent"} {
		entry := info
		entry.Tag = releases[c]
		entry.Version = strings.TrimPrefix(entry.Tag, c+"-v")
		if entry.Tag == "" && entry.Error == "" {
			entry.Error = "No stable release found for this component."
		}
		s.release[c] = entry
	}
	s.releaseExpires = time.Now().Add(ttl)
	return s.release[component]
}

// Scan every page: publishing another component must not hide this component's release.
func (s *Server) fetchLatestReleases(ctx context.Context) (map[string]string, error) {
	result := map[string]string{}
	for page := 1; ; page++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("https://api.github.com/repos/agugliotta/DockPulse/releases?per_page=100&page=%d", page), nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", "application/vnd.github+json")
		req.Header.Set("User-Agent", "DockPulse-Control")
		res, err := s.client.Do(req)
		if err != nil {
			return nil, err
		}
		var releases []struct {
			Tag        string `json:"tag_name"`
			Draft      bool   `json:"draft"`
			Prerelease bool   `json:"prerelease"`
		}
		if res.StatusCode != http.StatusOK {
			res.Body.Close()
			return nil, fmt.Errorf("release lookup: HTTP %d", res.StatusCode)
		}
		err = json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(&releases)
		res.Body.Close()
		if err != nil {
			return nil, err
		}
		for _, release := range releases {
			if release.Draft || release.Prerelease {
				continue
			}
			for _, component := range []string{"control", "agent"} {
				prefix := component + "-v"
				if !strings.HasPrefix(release.Tag, prefix) {
					continue
				}
				v := strings.TrimPrefix(release.Tag, prefix)
				if !stableReleaseTag.MatchString(v) {
					continue
				}
				if result[component] == "" || newerVersion(v, strings.TrimPrefix(result[component], prefix)) {
					result[component] = release.Tag
				}
			}
		}
		if len(releases) < 100 {
			return result, nil
		}
	}
}

func newerVersion(a, b string) bool {
	aa, bb := strings.Split(a, "."), strings.Split(b, ".")
	for i := range aa {
		// Decimal strings avoid overflow for externally supplied tags.
		x, y := strings.TrimLeft(aa[i], "0"), strings.TrimLeft(bb[i], "0")
		if len(x) != len(y) {
			return len(x) > len(y)
		}
		if x != y {
			return x > y
		}
	}
	return false
}
