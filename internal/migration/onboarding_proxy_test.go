package migration

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/przemekhys/homeassistant-operator/internal/haclient"
)

func TestOnboardingProxyExposesOnlyBoundedVersionObservation(t *testing.T) {
	var messages atomic.Int32
	upgrader := websocket.Upgrader{}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/websocket" {
			t.Errorf("unexpected upstream path: %s", r.URL.Path)
			return
		}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		_ = conn.WriteJSON(map[string]string{"type": "auth_required", "ha_version": "2026.12.2"})
		if kind, _, err := conn.ReadMessage(); err == nil && (kind == websocket.TextMessage || kind == websocket.BinaryMessage) {
			messages.Add(1)
		}
	}))
	defer upstream.Close()
	handler, err := NewTrustedHomelabOnboardingProxy(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/migration/core-version", nil))
	if recorder.Code != http.StatusOK || recorder.Body.String() != "{\"version\":\"2026.12.2\"}\n" {
		t.Fatalf("unexpected observation: %d %q", recorder.Code, recorder.Body.String())
	}
	blocked := httptest.NewRecorder()
	handler.ServeHTTP(blocked, httptest.NewRequest(http.MethodPost, "/api/migration/core-version", nil))
	if blocked.Code != http.StatusNotFound || messages.Load() != 0 {
		t.Fatal("version observation permitted mutation or sent a command")
	}
}

func TestOnboardingProxyChecksRestoreRegistrationWithoutPosting(t *testing.T) {
	var posts atomic.Int32
	for _, tt := range []struct {
		name, allow string
		status      int
		want        int
	}{
		{"registered", "POST", http.StatusMethodNotAllowed, http.StatusOK},
		{"no post", "GET", http.StatusMethodNotAllowed, http.StatusBadGateway},
		{"missing", "", http.StatusNotFound, http.StatusBadGateway},
		{"unexpected success", "", http.StatusOK, http.StatusBadGateway},
	} {
		t.Run(tt.name, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPost {
					posts.Add(1)
				}
				if r.Method != http.MethodGet || r.URL.Path != "/api/onboarding/backup/restore" {
					t.Errorf("unexpected probe %s %s", r.Method, r.URL.Path)
				}
				w.Header().Set("Allow", tt.allow)
				w.WriteHeader(tt.status)
			}))
			defer upstream.Close()
			handler, err := NewTrustedHomelabOnboardingProxy(upstream.URL)
			if err != nil {
				t.Fatal(err)
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/migration/restore-route", nil))
			if rec.Code != tt.want {
				t.Fatalf("status=%d want %d", rec.Code, tt.want)
			}
			if posts.Load() != 0 {
				t.Fatal("capability probe sent restore POST")
			}
		})
	}
}

func TestTrustedHomelabOnboardingProxyRestrictsRoutes(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer upstream.Close()
	handler, err := NewTrustedHomelabOnboardingProxy(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		method, path string
		want         int
	}{
		{http.MethodGet, "/api/onboarding", http.StatusNoContent},
		{http.MethodPost, "/api/onboarding/backup/upload", http.StatusNoContent},
		{http.MethodGet, "/api/states", http.StatusNotFound},
		{http.MethodPost, "/api/onboarding", http.StatusNotFound},
	} {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(test.method, test.path, nil))
		if recorder.Code != test.want {
			t.Errorf("%s %s: got %d, want %d", test.method, test.path, recorder.Code, test.want)
		}
	}
	if _, err := NewTrustedHomelabOnboardingProxy("http://example.com:8123"); err == nil {
		t.Fatal("non-loopback upstream accepted")
	}
}

