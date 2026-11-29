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

package e2e

import (
	"bytes"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"os/exec"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/przemekhys/homeassistant-operator/test/utils"
)

const (
	operatorNamespace = "homeassistant-operator-system"
	metricsService    = "homeassistant-operator-controller-manager-metrics-service"
)

// ensureMetricsScraper creates a dedicated ServiceAccount bound to the shipped
// metrics-reader ClusterRole. This proves the documented binding is sufficient;
// using the operator's own credentials would not test the scraper contract.
func ensureMetricsScraper() (string, error) {
	manifest := `apiVersion: v1
kind: ServiceAccount
metadata:
  name: e2e-metrics-scraper
  namespace: homeassistant-operator-system
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRoleBinding
metadata:
  name: e2e-metrics-scraper
roleRef:
  apiGroup: rbac.authorization.k8s.io
  kind: ClusterRole
  name: homeassistant-operator-metrics-reader
subjects:
  - kind: ServiceAccount
    name: e2e-metrics-scraper
    namespace: homeassistant-operator-system
`
	cmd := exec.Command("kubectl", "apply", "-f", "-")
	cmd.Stdin = strings.NewReader(manifest)
	if _, err := utils.Run(cmd); err != nil {
		return "", err
	}
	cmd = exec.Command("kubectl", "create", "token", "e2e-metrics-scraper", "-n", operatorNamespace)
	output, err := utils.Run(cmd)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(output), nil
}

// metricsScrape reads the secured endpoint through a local port-forward. It uses
// a scraper token from the documented metrics-reader binding, so a missing RBAC
// rule fails the test instead of being masked by cluster-admin credentials.
func metricsScrape(token string) (string, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	port := listener.Addr().(*net.TCPAddr).Port
	_ = listener.Close()

	var stdout, stderr bytes.Buffer
	cmd := exec.Command("kubectl", "-n", operatorNamespace, "port-forward",
		"svc/"+metricsService, fmt.Sprintf("%d:8443", port))
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return "", err
	}
	defer func() {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	}()

	client := &http.Client{
		Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}, //nolint:gosec // test-only self-signed serving cert
		Timeout:   10 * time.Second,
	}
	url := fmt.Sprintf("https://127.0.0.1:%d/metrics", port)

	deadline := time.Now().Add(25 * time.Second)
	var lastErr error
	for time.Now().Before(deadline) {
		request, err := http.NewRequest(http.MethodGet, url, nil)
		if err != nil {
			return "", err
		}
		request.Header.Set("Authorization", "Bearer "+token)
		response, err := client.Do(request)
		if err != nil {
			lastErr = err
			time.Sleep(500 * time.Millisecond)
			continue
		}
		body, readErr := io.ReadAll(response.Body)
		_ = response.Body.Close()
		if readErr != nil {
			lastErr = readErr
			time.Sleep(500 * time.Millisecond)
			continue
		}
		if response.StatusCode != http.StatusOK {
			return "", fmt.Errorf("metrics endpoint returned %d: %s", response.StatusCode, string(body))
		}
		return string(body), nil
	}
	// Stop the port-forward and wait for its output-copy goroutines before
	// reading the captured diagnostics.
	_ = cmd.Process.Kill()
	_, _ = cmd.Process.Wait()
	return "", fmt.Errorf("metrics endpoint unavailable: %v (port-forward stdout: %s, stderr: %s)",
		lastErr, stdout.String(), stderr.String())
}

func metricLines(scrape, needle string) []string {
	var matches []string
	for _, line := range strings.Split(scrape, "\n") {
		if strings.Contains(line, needle) {
			matches = append(matches, line)
		}
	}
	return matches
}

