package haclient

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestUploadFile(t *testing.T) {
	data := []byte{0x00, 0x01, 0xff, 'p', 'e', 'm'}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/file_upload" || r.Method != http.MethodPost {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer test-token" {
			t.Error("missing authorization header")
		}
		if err := r.ParseMultipartForm(1024); err != nil {
			t.Fatalf("parse multipart form: %v", err)
		}
		file, header, err := r.FormFile("file")
		if err != nil {
			t.Fatalf("read uploaded file: %v", err)
		}
		defer func() { _ = file.Close() }()
		got, _ := io.ReadAll(file)
		if string(got) != string(data) || header.Filename != "client.crt" {
			t.Errorf("uploaded file did not preserve name or bytes")
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"file_id": "file-123"})
	}))
	defer server.Close()

	fileID, err := NewClient(server.URL).UploadFile(context.Background(), "test-token", "client.crt", data)
	if err != nil || fileID != "file-123" {
		t.Fatalf("UploadFile() = %q, %v", fileID, err)
	}
}

func TestUploadFileRejectsMissingIDAndCleanupIgnoresNotFound(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPost:
			_ = json.NewEncoder(w).Encode(map[string]string{})
		case http.MethodDelete:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	client := NewClient(server.URL)
	if _, err := client.UploadFile(context.Background(), "token", "ca.crt", []byte("ca")); err == nil {
		t.Fatal("expected missing file_id error")
	}
	if err := client.DeleteUploadedFile(context.Background(), "token", "gone"); err != nil {
		t.Fatalf("DeleteUploadedFile() = %v", err)
	}
}

func TestListConfigEntries(t *testing.T) {
	entries := []ConfigEntry{
		{EntryID: "abc123", Domain: "mqtt", Title: "MQTT", State: "loaded", Source: "user"},
		{EntryID: "def456", Domain: "zha", Title: "ZHA", State: "loaded", Source: "user"},
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/config/config_entries/entry" {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer test-token" {
			t.Errorf("missing or wrong Authorization header")
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(entries)
	}))
	defer server.Close()

	client := NewClient(server.URL)
	result, err := client.ListConfigEntries(context.Background(), "test-token")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(result) != 2 {
		t.Fatalf("expected 2 entries, got %d", len(result))
	}
	if result[0].Domain != "mqtt" {
		t.Errorf("expected domain mqtt, got %s", result[0].Domain)
	}
}

func TestIsIntegrationConfigured(t *testing.T) {
	entries := []ConfigEntry{
		{EntryID: "abc123", Domain: "mqtt", Title: "MQTT"},
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(entries)
	}))
	defer server.Close()

	client := NewClient(server.URL)

	found, err := client.IsIntegrationConfigured(context.Background(), "token", "mqtt")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !found {
		t.Error("expected mqtt to be configured")
	}

	found, err = client.IsIntegrationConfigured(context.Background(), "token", "zha")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if found {
		t.Error("expected zha to not be configured")
	}
}

func TestStartConfigFlow(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/config/config_entries/flow" {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}
		if r.Method != "POST" {
			t.Errorf("expected POST, got %s", r.Method)
		}

		var body map[string]interface{}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["handler"] != "mqtt" {
			t.Errorf("expected handler=mqtt, got %v", body["handler"])
		}

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(FlowResponse{
			FlowID: "flow-123",
			Type:   "form",
		})
	}))
	defer server.Close()

	client := NewClient(server.URL)
	resp, err := client.StartConfigFlow(context.Background(), "token", "mqtt")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.FlowID != "flow-123" {
		t.Errorf("expected flow_id=flow-123, got %s", resp.FlowID)
	}
}

func TestSubmitConfigFlow(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/config/config_entries/flow/") {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(FlowResponse{
			FlowID: "flow-123",
			Type:   "create_entry",
			Title:  "MQTT",
		})
	}))
	defer server.Close()

	client := NewClient(server.URL)
	resp, err := client.SubmitConfigFlow(context.Background(), "token", "flow-123", map[string]interface{}{
		"broker": "mosquitto.default.svc",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Type != "create_entry" {
		t.Errorf("expected type=create_entry, got %s", resp.Type)
	}
}

func TestSubmitConfigFlowUntilDone_SingleStep(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(FlowResponse{
			FlowID: "flow-123",
			Type:   "create_entry",
			Title:  "MQTT",
		})
	}))
	defer server.Close()

	client := NewClient(server.URL)
	resp, err := client.SubmitConfigFlowUntilDone(context.Background(), "token", "flow-123",
		[]map[string]interface{}{{"broker": "mosquitto.default.svc"}},
	)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Type != "create_entry" {
		t.Errorf("expected type=create_entry, got %s", resp.Type)
	}
}

