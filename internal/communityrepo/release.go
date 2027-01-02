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
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/przemekhys/homeassistant-operator/internal/telemetry"
)

// GitHubAPIBaseURL can be overridden by tests serving release metadata locally.
var GitHubAPIBaseURL = "https://api.github.com"

// Release metadata redirects may rename a repository but must remain on the API origin.
var releaseHTTPClient = &http.Client{
	Timeout: 60 * time.Second,
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 || req.URL.User != nil || req.URL.Scheme != via[0].URL.Scheme ||
			req.URL.Host != via[0].URL.Host {
			return errors.New("unexpected GitHub release metadata redirect")
		}
		return nil
	},
}

const maxReleaseMetadataBytes = 2 * 1024 * 1024

// RetryAfterError carries a server-requested delay for a retryable repository failure.
type RetryAfterError struct {
	Err   error
	Delay time.Duration
}

func (e *RetryAfterError) Error() string { return e.Err.Error() }
func (e *RetryAfterError) Unwrap() error { return e.Err }

type releaseAsset struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Size  int64  `json:"size"`
	State string `json:"state"`
}

type githubRelease struct {
	TagName string         `json:"tag_name"`
	Assets  []releaseAsset `json:"assets"`
}

// Source selects archive content, a release asset, or automatic release-first discovery.
type Source string

const (
	SourceAuto    Source = "auto"
	SourceArchive Source = "archive"
	SourceRelease Source = "release"
)

// ValidateAndResolveWithRelease selects content at the configured ref without
// letting a release asset bypass manifest or category validation.
func ValidateAndResolveWithRelease(
	ctx context.Context, repo *ExtractedRepo, category Category, repository, ref string, source Source,
) (Resolved, error) {
	if source == "" {
		source = SourceAuto
	}
	if source != SourceAuto && source != SourceArchive && source != SourceRelease {
		return Resolved{}, fmt.Errorf("%w: unsupported source %q", ErrStructureInvalid, source)
	}
	manifest, err := readHACSManifest(repo)
	if err != nil {
		return Resolved{}, err
	}
	if manifest != nil && manifest.Category != "" && Category(manifest.Category) != category {
		return Resolved{}, fmt.Errorf("%w: repository declares %q, requested %q",
			ErrCategoryMismatch, manifest.Category, category)
	}
	if source == SourceRelease && category != CategoryPlugin {
		return Resolved{}, fmt.Errorf("%w: release source is supported only for plugins", ErrStructureInvalid)
	}
	if source == SourceArchive || category != CategoryPlugin ||
		(source == SourceAuto && manifest != nil && manifest.ContentInRoot) {
		return ValidateAndResolve(repo, category)
	}
	resolved, err := resolvePluginRelease(ctx, manifest, repository, ref)
	if errors.Is(err, ErrNotExist) {
		if source == SourceAuto {
			resolved, archiveErr := ValidateAndResolve(repo, category)
			if archiveErr != nil {
				return Resolved{}, fmt.Errorf("%w; release lookup: %v", archiveErr, err)
			}
			return resolved, nil
		}
		return Resolved{}, fmt.Errorf("%w: %v", ErrStructureInvalid, err)
	}
	return resolved, err
}

