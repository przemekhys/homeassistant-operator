package migration

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	hav1alpha1 "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
	"github.com/przemekhys/homeassistant-operator/internal/migrationprotocol"
)

const maxVerificationItems = 256

// Accommodates 256 maximum-length JSON-escaped IDs and per-item metadata.
const maxVerificationMessageBytes = 1 << 20

type VerificationProxyRequest struct {
	OperationUID string                                 `json:"operationUID"`
	TargetUID    string                                 `json:"targetUID"`
	UploadID     string                                 `json:"uploadID"`
	RestoreID    string                                 `json:"restoreID"`
	SetDigest    string                                 `json:"setDigest"`
	Items        []hav1alpha1.MigrationVerificationItem `json:"items"`
}

type VerificationProxyResponse struct {
	SchemaVersion string                                 `json:"schemaVersion"`
	ResultDigest  string                                 `json:"resultDigest"`
	Results       []migrationprotocol.VerificationResult `json:"results"`
}
type VerificationProxySource interface {
	ReadMigrationVerification(context.Context, string, string, string) ([]byte, error)
}

// NewVerificationProxy exposes one internal HTTP endpoint for a trusted,
// network-isolated homelab cluster. It does not authenticate callers.
func NewVerificationProxy(source VerificationProxySource, token string, operationUID, targetUID, uploadID, restoreID, setDigest string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/migration/verify" || r.URL.RawQuery != "" {
			http.NotFound(w, r)
			return
		}
		if source == nil || token == "" ||
			operationUID == "" || targetUID == "" || uploadID == "" || restoreID == "" || !migrationprotocol.ValidDigest(setDigest) {
			http.Error(w, "verification unavailable", http.StatusServiceUnavailable)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxVerificationMessageBytes)
		defer func() { _ = r.Body.Close() }()
		var request VerificationProxyRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil ||
			request.OperationUID != operationUID || request.TargetUID != targetUID ||
			request.UploadID != uploadID || request.RestoreID != restoreID ||
			request.SetDigest != setDigest ||
			len(request.Items) == 0 || len(request.Items) > maxVerificationItems {
			http.Error(w, "verification request rejected", http.StatusBadRequest)
			return
		}
		computedSet, err := migrationprotocol.VerificationDigest(request.Items)
		if err != nil || computedSet != setDigest {
			http.Error(w, "verification request rejected", http.StatusBadRequest)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		results := make([]migrationprotocol.VerificationResult, 0, len(request.Items))
		for _, item := range request.Items {
			if item.Kind != "EntityRegistryIdentity" && item.Kind != "IntegrationEntryIdentity" && item.Kind != "TodoItems" {
				http.Error(w, "verification request rejected", http.StatusBadRequest)
				return
			}
			readCtx, readCancel := context.WithTimeout(ctx, 30*time.Second)
			value, err := source.ReadMigrationVerification(readCtx, token, item.Kind, item.ID)
			readCancel()
			if err != nil {
				http.Error(w, "verification unavailable", http.StatusBadGateway)
				return
			}
			if len(value) > 64<<10 {
				http.Error(w, "verification unavailable", http.StatusBadGateway)
				return
			}
			digest, err := migrationprotocol.ProjectionDigest(item.Kind, item.ID, value)
			if err != nil {
				http.Error(w, "verification unavailable", http.StatusBadGateway)
				return
			}
			results = append(results, migrationprotocol.VerificationResult{Kind: item.Kind, ID: item.ID, Digest: digest})
		}
		digest, err := migrationprotocol.VerificationResultDigest(results)
		if err != nil {
			http.Error(w, "verification unavailable", http.StatusBadGateway)
			return
		}
		_ = json.NewEncoder(w).Encode(VerificationProxyResponse{
			SchemaVersion: "migration-verification/v1",
			ResultDigest:  digest,
			Results:       results,
		})
	})
}