func TestOnboardingProxyRequiresVerifiedPinnedClient(t *testing.T) {
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	caTemplate := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test CA"}, NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	caBytes, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	ca, err := x509.ParseCertificate(caBytes)
	if err != nil {
		t.Fatal(err)
	}
	issue := func(serial int64, usage x509.ExtKeyUsage) (tls.Certificate, *x509.Certificate) {
		t.Helper()
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		template := &x509.Certificate{SerialNumber: big.NewInt(serial), NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{usage}, IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, DNSNames: []string{ProxyServerName}}
		der, err := x509.CreateCertificate(rand.Reader, template, ca, &key.PublicKey, caKey)
		if err != nil {
			t.Fatal(err)
		}
		cert, err := x509.ParseCertificate(der)
		if err != nil {
			t.Fatal(err)
		}
		return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, cert
	}
	serverCert, _ := issue(2, x509.ExtKeyUsageServerAuth)
	worker, workerCert := issue(3, x509.ExtKeyUsageClientAuth)
	other, _ := issue(4, x509.ExtKeyUsageClientAuth)
	sharedKey := serverCert.PrivateKey.(*ecdsa.PrivateKey)
	sharedTemplate := &x509.Certificate{SerialNumber: big.NewInt(5), NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	sharedDER, err := x509.CreateCertificate(rand.Reader, sharedTemplate, ca, &sharedKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	sharedPrivate, err := x509.MarshalPKCS8PrivateKey(sharedKey)
	if err != nil {
		t.Fatal(err)
	}
	sharedPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: sharedPrivate})
	shared := &ProxyCredentials{CA: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caBytes}), ServerCertificate: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: serverCert.Certificate[0]}), ServerKey: sharedPEM, WorkerCertificate: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: sharedDER}), WorkerKey: sharedPEM}
	if err := ValidateProxyCredentials(shared, now); err == nil {
		t.Fatal("shared server and worker key accepted")
	}
	pool := x509.NewCertPool()
	pool.AddCert(ca)
	var upstreamCalls atomic.Int32
	var redirect atomic.Bool
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamCalls.Add(1)
		if r.URL.Path == "/api/websocket" {
			conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
			if err == nil {
				defer func() { _ = conn.Close() }()
				_ = conn.WriteJSON(map[string]string{"type": "auth_required", "ha_version": "2026.12.2"})
			}
			return
		}
		if r.URL.Path == "/api/onboarding/backup/restore" && r.Method == http.MethodGet {
			w.Header().Set("Allow", "POST")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if r.Host == "attacker.invalid" {
			t.Error("untrusted host reached HA")
		}
		if r.Header.Get("Forwarded") != "" || r.Header.Get("X-Forwarded-For") != "" || r.Header.Get("X-Forwarded-Host") != "" || r.Header.Get("Idempotency-Key") != "" {
			t.Error("untrusted forwarded headers reached HA")
		}
		if redirect.Load() {
			http.Redirect(w, r, "/api/onboarding/backup/info", http.StatusTemporaryRedirect)
			return
		}
		if r.URL.Path == "/api/onboarding" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		_, _ = w.Write([]byte(`{"backups":[{"backup_id":"id","database_included":true,"homeassistant_included":true,"homeassistant_version":"2026.11.0","folders":[],"agents":{"agent":{"protected":true,"size":1}}}],"state":"idle","last_action_event":null}`))
	}))
	defer upstream.Close()
	handler, err := NewOnboardingProxy(upstream.URL, workerCert)
	if err != nil {
		t.Fatal(err)
	}
	config, err := OnboardingProxyTLSConfig(serverCert, pool)
	if err != nil {
		t.Fatal(err)
	}
	proxy := httptest.NewUnstartedServer(handler)
	proxy.TLS = config
	proxy.StartTLS()
	defer proxy.Close()
	for _, tc := range []struct {
		name   string
		cert   *tls.Certificate
		status int
		fail   bool
	}{
		{"pinned", &worker, http.StatusNoContent, false}, {"other CA-signed", &other, http.StatusForbidden, false}, {"no certificate", nil, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tlsConfig := &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
			if tc.cert != nil {
				tlsConfig.Certificates = []tls.Certificate{*tc.cert}
			}
			c := &http.Client{Transport: &http.Transport{TLSClientConfig: tlsConfig}, Timeout: 5 * time.Second}
			req, err := http.NewRequest(http.MethodGet, proxy.URL+"/api/onboarding", nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Forwarded", "host=attacker.invalid")
			req.Header.Set("X-Forwarded-Host", "attacker.invalid")
			req.Host = "attacker.invalid"
			req.Header.Set("Idempotency-Key", "do-not-retry")
			response, err := c.Do(req)
			if tc.fail {
				if err == nil {
					_ = response.Body.Close()
					t.Fatal("missing client certificate accepted")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = response.Body.Close() }()
			if response.StatusCode != tc.status {
				t.Fatalf("status %d, want %d", response.StatusCode, tc.status)
			}
		})
	}
	trusted := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, Certificates: []tls.Certificate{worker}, MinVersion: tls.VersionTLS12}}, Timeout: 5 * time.Second}
	for _, path := range []string{"/api/config", "/api/onboarding/backup/restore", "/api/onboarding%2fbackup/info"} {
		resp, err := trusted.Get(proxy.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("unexpected route %s: %d", path, resp.StatusCode)
		}
	}
	if upstreamCalls.Load() != 1 {
		t.Fatalf("upstream received %d requests", upstreamCalls.Load())
	}
	serverLeaf, err := x509.ParseCertificate(serverCert.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	migrationClient, err := haclient.NewMigrationOnboardingClient(proxy.URL, pool, serverLeaf, worker, "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := migrationClient.MigrationOnboardingBackupInfo(context.Background(), haclient.MigrationBackupExpectation{BackupID: "id", AgentID: "agent", Size: 1, RestoreDatabase: true}); err != nil {
		t.Fatal("pinned mTLS client rejected", err)
	}
	if version, err := migrationClient.MigrationOnboardingCoreVersion(context.Background()); err != nil || version != "2026.12.2" {
		t.Fatalf("bound version observation = %q: %v", version, err)
	}
	if err := migrationClient.ObserveMigrationRestoreRoute(context.Background()); err != nil {
		t.Fatalf("bound read-only restore route observation: %v", err)
	}
	wrongClient, err := haclient.NewMigrationOnboardingClient(proxy.URL, pool, workerCert, worker, "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := wrongClient.MigrationOnboardingBackupInfo(context.Background(), haclient.MigrationBackupExpectation{BackupID: "id", AgentID: "agent", Size: 1, RestoreDatabase: true}); err == nil {
		t.Fatal("foreign server certificate accepted")
	}
	redirect.Store(true)
	before := upstreamCalls.Load()
	if _, err := migrationClient.MigrationOnboardingBackupInfo(context.Background(), haclient.MigrationBackupExpectation{BackupID: "id", AgentID: "agent", Size: 1, RestoreDatabase: true}); err == nil || upstreamCalls.Load() != before+1 {
		t.Fatal("onboarding redirect was followed")
	}
	redirect.Store(false)
	if _, err := NewOnboardingProxy("http://example.com:8123", workerCert); err == nil {
		t.Fatal("non-loopback upstream accepted")
	}
	if _, err := OnboardingProxyTLSConfig(serverCert, nil); err == nil {
		t.Fatal("missing client CA accepted")
	}
	var attempted atomic.Int32
	lost := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		attempted.Add(1)
		conn, _, err := w.(http.Hijacker).Hijack()
		if err == nil {
			_ = conn.Close()
		}
	}))
	defer lost.Close()
	lostHandler, err := NewOnboardingProxy(lost.URL, workerCert)
	if err != nil {
		t.Fatal(err)
	}
	lostProxy := httptest.NewUnstartedServer(lostHandler)
	lostProxy.TLS = config.Clone()
	lostProxy.StartTLS()
	defer lostProxy.Close()
	req, err := http.NewRequest(http.MethodPost, lostProxy.URL+"/api/onboarding/backup/restore", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Idempotency-Key", "must-not-enable-retry")
	response, err := trusted.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusBadGateway || attempted.Load() != 1 {
		t.Fatalf("ambiguous restore was retried: status=%d calls=%d", response.StatusCode, attempted.Load())
	}
}

func TestOnboardingProxyRoute(t *testing.T) {
	for _, tc := range []struct {
		method, path string
		want         string
		allowed      bool
	}{
		{http.MethodGet, "/api/onboarding", "onboarding status", true},
		{http.MethodGet, "/api/onboarding/backup/info", "backup information", true},
		{http.MethodPost, "/api/onboarding/backup/upload", "backup upload", true},
		{http.MethodPost, "/api/onboarding/backup/restore", "backup restore", true},
		{http.MethodGet, "/api/config", "", false},
		{http.MethodDelete, "/api/onboarding", "", false},
	} {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			got, allowed := onboardingProxyRoute(tc.method, tc.path)
			if got != tc.want || allowed != tc.allowed {
				t.Fatalf("onboardingProxyRoute(%q, %q) = (%q, %t), want (%q, %t)", tc.method, tc.path, got, allowed, tc.want, tc.allowed)
			}
		})
	}
}
