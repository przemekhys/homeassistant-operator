/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package communityrepo

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestValidateAndResolveWithRelease(t *testing.T) {
	const ref = "v2.3.4"
	metadata := func(filename string, size int64) string {
		return fmt.Sprintf(`{"tag_name":"v2.3.4","assets":[{"id":42,"name":%q,"size":%d,"state":"uploaded"}]}`,
			filename, size)
	}
	tests := []struct {
		name        string
		manifest    string
		files       map[string]string
		metadata    string
		status      int
		category    Category
		source      Source
		wantRelease bool
		wantSource  string
		wantTarget  string
		wantError   error
		wantMessage string
		wantCalls   int32
		wantRetry   bool
	}{
		{name: "inferred bundle", wantSource: "example-card-bundle.js", wantTarget: "example-card-bundle",
			wantCalls: 1, wantRelease: true},
		{name: "explicit filename", manifest: `{"filename":"custom-card.js"}`,
			metadata: metadata("custom-card.js", 10), wantSource: "custom-card.js", wantTarget: "custom-card",
			wantCalls: 1, wantRelease: true},
		{name: "candidate priority", metadata: `{"tag_name":"v2.3.4","assets":[
   {"id":43,"name":"example-card-bundle.js","size":10,"state":"uploaded"},
   {"id":42,"name":"example-card.js","size":10,"state":"uploaded"}]}`,
			wantSource: "example-card.js", wantCalls: 1, wantRelease: true},
		{name: "archive mode preserves root lookup", source: SourceArchive, manifest: `{"filename":"example-card.js"}`,
			files: map[string]string{"example-card.js": "root"}, wantSource: "example-card.js"},
		{name: "archive mode preserves unnamed lookup", source: SourceArchive,
			files:      map[string]string{"example-card.js": "root"},
			wantSource: "example-card.js"},
		{name: "auto prefers a release over named dist content", manifest: `{"filename":"example-card.js"}`,
			files: map[string]string{"dist/example-card.js": "built"}, metadata: metadata("example-card.js", 10),
			wantSource: "example-card.js", wantCalls: 1, wantRelease: true},
		{name: "auto prefers a release over one root config", files: map[string]string{"rollup.config.js": "config"},
			wantSource: "example-card-bundle.js", wantTarget: "example-card-bundle", wantCalls: 1, wantRelease: true},
		{name: "explicit auto prefers release", source: SourceAuto, files: map[string]string{"example-card.js": "root"},
			wantSource: "example-card-bundle.js", wantTarget: "example-card-bundle", wantCalls: 1, wantRelease: true},
		{name: "auto falls back when release is absent", status: http.StatusNotFound,
			files: map[string]string{"example-card.js": "root"}, wantSource: "example-card.js", wantCalls: 1},
		{name: "auto falls back when asset is absent", metadata: metadata("other.js", 10),
			files: map[string]string{"example-card.js": "root"}, wantSource: "example-card.js", wantCalls: 1},
		{name: "auto keeps explicit archive paths", manifest: `{"filename":"nested/example-card.js"}`,
			files: map[string]string{"nested/example-card.js": "root"}, wantSource: "nested/example-card.js"},
		{name: "archive does not look up releases on failure", source: SourceArchive, wantError: ErrStructureInvalid},
		{name: "release never falls back to usable archive", source: SourceRelease, status: http.StatusNotFound,
			files: map[string]string{"example-card.js": "root"}, wantError: ErrStructureInvalid, wantCalls: 1},
		{name: "release requires a matching asset", source: SourceRelease, metadata: metadata("other.js", 10),
			files: map[string]string{"example-card.js": "root"}, wantError: ErrStructureInvalid, wantCalls: 1},
		{name: "release overrides content in root", source: SourceRelease, manifest: `{"content_in_root":true}`,
			wantSource: "example-card-bundle.js", wantTarget: "example-card-bundle", wantCalls: 1, wantRelease: true},
		{name: "auto content in root uses archive", manifest: `{"content_in_root":true}`,
			files: map[string]string{"example-card.js": "root"}, wantSource: "example-card.js"},
		{name: "release rejects unsupported categories", source: SourceRelease, category: CategoryTheme,
			wantError: ErrStructureInvalid},
		{name: "unknown source is rejected", source: "unknown", wantError: ErrStructureInvalid},
		{name: "auto does not hide API failure with usable archive", status: http.StatusServiceUnavailable,
			files: map[string]string{"example-card.js": "root"}, wantError: ErrRepositoryUnreachable, wantCalls: 1},

		{name: "auto does not hide invalid metadata with usable archive", metadata: `{invalid`,
			files: map[string]string{"example-card.js": "root"}, wantError: ErrStructureInvalid, wantCalls: 1},
		{name: "auto does not hide rate limits with usable archive", status: http.StatusTooManyRequests,
			files: map[string]string{"example-card.js": "root"}, wantError: ErrRepositoryUnreachable,
			wantCalls: 1, wantRetry: true},

		{name: "content in root", manifest: `{"content_in_root":true}`, wantError: ErrStructureInvalid},
		{name: "explicit path is not an asset basename", manifest: `{"filename":"nested/example-card.js"}`,
			wantError: ErrStructureInvalid},
		{name: "backslash is not an asset basename", manifest: `{"filename":"nested\\example-card.js"}`,
			wantError: ErrStructureInvalid},
		{name: "zip is unsupported", manifest: `{"filename":"example-card.zip"}`, wantError: ErrStructureInvalid},
		{name: "release suffix must match module URL", manifest: `{"filename":"example-card.JS"}`,
			wantError: ErrStructureInvalid},
		{name: "malformed manifest", manifest: `{invalid`, wantError: ErrStructureInvalid},
		{name: "category mismatch", manifest: `{"category":"theme"}`, wantError: ErrCategoryMismatch},
		{name: "other categories stay archive only", category: CategoryTheme,
			files:      map[string]string{"themes/example_theme.yaml": "example_theme: {}"},
			wantSource: "themes/example_theme.yaml", wantTarget: "example_theme"},
		{name: "release missing", status: http.StatusNotFound, wantError: ErrStructureInvalid, wantCalls: 1},
		{name: "asset missing", metadata: metadata("other-card.js", 10), wantError: ErrStructureInvalid, wantCalls: 1},
		{name: "wrong tag", metadata: `{"tag_name":"v9.0.0","assets":[]}`, wantError: ErrStructureInvalid, wantCalls: 1},
		{name: "oversized asset", metadata: metadata("example-card-bundle.js", maxExtractedTotalBytes+1),
			wantError: ErrStructureInvalid, wantCalls: 1},
		{name: "asset is not uploaded", metadata: `{"tag_name":"v2.3.4","assets":[
            {"id":42,"name":"example-card-bundle.js","size":10,"state":"new"}]}`,
			wantError: ErrStructureInvalid, wantCalls: 1},
		{name: "asset identity is missing", metadata: `{"tag_name":"v2.3.4","assets":[
            {"name":"example-card-bundle.js","size":10,"state":"uploaded"}]}`,
			wantError: ErrStructureInvalid, wantCalls: 1},

		{name: "oversized metadata", metadata: strings.Repeat(" ", maxReleaseMetadataBytes+1),
			wantError: ErrStructureInvalid, wantCalls: 1, wantMessage: "release metadata exceeds"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.URL.Path != "/repos/acme/example-card/releases/tags/"+ref {
					t.Errorf("unexpected release request: %s", r.URL.Path)
					http.NotFound(w, r)
					return
				}
				if tt.wantRetry {
					w.Header().Set("Retry-After", "120")
				}
				status := tt.status
				if status == 0 {
					status = http.StatusOK
				}
				w.WriteHeader(status)
				body := tt.metadata
				if body == "" {
					body = metadata("example-card-bundle.js", 10)
				}
				_, _ = w.Write([]byte(body))
			}))
			t.Cleanup(server.Close)
			original := GitHubAPIBaseURL
			GitHubAPIBaseURL = server.URL
			t.Cleanup(func() { GitHubAPIBaseURL = original })
			files := tt.files
			if files == nil {
				files = map[string]string{"release.config.js": "config", "rollup.config.js": "config"}
			}
			manifest := tt.manifest
			if manifest == "" {
				manifest = `{"name":"Example Card"}`
			}
			files["hacs.json"] = manifest
			category := tt.category
			if category == "" {
				category = CategoryPlugin
			}
			got, err := ValidateAndResolveWithRelease(context.Background(), buildExtractedRepo(files),
				category, "acme/example-card", ref, tt.source)
			if tt.wantError != nil {
				if !errors.Is(err, tt.wantError) {
					t.Fatalf("error = %v, want %v", err, tt.wantError)
				}
				if tt.wantMessage != "" && !strings.Contains(err.Error(), tt.wantMessage) {
					t.Errorf("error = %v, want message containing %q", err, tt.wantMessage)
				}
				if tt.wantRetry {
					var retry *RetryAfterError
					if !errors.As(err, &retry) || retry.Delay != 120*time.Second {
						t.Fatalf("expected a 120s retry delay, got %v", err)
					}
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				if got.SourcePath != tt.wantSource {
					t.Errorf("SourcePath = %q, want %q", got.SourcePath, tt.wantSource)
				}
				target := tt.wantTarget
				if target == "" {
					target = "example-card"
				}

				if got.ResolvedTarget != target {
					t.Errorf("ResolvedTarget = %q, want %q", got.ResolvedTarget, target)
				}
				if tt.wantRelease && (got.SourceType != "release" || got.ReleaseAssetID != 42 || got.ReleaseAssetSize != 10) {
					t.Errorf("unexpected release identity: %+v", got)
				}
				if !tt.wantRelease && (got.SourceType != "" || got.ReleaseAssetID != 0) {
					t.Errorf("archive became a release: %+v", got)
				}
			}
			if calls.Load() != tt.wantCalls {
				t.Errorf("release calls = %d, want %d", calls.Load(), tt.wantCalls)
			}
		})
	}
}

