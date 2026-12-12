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

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"

	hav1 "github.com/przemekhys/homeassistant-operator/api/v1"
)

const (
	configChecksumContainerName = "configuration-checksum"
	configChecksumPort          = 8099
	configChecksumPath          = "/configuration-sha256"
)

// configChecksumSidecarScript serves the SHA-256 digest of the configuration
// file Home Assistant actually reads. The operator asks this sidecar instead of
// using pods/exec, which the operator deliberately does not hold.
const configChecksumSidecarScript = `
import hashlib, http.server, os

CONFIG_PATH = os.environ.get('CONFIG_CHECKSUM_FILE', '/config/configuration.yaml')
ENDPOINT = os.environ.get('CONFIG_CHECKSUM_PATH', '/configuration-sha256')


class Handler(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        if self.path != ENDPOINT:
            self.send_error(404)
            return
        try:
            with open(CONFIG_PATH, 'rb') as handle:
                digest = hashlib.sha256(handle.read()).hexdigest()
        except OSError as exc:
            self.send_error(503, str(exc))
            return
        body = (digest + '\n').encode()
        self.send_response(200)
        self.send_header('Content-Type', 'text/plain; charset=utf-8')
        self.send_header('Content-Length', str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def log_message(self, *args):
        pass


http.server.ThreadingHTTPServer(
    ('', int(os.environ.get('CONFIG_CHECKSUM_PORT', '8099'))), Handler
).serve_forever()
`

// buildConfigChecksumSidecar returns the small sidecar that exposes the
// checksum of /config/configuration.yaml to the operator. It reuses the Home
// Assistant image (already cached on the node, Python guaranteed) and never
// contacts the Kubernetes or Home Assistant API.
func (r *HomeAssistantReconciler) buildConfigChecksumSidecar(ha *hav1.HomeAssistant) corev1.Container {
	return corev1.Container{
		Name:            configChecksumContainerName,
		Image:           homeAssistantImageRef(ha),
		ImagePullPolicy: corev1.PullIfNotPresent,
		Command:         []string{"python3", "-u", "-c", configChecksumSidecarScript},
		Env: []corev1.EnvVar{
			{Name: "CONFIG_CHECKSUM_FILE", Value: generatedConfigurationFilePath},
			{Name: "CONFIG_CHECKSUM_PORT", Value: fmt.Sprintf("%d", configChecksumPort)},
			{Name: "CONFIG_CHECKSUM_PATH", Value: configChecksumPath},
		},
		Ports: []corev1.ContainerPort{{
			Name:          "config-checksum",
			ContainerPort: configChecksumPort,
			Protocol:      corev1.ProtocolTCP,
		}},
		VolumeMounts: []corev1.VolumeMount{
			{Name: "config", MountPath: "/config", ReadOnly: true},
			{
				Name:      generatedConfigurationVolumeName,
				MountPath: generatedConfigurationMountPath,
				ReadOnly:  true,
			},
		},
		// Same profile as the community-repository sidecar: the target platform
		// is k3s on ARM64 single-board machines, so this must stay tiny.
		Resources: corev1.ResourceRequirements{
			Requests: corev1.ResourceList{
				corev1.ResourceCPU:    resource.MustParse("5m"),
				corev1.ResourceMemory: resource.MustParse("24Mi"),
			},
			Limits: corev1.ResourceList{
				corev1.ResourceCPU:    resource.MustParse("50m"),
				corev1.ResourceMemory: resource.MustParse("64Mi"),
			},
		},
	}
}
