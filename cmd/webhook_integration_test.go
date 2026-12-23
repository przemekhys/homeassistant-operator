/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package main

import (
	"crypto/tls"
	"math/big"
	"net"
	"net/http"
	"path/filepath"
	"testing"
	"time"
)

// TestWebhookTLSReadinessIntegration exercises the real TLS listener, the
// per-connection certificate loader and the readiness checker together. It
// deliberately checks the current readiness contract (not a CA-bundle check).
func TestWebhookTLSReadinessIntegration(t *testing.T) {
	dir := t.TempDir()
	crtPath := filepath.Join(dir, "tls.crt")
	keyPath := filepath.Join(dir, "tls.key")
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	tlsListener := tls.NewListener(listener, &tls.Config{
		GetCertificate: webhookCertificateLoader(crtPath, keyPath),
		MinVersion:     tls.VersionTLS12,
	})
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})}
	go func() { _ = server.Serve(tlsListener) }()
	defer func() { _ = server.Close() }()

	registered := make(chan struct{})
	checker := func(*http.Request) error {
		dialer := &net.Dialer{Timeout: 2 * time.Second}
		conn, err := tls.DialWithDialer(dialer, "tcp", listener.Addr().String(), &tls.Config{
			InsecureSkipVerify: true, // test only; StartedChecker uses the same reachability probe
			MinVersion:         tls.VersionTLS12,
		})
		if err != nil {
			return err
		}
		return conn.Close()
	}
	ready := webhookReadyCheck(true, registered, checker)
	if err := ready(nil); err == nil {
		t.Fatal("readiness must fail before handlers are registered")
	}
	close(registered)
	if err := ready(nil); err == nil {
		t.Fatal("readiness must fail before certificate files are projected")
	}
	cert1, key1 := testCertificatePEM(t, 31)
	writeProjectedCertificate(t, crtPath, keyPath, cert1, key1)
	if err := ready(nil); err != nil {
		t.Fatalf("readiness did not recover after certificate projection: %v", err)
	}
	if serial := servedSerial(t, listener.Addr().String()); serial.Cmp(big.NewInt(31)) != 0 {
		t.Fatalf("unexpected first served serial %v", serial)
	}
	cert2, key2 := testCertificatePEM(t, 42)
	writeProjectedCertificate(t, crtPath, keyPath, cert2, key2)
	deadline := time.Now().Add(5 * time.Second)
	for {
		if serial := servedSerial(t, listener.Addr().String()); serial.Cmp(big.NewInt(42)) == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("rotated certificate was not served without restart")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := ready(nil); err != nil {
		t.Fatalf("readiness failed after certificate rotation: %v", err)
	}
}

func servedSerial(t *testing.T, address string) *big.Int {
	t.Helper()
	conn, err := tls.DialWithDialer(&net.Dialer{Timeout: 2 * time.Second}, "tcp", address, &tls.Config{
		InsecureSkipVerify: true,
		MinVersion:         tls.VersionTLS12,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	certs := conn.ConnectionState().PeerCertificates
	if len(certs) == 0 {
		t.Fatal("server presented no certificate")
	}
	return certs[0].SerialNumber
}