func resolvePluginRelease(
	ctx context.Context, manifest *hacsManifest, repository, ref string,
) (Resolved, error) {
	parts := strings.Split(repository, "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" || parts[0] == "." || parts[0] == ".." ||
		parts[1] == "." || parts[1] == ".." || ref == "" {
		return Resolved{}, fmt.Errorf("%w: invalid repository or ref for release lookup", ErrStructureInvalid)
	}
	candidates := pluginReleaseFilenames(parts[1], manifest)
	if len(candidates) == 0 {
		return Resolved{}, fmt.Errorf("%w: manifest filename is not a JavaScript asset basename", ErrNotExist)
	}
	release, err := fetchRelease(ctx, parts, ref)
	if err != nil {
		if errors.Is(err, ErrNotExist) {
			return Resolved{}, fmt.Errorf("%w: no published GitHub release for tag %q", ErrNotExist, ref)
		}
		return Resolved{}, err
	}
	for _, filename := range candidates {
		for _, asset := range release.Assets {
			if asset.Name != filename {
				continue
			}
			if asset.ID > 0 && asset.State == "new" {
				return Resolved{}, fmt.Errorf("%w: release asset %q is still uploading", ErrRepositoryUnreachable, filename)
			}
			if asset.ID <= 0 || asset.State != "uploaded" || asset.Size <= 0 || asset.Size > maxExtractedTotalBytes {
				return Resolved{}, fmt.Errorf("%w: release asset %q is unavailable or exceeds the %d byte limit",
					ErrStructureInvalid, filename, maxExtractedTotalBytes)
			}
			return Resolved{
				SourcePath:       filename,
				ResolvedTarget:   strings.TrimSuffix(filename, path.Ext(filename)),
				SourceType:       "release",
				ReleaseAssetID:   asset.ID,
				ReleaseAssetSize: asset.Size,
			}, nil
		}
	}
	return Resolved{}, fmt.Errorf("%w: no matching JavaScript asset on release %q", ErrNotExist, ref)
}

func pluginReleaseFilenames(repositoryName string, manifest *hacsManifest) []string {
	if manifest != nil && manifest.Filename != "" {
		filename := manifest.Filename
		if path.Base(filename) != filename || strings.Contains(filename, `\`) ||
			path.Ext(filename) != ".js" {
			return nil
		}
		return []string{filename}
	}
	// Keep HACS's candidate order, rather than choosing the first JavaScript asset.
	return []string{
		strings.ReplaceAll(repositoryName, "lovelace-", "") + ".js",
		repositoryName + ".js",
		repositoryName + ".umd.js",
		repositoryName + "-bundle.js",
	}
}

func fetchRelease(ctx context.Context, repository []string, ref string) (out *githubRelease, err error) {
	ctx, span := telemetry.StartOperation(ctx, "repository.release")
	defer func() { telemetry.EndOperation(span, false, err) }()
	endpoint := fmt.Sprintf("%s/repos/%s/%s/releases/tags/%s", GitHubAPIBaseURL,
		url.PathEscape(repository[0]), url.PathEscape(repository[1]), url.PathEscape(ref))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: build release request: %v", ErrRepositoryUnreachable, err)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := releaseHTTPClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: fetch release %q: %v", ErrRepositoryUnreachable, ref, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusNotFound {
		return nil, ErrNotExist
	}
	if resp.StatusCode != http.StatusOK {
		err := fmt.Errorf("%w: GitHub release lookup for %q returned HTTP %d",
			ErrRepositoryUnreachable, ref, resp.StatusCode)
		if delay := releaseRetryDelay(resp.Header, time.Now()); delay > 0 {
			return nil, &RetryAfterError{Err: err, Delay: delay}
		}
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxReleaseMetadataBytes+1))
	if err != nil {
		return nil, fmt.Errorf("%w: read release metadata: %v", ErrRepositoryUnreachable, err)
	}
	if len(data) > maxReleaseMetadataBytes {
		return nil, fmt.Errorf("%w: release metadata exceeds %d bytes", ErrStructureInvalid, maxReleaseMetadataBytes)
	}
	var release githubRelease
	if err := json.Unmarshal(data, &release); err != nil {
		return nil, fmt.Errorf("%w: invalid release metadata: %v", ErrStructureInvalid, err)
	}
	if release.TagName != ref {
		return nil, fmt.Errorf("%w: release tag %q does not match requested ref %q",
			ErrStructureInvalid, release.TagName, ref)
	}
	return &release, nil
}

func releaseRetryDelay(headers http.Header, now time.Time) time.Duration {
	var delay time.Duration
	if seconds, err := strconv.ParseInt(headers.Get("Retry-After"), 10, 64); err == nil && seconds > 0 {
		// Bound the integer before converting to a duration to avoid overflow.
		if seconds > 24*60*60 {
			seconds = 24 * 60 * 60
		}
		delay = time.Duration(seconds) * time.Second
	} else if date, err := http.ParseTime(headers.Get("Retry-After")); err == nil {
		delay = date.Sub(now)
	}
	if headers.Get("X-RateLimit-Remaining") == "0" {
		if reset, err := strconv.ParseInt(headers.Get("X-RateLimit-Reset"), 10, 64); err == nil {
			if untilReset := time.Unix(reset, 0).Sub(now); untilReset > delay {
				delay = untilReset
			}
		}
	}
	return delay
}
