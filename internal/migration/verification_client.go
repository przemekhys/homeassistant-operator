package migration

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	hav1alpha1 "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
	"github.com/przemekhys/homeassistant-operator/internal/migrationprotocol"
)

// VerificationClient calls only the constrained internal verification endpoint.
// The homelab transport is plain HTTP by design and is suitable only for the
// documented trusted single-cluster profile.
type VerificationClient struct {
	baseURL string
	http    *http.Client
}

func NewVerificationClient(baseURL string, httpClient *http.Client) (*VerificationClient, error) {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if !strings.HasPrefix(baseURL, "http://") && !strings.HasPrefix(baseURL, "https://") {
		return nil, fmt.Errorf("verification endpoint must use http or https")
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 35 * time.Second}
	}
	return &VerificationClient{baseURL: baseURL, http: httpClient}, nil
}

func (c *VerificationClient) Verify(ctx context.Context, operationUID, targetUID, uploadID, restoreID, setDigest string, items []hav1alpha1.MigrationVerificationItem) (VerificationProxyResponse, error) {
	if c == nil || c.http == nil || !migrationprotocol.ValidDigest(setDigest) || len(items) == 0 || len(items) > maxVerificationItems {
		return VerificationProxyResponse{}, fmt.Errorf("verification request is invalid")
	}
	body, err := json.Marshal(VerificationProxyRequest{
		OperationUID: operationUID, TargetUID: targetUID, UploadID: uploadID, RestoreID: restoreID,
		SetDigest: setDigest, Items: items,
	})
	if err != nil {
		return VerificationProxyResponse{}, fmt.Errorf("encode verification request: %w", err)
	}
	if len(body) > maxVerificationMessageBytes {
		return VerificationProxyResponse{}, fmt.Errorf("verification request exceeds size limit")
	}
	requestCtx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(requestCtx, http.MethodPost, c.baseURL+"/migration/verify", bytes.NewReader(body))
	if err != nil {
		return VerificationProxyResponse{}, fmt.Errorf("create verification request: %w", err)
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := c.http.Do(request)
	if err != nil {
		return VerificationProxyResponse{}, fmt.Errorf("call verification endpoint: %w", err)
	}
	defer func() { _ = response.Body.Close() }()
	limited := io.LimitReader(response.Body, maxVerificationMessageBytes+1)
	if response.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, limited)
		return VerificationProxyResponse{}, fmt.Errorf("verification endpoint rejected request")
	}
	raw, err := io.ReadAll(limited)
	if err != nil || len(raw) > maxVerificationMessageBytes {
		return VerificationProxyResponse{}, fmt.Errorf("verification response exceeds size limit or is unreadable")
	}
	var result VerificationProxyResponse
	if err := json.Unmarshal(raw, &result); err != nil {
		return VerificationProxyResponse{}, fmt.Errorf("decode verification response: %w", err)
	}
	if result.SchemaVersion != "migration-verification/v1" || !migrationprotocol.ValidDigest(result.ResultDigest) ||
		len(result.Results) != len(items) {
		return VerificationProxyResponse{}, fmt.Errorf("verification response is invalid")
	}
	return result, nil
}