func TestSubmitConfigFlowUntilDone_MultiStep(t *testing.T) {
	var step atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		current := step.Add(1)
		w.Header().Set("Content-Type", "application/json")
		flowType := "form"
		if current == 2 {
			flowType = "create_entry"
		}
		_ = json.NewEncoder(w).Encode(FlowResponse{FlowID: "flow-multi", Type: flowType})
	}))
	defer server.Close()

	client := NewClient(server.URL)
	resp, err := client.SubmitConfigFlowUntilDone(context.Background(), "token", "flow-multi",
		[]map[string]interface{}{
			{"broker": "mosquitto.default.svc"},
			{"port": 1883},
		},
	)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Type != "create_entry" {
		t.Errorf("expected type=create_entry, got %s", resp.Type)
	}
	if step.Load() != 2 {
		t.Errorf("expected 2 HTTP calls, got %d", step.Load())
	}
}

func TestSubmitConfigFlowUntilDone_Abort(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(FlowResponse{FlowID: "flow-123", Type: "abort"})
	}))
	defer server.Close()

	client := NewClient(server.URL)
	_, err := client.SubmitConfigFlowUntilDone(context.Background(), "token", "flow-123",
		[]map[string]interface{}{{"broker": "bad-host"}},
	)
	if err == nil {
		t.Fatal("expected error for aborted flow, got nil")
	}
}

func TestSubmitConfigFlowUntilDone_StepsExhausted(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		// Always return "form" — never reaches create_entry
		_ = json.NewEncoder(w).Encode(FlowResponse{FlowID: "flow-123", Type: "form"})
	}))
	defer server.Close()

	client := NewClient(server.URL)
	_, err := client.SubmitConfigFlowUntilDone(context.Background(), "token", "flow-123",
		[]map[string]interface{}{{"step1": "data"}},
	)
	if err == nil {
		t.Fatal("expected error when steps exhausted, got nil")
	}
}

func TestRemoveConfigEntry(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "DELETE" {
			t.Errorf("expected DELETE, got %s", r.Method)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	client := NewClient(server.URL)
	err := client.RemoveConfigEntry(context.Background(), "token", "abc123")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestRemoveConfigEntry_NotFound(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	client := NewClient(server.URL)
	err := client.RemoveConfigEntry(context.Background(), "token", "nonexistent")
	if err != nil {
		t.Fatalf("expected nil for 404, got: %v", err)
	}
}

func TestParseConfigEntryResult(t *testing.T) {
	t.Run("parses valid create_entry result", func(t *testing.T) {
		result, _ := json.Marshal(map[string]interface{}{
			"entry_id": "abc123",
			"domain":   "mqtt",
			"title":    "MQTT",
		})
		resp := &FlowResponse{
			Type:   "create_entry",
			Result: json.RawMessage(result),
		}
		got, err := ParseConfigEntryResult(resp)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got.EntryID != "abc123" {
			t.Errorf("expected entry_id=abc123, got %s", got.EntryID)
		}
		if got.Domain != "mqtt" {
			t.Errorf("expected domain=mqtt, got %s", got.Domain)
		}
	})

	t.Run("returns error for non-create_entry type", func(t *testing.T) {
		resp := &FlowResponse{Type: "form"}
		_, err := ParseConfigEntryResult(resp)
		if err == nil {
			t.Fatal("expected error for non-create_entry type")
		}
	})

	t.Run("returns error for missing entry_id", func(t *testing.T) {
		result, _ := json.Marshal(map[string]interface{}{
			"domain": "mqtt",
		})
		resp := &FlowResponse{
			Type:   "create_entry",
			Result: json.RawMessage(result),
		}
		_, err := ParseConfigEntryResult(resp)
		if err == nil {
			t.Fatal("expected error for missing entry_id")
		}
	})

	t.Run("returns error for nil result", func(t *testing.T) {
		resp := &FlowResponse{Type: "create_entry", Result: nil}
		_, err := ParseConfigEntryResult(resp)
		if err == nil {
			t.Fatal("expected error for nil result")
		}
	})
}

func TestAbortConfigFlow(t *testing.T) {
	for _, status := range []int{http.StatusOK, http.StatusNotFound} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodDelete || r.URL.Path != "/api/config/config_entries/flow/flow-123" {
				t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			}
			w.WriteHeader(status)
		}))
		if err := NewClient(server.URL).AbortConfigFlow(context.Background(), "token", "flow-123"); err != nil {
			t.Errorf("status %d: unexpected error: %v", status, err)
		}
		server.Close()
	}
}

func TestAbortConfigFlow_Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()
	if err := NewClient(server.URL).AbortConfigFlow(context.Background(), "token", "flow-123"); err == nil {
		t.Fatal("expected an error")
	}
}

