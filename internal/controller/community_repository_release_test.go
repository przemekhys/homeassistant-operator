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

package controller

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Plugin release materialization", func() {
	var server *httptest.Server
	BeforeEach(func() {
		if _, err := exec.LookPath("python3"); err != nil {
			Skip("python3 not available")
		}
	})
	AfterEach(func() {
		if server != nil {
			server.Close()
			server = nil
		}
	})
	configuration := func(ref string, id int) string {
		return fmt.Sprintf(`{"repositories":[{"category":"plugin","repository":"acme/example-card", "ref":%q,
   "resolvedTarget":"example-card","sourcePath":"example-card.js","sourceType":"release",
   "releaseAssetID":%d,"releaseAssetSize":10}]}`, ref, id)
	}
	runScript := func(configDir, config string) []byte {
		repositoryFile := filepath.Join(configDir, "repositories.json")
		Expect(os.WriteFile(repositoryFile, []byte(config), 0o600)).To(Succeed())
		script := strings.Replace(communityRepositorySidecarScript, "if __name__ == '__main__':", "if False:", 1)
		// Keep oversized-response fixtures small without changing the production limit.
		script += "\nMAX_DOWNLOAD_BYTES = 1024\nstate = load_state()\nsync_once(state)\n"
		cmd := exec.Command("python3", "-c", script)
		cmd.Env = append(os.Environ(), "COMMUNITY_REPOSITORIES_FILE="+repositoryFile,
			"HA_CONFIG_DIR="+configDir, "GITHUB_API_BASE_URL="+server.URL, "CODELOAD_BASE_URL="+server.URL)
		output, err := cmd.CombinedOutput()
		ExpectWithOffset(1, err).NotTo(HaveOccurred(), string(output))
		return output
	}
	readFile := func(name string) string {
		data, err := os.ReadFile(name)
		ExpectWithOffset(1, err).NotTo(HaveOccurred())
		return string(data)
	}

	It("installs a release, skips unchanged entries, and removes only its owned file", func() {
		var calls atomic.Int32
		server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer GinkgoRecover()
			Expect(r.URL.Path).To(Equal("/repos/acme/example-card/releases/assets/42"))
			Expect(r.Header.Get("Accept")).To(Equal("application/octet-stream"))
			calls.Add(1)
			_, _ = w.Write([]byte("old bundle"))
		}))
		configDir := GinkgoT().TempDir()
		dest := filepath.Join(configDir, "www", "community", "example-card.js")
		config := configuration("v1", 42)
		runScript(configDir, config)
		Expect(readFile(dest)).To(Equal("old bundle"))
		runScript(configDir, config)
		Expect(calls.Load()).To(Equal(int32(1)))
		foreign := filepath.Join(configDir, "www", "community", "foreign.js")
		Expect(os.WriteFile(foreign, []byte("user file"), 0o644)).To(Succeed())
		runScript(configDir, `{"repositories":[]}`)
		Expect(dest).NotTo(BeAnExistingFile())
		Expect(readFile(foreign)).To(Equal("user file"))
	})

	DescribeTable("preserves the previous bundle and retries a failed release update",
		func(failure, wantMessage string) {
			var fail atomic.Bool
			var redirectCalls atomic.Int32
			redirectURL := ""
			if failure == "redirect" {
				destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					redirectCalls.Add(1)
					_, _ = w.Write([]byte("new bundle"))
				}))
				DeferCleanup(destination.Close)
				redirectURL = destination.URL
			}
			server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				defer GinkgoRecover()
				if strings.HasSuffix(r.URL.Path, "/42") {
					_, _ = w.Write([]byte("old bundle"))
					return
				}
				Expect(r.URL.Path).To(Equal("/repos/acme/example-card/releases/assets/43"))
				if fail.Load() {
					switch failure {
					case "http":
						http.Error(w, "temporary failure", http.StatusServiceUnavailable)
					case "length":
						w.Header().Set("Content-Length", "11")
						_, _ = w.Write([]byte("new bundle"))
					case "short":
						w.(http.Flusher).Flush()
						_, _ = w.Write([]byte("short"))
					case "oversized":
						w.(http.Flusher).Flush()
						_, _ = w.Write([]byte(strings.Repeat("x", 1025)))
					case "redirect":
						http.Redirect(w, r, redirectURL, http.StatusFound)
					}
					return
				}
				_, _ = w.Write([]byte("new bundle"))
			}))
			configDir := GinkgoT().TempDir()
			dest := filepath.Join(configDir, "www", "community", "example-card.js")
			statePath := filepath.Join(configDir, ".community_repositories_sidecar_state.json")
			runScript(configDir, configuration("v1", 42))
			previousState := readFile(statePath)
			fail.Store(true)
			output := runScript(configDir, configuration("v2", 43))
			Expect(string(output)).To(ContainSubstring("failed to materialize"))
			if wantMessage != "" {
				Expect(string(output)).To(ContainSubstring(wantMessage))
			}
			if failure == "redirect" {
				Expect(redirectCalls.Load()).To(BeZero())
			}
			Expect(readFile(dest)).To(Equal("old bundle"))
			Expect(readFile(statePath)).To(Equal(previousState))
			staged, err := filepath.Glob(filepath.Join(filepath.Dir(dest), ".community-*"))
			Expect(err).NotTo(HaveOccurred())
			Expect(staged).To(BeEmpty())
			fail.Store(false)
			runScript(configDir, configuration("v2", 43))
			Expect(readFile(dest)).To(Equal("new bundle"))
			Expect(readFile(statePath)).NotTo(Equal(previousState))
		},
		Entry("HTTP failure", "http", ""),
		Entry("incorrect declared size", "length", "release asset size does not match metadata"),
		Entry("incomplete download", "short", "release asset size does not match metadata"),
		Entry("oversized stream", "oversized", "download exceeds 1024 byte limit"),
		Entry("redirect outside GitHub download hosts", "redirect", "unexpected release download URL"),
	)

	It("defers cleanup until a renamed release replacement succeeds", func() {
		archive := buildFixtureTarball("example-card-v1", map[string]string{
			"example-card.js": "old bundle", "retired-card.js": "retired bundle",
		})
		var fail atomic.Bool
		var releaseCalls, siblingCalls atomic.Int32
		fail.Store(true)
		server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/acme/example-card/tar.gz/v1":
				_, _ = w.Write(archive)
			case "/repos/acme/example-card/releases/assets/42":
				releaseCalls.Add(1)
				if fail.Load() {
					http.Error(w, "temporary failure", http.StatusServiceUnavailable)
					return
				}
				_, _ = w.Write([]byte("new bundle"))
			case "/repos/acme/other-card/releases/assets/43":
				siblingCalls.Add(1)
				_, _ = w.Write([]byte("new bundle"))
			default:
				http.NotFound(w, r)
			}
		}))
		configDir := GinkgoT().TempDir()
		dir := filepath.Join(configDir, "www", "community")
		statePath := filepath.Join(configDir, ".community_repositories_sidecar_state.json")
		runScript(configDir, `{"repositories":[
            {"category":"plugin","repository":"acme/example-card","ref":"v1",
             "resolvedTarget":"example-card","sourcePath":"example-card.js"},
            {"category":"plugin","repository":"acme/example-card","ref":"v1",
             "resolvedTarget":"retired-card","sourcePath":"retired-card.js"}]}`)
		wanted := `{"repositories":[
            {"category":"plugin","repository":"acme/example-card","ref":"v1",
             "resolvedTarget":"example-card-bundle","sourcePath":"example-card-bundle.js",
             "sourceType":"release","releaseAssetID":42,"releaseAssetSize":10},
            {"category":"plugin","repository":"acme/other-card","ref":"v1",
             "resolvedTarget":"other-card","sourcePath":"other-card.js",
             "sourceType":"release","releaseAssetID":43,"releaseAssetSize":10}]}`
		for range 2 {
			output := runScript(configDir, wanted)
			Expect(string(output)).To(ContainSubstring("failed to materialize"))
			Expect(readFile(filepath.Join(dir, "example-card.js"))).To(Equal("old bundle"))
			Expect(readFile(filepath.Join(dir, "retired-card.js"))).To(Equal("retired bundle"))
			Expect(filepath.Join(dir, "example-card-bundle.js")).NotTo(BeAnExistingFile())
			Expect(readFile(filepath.Join(dir, "other-card.js"))).To(Equal("new bundle"))
		}
		Expect(releaseCalls.Load()).To(Equal(int32(2)))
		Expect(siblingCalls.Load()).To(Equal(int32(1)))
		fail.Store(false)
		runScript(configDir, wanted)
		Expect(readFile(filepath.Join(dir, "example-card-bundle.js"))).To(Equal("new bundle"))
		Expect(filepath.Join(dir, "example-card.js")).NotTo(BeAnExistingFile())
		Expect(filepath.Join(dir, "retired-card.js")).NotTo(BeAnExistingFile())
		previousState := readFile(statePath)
		runScript(configDir, wanted)
		Expect(readFile(statePath)).To(Equal(previousState))
		Expect(releaseCalls.Load()).To(Equal(int32(3)))
		Expect(siblingCalls.Load()).To(Equal(int32(1)))
	})

	It("keeps previously installed archive entries readable without new source fields", func() {
		var calls atomic.Int32
		server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			calls.Add(1)
			http.Error(w, "unexpected download", http.StatusInternalServerError)
		}))
		configDir := GinkgoT().TempDir()
		dest := filepath.Join(configDir, "www", "community", "example-card.js")
		Expect(os.MkdirAll(filepath.Dir(dest), 0o755)).To(Succeed())
		Expect(os.WriteFile(dest, []byte("old bundle"), 0o644)).To(Succeed())
		state := fmt.Sprintf(`{"plugin|example-card":{"ref":"v1","dest":%q}}`, dest)
		statePath := filepath.Join(configDir, ".community_repositories_sidecar_state.json")
		Expect(os.WriteFile(statePath, []byte(state), 0o600)).To(Succeed())
		runScript(configDir, `{"repositories":[{"category":"plugin","repository":"acme/example-card","ref":"v1",
   "resolvedTarget":"example-card","sourcePath":"example-card.js"}]}`)
		Expect(readFile(dest)).To(Equal("old bundle"))
		Expect(readFile(statePath)).To(Equal(state))
		Expect(calls.Load()).To(BeZero())
	})

	It("switches between archive and release content at the same ref", func() {
		archive := buildFixtureTarball("example-card-v1", map[string]string{"example-card.js": "archive"})
		var calls atomic.Int32
		server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			switch r.URL.Path {
			case "/acme/example-card/tar.gz/v1":
				_, _ = w.Write(archive)
			case "/repos/acme/example-card/releases/assets/42":
				_, _ = w.Write([]byte("new bundle"))
			default:
				http.NotFound(w, r)
			}
		}))
		configDir := GinkgoT().TempDir()
		dest := filepath.Join(configDir, "www", "community", "example-card.js")
		archiveConfig := `{"repositories":[{"category":"plugin","repository":"acme/example-card","ref":"v1",
            "resolvedTarget":"example-card","sourcePath":"example-card.js"}]}`
		runScript(configDir, configuration("v1", 42))
		Expect(readFile(dest)).To(Equal("new bundle"))
		runScript(configDir, archiveConfig)
		Expect(readFile(dest)).To(Equal("archive"))
		runScript(configDir, archiveConfig)
		Expect(calls.Load()).To(Equal(int32(2)))
		runScript(configDir, configuration("v1", 42))
		Expect(readFile(dest)).To(Equal("new bundle"))
		runScript(configDir, configuration("v1", 42))
		Expect(calls.Load()).To(Equal(int32(3)))
	})

	It("reinstalls when the selected asset changes at the same ref", func() {
		server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/42") {
				_, _ = w.Write([]byte("old bundle"))
			} else {
				_, _ = w.Write([]byte("new bundle"))
			}
		}))
		configDir := GinkgoT().TempDir()
		dest := filepath.Join(configDir, "www", "community", "example-card.js")
		runScript(configDir, configuration("v1", 42))
		runScript(configDir, configuration("v1", 43))
		Expect(readFile(dest)).To(Equal("new bundle"))
	})
})
