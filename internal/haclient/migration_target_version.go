package haclient

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/gorilla/websocket"
)

var observedCoreVersionPattern = regexp.MustCompile(`^[0-9]{4}\.[0-9]{1,2}\.[0-9]{1,10}$`)

// ObserveCoreVersion reads only HA's initial unauthenticated WebSocket greeting.
// The caller must independently verify the endpoint's identity and transport;
// this observation does not prove that onboarding or restore is available.
func (c *Client) ObserveCoreVersion(ctx context.Context) (string, error) {
	if c == nil || ctx == nil {
		return "", fmt.Errorf("target version observation unavailable")
	}
	endpoint, err := url.Parse(c.baseURL)
	if err != nil || endpoint.Host == "" || endpoint.User != nil || endpoint.RawQuery != "" || endpoint.Fragment != "" {
		return "", fmt.Errorf("target version observation unavailable")
	}
	switch endpoint.Scheme {
	case "http":
		endpoint.Scheme = "ws"
	case "https":
		endpoint.Scheme = "wss"
	default:
		return "", fmt.Errorf("target version observation unavailable")
	}
	endpoint.Path = strings.TrimSuffix(endpoint.Path, "/") + "/api/websocket"
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	conn, resp, err := (&websocket.Dialer{HandshakeTimeout: 10 * time.Second}).DialContext(ctx, endpoint.String(), nil)
	if err != nil {
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
		return "", fmt.Errorf("target version observation unavailable")
	}
	defer func() { _ = conn.Close() }()
	stopCancellation := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stopCancellation()
	conn.SetReadLimit(4096)
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetReadDeadline(deadline)
	}
	var greeting struct {
		Type    string `json:"type"`
		Version string `json:"ha_version"`
	}
	if err := conn.ReadJSON(&greeting); err != nil || greeting.Type != "auth_required" || !observedCoreVersionPattern.MatchString(greeting.Version) {
		return "", fmt.Errorf("target version observation unavailable")
	}
	return greeting.Version, nil
}