func TestReleaseLookupEscapesExactTag(t *testing.T) {
	const ref = "release/v2.3.4"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.EscapedPath() != "/repos/acme/example-card/releases/tags/release%2Fv2.3.4" {
			t.Errorf("unexpected release path: %s", r.URL.EscapedPath())
		}
		_, _ = fmt.Fprintf(w, `{"tag_name":%q,"assets":[
   {"id":42,"name":"example-card-bundle.js","size":10,"state":"uploaded"}]}`, ref)
	}))
	defer server.Close()
	original := GitHubAPIBaseURL
	GitHubAPIBaseURL = server.URL
	defer func() { GitHubAPIBaseURL = original }()
	repo := buildExtractedRepo(map[string]string{"release.config.js": "config", "rollup.config.js": "config"})
	_, err := ValidateAndResolveWithRelease(context.Background(), repo,
		CategoryPlugin, "acme/example-card", ref, SourceAuto)
	if err != nil {
		t.Fatal(err)
	}
}

func TestReleaseMetadataRejectsCrossOriginRedirect(t *testing.T) {
	var destinationCalls atomic.Int32
	destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		destinationCalls.Add(1)
		_, _ = w.Write([]byte("unexpected"))
	}))
	defer destination.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, destination.URL, http.StatusFound)
	}))
	defer server.Close()
	original := GitHubAPIBaseURL
	GitHubAPIBaseURL = server.URL
	defer func() { GitHubAPIBaseURL = original }()
	repo := buildExtractedRepo(map[string]string{"release.config.js": "config", "rollup.config.js": "config"})
	_, err := ValidateAndResolveWithRelease(context.Background(), repo,
		CategoryPlugin, "acme/example-card", "v2.3.4", SourceAuto)
	if !errors.Is(err, ErrRepositoryUnreachable) {
		t.Fatalf("expected redirect rejection, got %v", err)
	}
	if destinationCalls.Load() != 0 {
		t.Fatal("followed a cross-origin metadata redirect")
	}
}

func TestReleaseRetryDelay(t *testing.T) {
	now := time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name    string
		headers http.Header
		want    time.Duration
	}{
		{"seconds", http.Header{"Retry-After": []string{"120"}}, 120 * time.Second},
		{"date", http.Header{"Retry-After": []string{now.Add(time.Minute).Format(http.TimeFormat)}}, time.Minute},
		{"rate reset", http.Header{"X-Ratelimit-Remaining": []string{"0"},
			"X-Ratelimit-Reset": []string{strconv.FormatInt(now.Add(time.Hour).Unix(), 10)}}, time.Hour},
		{"later reset takes precedence", http.Header{"Retry-After": []string{"60"},
			"X-Ratelimit-Remaining": []string{"0"},
			"X-Ratelimit-Reset":     []string{strconv.FormatInt(now.Add(time.Hour).Unix(), 10)}}, time.Hour},
		{"large retry delay is bounded", http.Header{"Retry-After": []string{"9223372036854775807"}}, 24 * time.Hour},
		{"missing", http.Header{}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := releaseRetryDelay(tt.headers, now); got != tt.want {
				t.Errorf("delay = %v, want %v", got, tt.want)
			}
		})
	}
}