// These scenarios use a HomeAssistantConfiguration that references a missing
// HomeAssistant instance, so no real Home Assistant container is required. The
// controller still writes a real Ready=False/HANotReady condition, which is
// exactly what the metric pipeline must expose.
var _ = Describe("Conditions metrics E2E", Label("observability", "group-b"), Ordered, func() {
	var (
		namespace    string
		scraperToken string
	)

	BeforeAll(func() {
		namespace = "e2e-condition-metrics"
		By("Creating test namespace")
		cmd := exec.Command("kubectl", "create", "ns", namespace)
		_, _ = utils.Run(cmd)

		By("Creating a HomeAssistantConfiguration without a HomeAssistant")
		manifest := fmt.Sprintf(`apiVersion: ha.homeassistant.io/v1
kind: HomeAssistantConfiguration
metadata:
  name: metrics-probe
  namespace: %s
spec:
  homeAssistantRef:
    name: missing-instance
  configuration: |
    default_config:
`, namespace)
		cmd = exec.Command("kubectl", "apply", "-f", "-")
		cmd.Stdin = strings.NewReader(manifest)
		_, err := utils.Run(cmd)
		Expect(err).NotTo(HaveOccurred())

		By("creating a scraper ServiceAccount bound to metrics-reader")
		scraperToken, err = ensureMetricsScraper()
		Expect(err).NotTo(HaveOccurred())
	})

	It("publishes a Ready=False series derived from the stored condition", func() {
		By("waiting for the failure condition")
		Eventually(func(g Gomega) {
			cmd := exec.Command("kubectl", "get", "homeassistantconfiguration", "metrics-probe",
				"-n", namespace, "-o", "jsonpath={.status.conditions[?(@.type==\"Ready\")].status}")
			output, err := utils.Run(cmd)
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(output).To(Equal("False"))
		}, 2*time.Minute, reconcileInterval).Should(Succeed())

		By("scraping the secured endpoint")
		Eventually(func(g Gomega) {
			scrape, err := metricsScrape(scraperToken)
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(scrape).To(ContainSubstring("homeassistant_operator_resource_observer_synced 1"))

			lines := metricLines(scrape,
				`condition="Ready",kind="HomeAssistantConfiguration",name="metrics-probe",namespace="`+namespace+`"`)
			g.Expect(lines).To(HaveLen(3), "one-hot contract requires exactly three series")
			g.Expect(strings.Join(lines, "\n")).To(ContainSubstring(`status="false"} 1`))
			g.Expect(strings.Join(lines, "\n")).To(ContainSubstring(`status="true"} 0`))
			g.Expect(strings.Join(lines, "\n")).To(ContainSubstring(`status="unknown"} 0`))
		}, time.Minute, reconcileInterval).Should(Succeed())
	})

	It("does not expose reason or message as labels", func() {
		scrape, err := metricsScrape(scraperToken)
		Expect(err).NotTo(HaveOccurred())
		lines := metricLines(scrape, `name="metrics-probe"`)
		Expect(lines).NotTo(BeEmpty())
		for _, line := range lines {
			Expect(line).NotTo(ContainSubstring("reason="))
			Expect(line).NotTo(ContainSubstring("message="))
			Expect(line).NotTo(ContainSubstring("uid="))
		}
	})

	It("removes series after the resource is deleted and rebuilds them after re-creation", func() {
		By("deleting the configuration")
		cmd := exec.Command("kubectl", "delete", "homeassistantconfiguration", "metrics-probe", "-n", namespace)
		_, err := utils.Run(cmd)
		Expect(err).NotTo(HaveOccurred())

		Eventually(func(g Gomega) {
			scrape, err := metricsScrape(scraperToken)
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(metricLines(scrape, `name="metrics-probe"`)).To(BeEmpty())
		}, 2*time.Minute, reconcileInterval).Should(Succeed())

		By("re-creating the same identity")
		manifest := fmt.Sprintf(`apiVersion: ha.homeassistant.io/v1
kind: HomeAssistantConfiguration
metadata:
  name: metrics-probe
  namespace: %s
spec:
  homeAssistantRef:
    name: missing-instance
  configuration: |
    default_config:
`, namespace)
		cmd = exec.Command("kubectl", "apply", "-f", "-")
		cmd.Stdin = strings.NewReader(manifest)
		_, err = utils.Run(cmd)
		Expect(err).NotTo(HaveOccurred())

		Eventually(func(g Gomega) {
			scrape, err := metricsScrape(scraperToken)
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(metricLines(scrape, `name="metrics-probe"`)).NotTo(BeEmpty())
		}, 2*time.Minute, reconcileInterval).Should(Succeed())
	})

	It("rebuilds the snapshot after an operator restart", func() {
		By("deleting the operator pod so the Deployment recreates it")
		cmd := exec.Command("kubectl", "delete", "pod", "-l", "control-plane=controller-manager",
			"-n", "homeassistant-operator-system", "--wait=false")
		_, err := utils.Run(cmd)
		Expect(err).NotTo(HaveOccurred())

		Eventually(func(g Gomega) {
			cmd := exec.Command("kubectl", "get", "pods", "-l", "control-plane=controller-manager",
				"-n", "homeassistant-operator-system", "-o", "jsonpath={.items[*].status.phase}")
			output, err := utils.Run(cmd)
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(output).To(ContainSubstring("Running"))
		}, utils.ControllerPodReadyTimeout, 5*time.Second).Should(Succeed())

		Eventually(func(g Gomega) {
			scrape, err := metricsScrape(scraperToken)
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(scrape).To(ContainSubstring("homeassistant_operator_resource_observer_synced 1"))
			g.Expect(metricLines(scrape, `name="metrics-probe"`)).NotTo(BeEmpty())
		}, 3*time.Minute, reconcileInterval).Should(Succeed())
	})

	AfterAll(func() {
		By("cleaning up the test namespace")
		if namespace != "" {
			cmd := exec.Command("kubectl", "delete", "ns", namespace, "--ignore-not-found=true")
			_, _ = utils.Run(cmd)
		}
		By("removing the scraper binding")
		cmd := exec.Command("kubectl", "delete", "clusterrolebinding", "e2e-metrics-scraper", "--ignore-not-found=true")
		_, _ = utils.Run(cmd)
		cmd = exec.Command("kubectl", "delete", "serviceaccount", "e2e-metrics-scraper",
			"-n", operatorNamespace, "--ignore-not-found=true")
		_, _ = utils.Run(cmd)
	})
})