func TestFlowResponseMenuOptionNames(t *testing.T) {
	tests := map[string]struct {
		body string
		want []string
	}{
		"list":    {`{"type":"menu","menu_options":["full","api_key"]}`, []string{"full", "api_key"}},
		"labeled": {`{"type":"menu","menu_options":{"full":"Full","api_key":"API key"}}`, []string{"api_key", "full"}},
		"absent":  {`{"type":"form"}`, nil},
	}
	for name, tt := range tests {
		var resp FlowResponse
		if err := json.Unmarshal([]byte(tt.body), &resp); err != nil {
			t.Fatalf("%s: unmarshal: %v", name, err)
		}
		got := resp.MenuOptionNames()
		if strings.Join(got, ",") != strings.Join(tt.want, ",") {
			t.Errorf("%s: MenuOptionNames() = %v, want %v", name, got, tt.want)
		}
	}
}

func TestFlowResponseFormErrors(t *testing.T) {
	var resp FlowResponse
	body := `{"type":"form","step_id":"user","errors":{"base":"cannot_connect"}}`
	if err := json.Unmarshal([]byte(body), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if resp.FormErrors()["base"] != "cannot_connect" {
		t.Errorf("FormErrors() = %v, want base=cannot_connect", resp.FormErrors())
	}
}

// The body of a rejected request can echo submitted values.
func TestConfigEntryErrorsOmitResponseBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"errors":{"port":"expected int, got hunter2","base":["hunter2"]},"message":"hunter2"}`))
	}))
	defer server.Close()
	client, ctx := NewClient(server.URL), context.Background()
	calls := map[string]func() error{
		"start":       func() error { _, err := client.StartConfigFlow(ctx, "token", "mqtt"); return err },
		"reconfigure": func() error { _, err := client.StartReconfigureFlow(ctx, "token", "mqtt", "entry"); return err },
		"submit":      func() error { _, err := client.SubmitConfigFlow(ctx, "token", "flow", nil); return err },
		"abort":       func() error { return client.AbortConfigFlow(ctx, "token", "flow") },
		"upload":      func() error { _, err := client.UploadFile(ctx, "token", "file", []byte("x")); return err },
		"delete file": func() error { return client.DeleteUploadedFile(ctx, "token", "file") },
		"list":        func() error { _, err := client.ListConfigEntries(ctx, "token"); return err },
		"remove":      func() error { return client.RemoveConfigEntry(ctx, "token", "entry") },
	}
	for name, call := range calls {
		err := call()
		if err == nil || !strings.Contains(err.Error(), "HTTP 400") || strings.Contains(err.Error(), "hunter2") {
			t.Errorf("%s: error = %v, want the status without the response body", name, err)
		}
	}
	if err := calls["submit"](); !strings.Contains(err.Error(), "rejected fields: base, port") {
		t.Errorf("submit: error = %v, want the rejected field names", err)
	}
}

func TestSubmitConfigFlowOutcome(t *testing.T) {
	tests := map[string]struct {
		handler http.HandlerFunc
		want    ErrorType
	}{
		"clear rejection": {func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotFound) }, ErrorTypeHTTP},
		"server error":    {func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) }, ErrorTypeOutcomeUnknown},
		"unreadable":      {func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("<html>")) }, ErrorTypeOutcomeUnknown},
		"no type":         {func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("{}")) }, ErrorTypeOutcomeUnknown},
		"lost connection": {func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }, ErrorTypeOutcomeUnknown},
		"never sent":      {nil, ErrorTypeNotReady},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(tt.handler)
			if tt.handler == nil {
				server.Close()
			} else {
				defer server.Close()
			}
			_, err := NewClient(server.URL).SubmitConfigFlow(context.Background(), "token", "flow", nil)
			haErr, ok := err.(*Error)
			if !ok || haErr.Type != tt.want {
				t.Fatalf("error = %#v, want type %s", err, tt.want)
			}
			if IsOutcomeUnknown(err) != (tt.want == ErrorTypeOutcomeUnknown) {
				t.Errorf("IsOutcomeUnknown(%v) is wrong", err)
			}
		})
	}
}

func TestForSlowRequests(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/config/config_entries/flow/hangs" {
			<-release
			return
		}
		_, _ = w.Write([]byte(`{"type":"create_entry"}`))
	}))
	defer server.Close()
	defer close(release)

	client := NewClient(server.URL)
	slow := client.ForSlowRequests(200 * time.Millisecond)
	if client.httpClient.Timeout != defaultTimeout {
		t.Errorf("the original client's timeout changed to %s", client.httpClient.Timeout)
	}
	// The shorter of the two limits ends the request, so both have to be raised.
	longer := client.ForSlowRequests(2 * time.Minute).httpClient
	transport := longer.Transport.(*instrumentedTransport).base.(*http.Transport)
	if longer.Timeout != 2*time.Minute || transport.ResponseHeaderTimeout != 2*time.Minute {
		t.Errorf("limits = %s and %s, want 2m", longer.Timeout, transport.ResponseHeaderTimeout)
	}
	if transport.TLSHandshakeTimeout != 10*time.Second || transport.DialContext == nil {
		t.Error("connecting is not limited separately")
	}

	if _, err := slow.SubmitConfigFlow(context.Background(), "token", "flow", nil); err != nil {
		t.Fatalf("submit: %v", err)
	}
	if _, err := slow.SubmitConfigFlow(context.Background(), "token", "hangs", nil); !IsOutcomeUnknown(err) {
		t.Errorf("error after the limit = %v, want an unknown outcome", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(100*time.Millisecond, cancel)
	_, err := client.ForSlowRequests(time.Minute).SubmitConfigFlow(ctx, "token", "hangs", nil)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("error after cancellation = %v, want context.Canceled", err)
	}
}

func TestListConfigEntries_ReconfigureSupport(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`[
			{"entry_id": "yes", "state": "loaded", "reason": null, "supports_reconfigure": true},
			{"entry_id": "no", "state": "setup_error", "reason": "Import error", "supports_reconfigure": false},
			{"entry_id": "old release"}]`))
	}))
	defer server.Close()
	entries, err := NewClient(server.URL).ListConfigEntries(context.Background(), "token")
	if err != nil {
		t.Fatal(err)
	}
	want := []ConfigEntry{
		{EntryID: "yes", State: "loaded", SupportsReconfigure: true},
		{EntryID: "no", State: "setup_error", Reason: "Import error"},
		{EntryID: "old release"},
	}
	if !slices.Equal(entries, want) {
		t.Errorf("entries = %+v, want %+v", entries, want)
	}
}

func TestStartReconfigureFlow(t *testing.T) {
	answer := `{"flow_id": "flow-1", "type": "form", "data_schema": [
		{"name": "advanced", "type": "expandable", "schema": [{"name": "ssl", "visible": false}]}]}`
	var requests []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		requests = append(requests, r.Method+" "+r.URL.Path+" "+string(body))
		_, _ = w.Write([]byte(answer))
	}))
	defer server.Close()
	client := NewClient(server.URL)

	resp, err := client.StartReconfigureFlow(context.Background(), "token", "mqtt", "entry-1")
	if err != nil {
		t.Fatal(err)
	}
	start := `POST /api/config/config_entries/flow {"entry_id":"entry-1","handler":"mqtt"}`
	if !slices.Equal(requests, []string{start}) {
		t.Errorf("requests = %q, want %q", requests, start)
	}
	if section := resp.DataSchema[0].Schema; len(section) != 1 || section[0].Name != "ssl" || !section[0].IsConditional() {
		t.Errorf("section = %+v", section)
	}

	// The caller never learns the ID of a flow it cannot read, so the client ends it.
	answer = `{"flow_id": "flow-1", "type": "form", "data_schema": {"not": "a list"}}`
	requests = nil
	if _, err := client.StartReconfigureFlow(context.Background(), "token", "mqtt", "entry-1"); err == nil {
		t.Error("an unreadable form is not an error")
	}
	if want := []string{start, "DELETE /api/config/config_entries/flow/flow-1 "}; !slices.Equal(requests, want) {
		t.Errorf("requests = %q, want %q", requests, want)
	}
}

func TestFlowFieldPrefilled(t *testing.T) {
	tests := map[string]struct {
		field string
		want  any
	}{
		"suggested value":             {`{"description": {"suggested_value": "a"}, "default": "b"}`, "a"},
		"default":                     {`{"default": "b"}`, "b"},
		"default instead of null":     {`{"description": {"suggested_value": null}, "default": "b"}`, "b"},
		"description without a value": {`{"description": {"suffix": "s"}}`, nil},
		"description as text":         {`{"description": "text", "default": 1}`, float64(1)},
		"nothing":                     {`{}`, nil},
		"null":                        {`{"default": null}`, nil},
		"false":                       {`{"description": {"suggested_value": false}, "default": true}`, false},
		"zero":                        {`{"description": {"suggested_value": 0}, "default": 1}`, float64(0)},
		"empty":                       {`{"description": {"suggested_value": ""}, "default": "b"}`, ""},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			var field FlowField
			if err := json.Unmarshal([]byte(tt.field), &field); err != nil {
				t.Fatal(err)
			}
			if got := field.Prefilled(); got != tt.want {
				t.Errorf("Prefilled() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestFlowFieldIsConditional(t *testing.T) {
	for visible, want := range map[string]bool{`null`: false, `true`: false, `false`: true, `{"field": "tls"}`: true} {
		var field FlowField
		if err := json.Unmarshal([]byte(`{"visible": `+visible+`}`), &field); err != nil {
			t.Fatal(err)
		}
		if field.IsConditional() != want {
			t.Errorf("visible %s: IsConditional() = %v, want %v", visible, !want, want)
		}
	}
}
