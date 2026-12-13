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
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// ConfigChecksumFunc returns the SHA-256 hex digest of the configuration file
// as seen by a running Home Assistant pod. It is injected so the reconciler can
// be tested without a live checksum sidecar.
type ConfigChecksumFunc func(ctx context.Context, namespace, pod string) (string, error)

// configChecksumHTTPClient is deliberately small and bounded: the endpoint is
// a local pod serving one short string.
var configChecksumHTTPClient = &http.Client{Timeout: 5 * time.Second}

// NewConfigChecksumReader returns a checksum reader that asks the
// configuration-checksum sidecar in the Home Assistant pod. The operator never
// execs into the container (a deliberate security boundary): the sidecar reads
// the same mounted file and exposes only its digest over the pod network.
func NewConfigChecksumReader(c client.Client) ConfigChecksumFunc {
	return func(ctx context.Context, namespace, pod string) (string, error) {
		instance := &corev1.Pod{}
		if err := c.Get(ctx, types.NamespacedName{Namespace: namespace, Name: pod}, instance); err != nil {
			return "", fmt.Errorf("get pod %s/%s for checksum: %w", namespace, pod, err)
		}
		if instance.Status.PodIP == "" {
			return "", fmt.Errorf("pod %s/%s has no IP yet", namespace, pod)
		}

		address := net.JoinHostPort(instance.Status.PodIP, strconv.Itoa(int(configChecksumPort)))
		url := fmt.Sprintf("http://%s%s", address, configChecksumPath)
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return "", fmt.Errorf("create checksum request: %w", err)
		}

		response, err := configChecksumHTTPClient.Do(request)
		if err != nil {
			return "", fmt.Errorf("read checksum from pod %s/%s: %w", namespace, pod, err)
		}
		defer func() { _ = response.Body.Close() }()

		body, err := io.ReadAll(io.LimitReader(response.Body, 256))
		if err != nil {
			return "", fmt.Errorf("read checksum response: %w", err)
		}
		if response.StatusCode != http.StatusOK {
			return "", fmt.Errorf("checksum endpoint returned %s: %s",
				response.Status, strings.TrimSpace(string(body)))
		}
		return strings.TrimSpace(string(body)), nil
	}
}
