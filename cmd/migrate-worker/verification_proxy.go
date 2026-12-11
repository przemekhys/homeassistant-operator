package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/przemekhys/homeassistant-operator/internal/haclient"
	"github.com/przemekhys/homeassistant-operator/internal/migration"
)

func runVerificationProxy(ctx context.Context) error {
	token, err := os.ReadFile("/var/run/migration-verification/token")
	if err != nil || len(token) == 0 {
		return fmt.Errorf("target verification credential unavailable")
	}
	op, target := os.Getenv("MIGRATION_OPERATION_UID"), os.Getenv("MIGRATION_TARGET_UID")
	upload, restore := os.Getenv("MIGRATION_UPLOAD_ID"), os.Getenv("MIGRATION_RESTORE_ID")
	set := os.Getenv("MIGRATION_VERIFICATION_SET_DIGEST")
	if op == "" || target == "" || upload == "" || restore == "" || set == "" || strings.TrimSpace(string(token)) == "" {
		return fmt.Errorf("verification context unavailable")
	}
	handler := migration.NewVerificationProxy(haclient.NewClient("http://127.0.0.1:8123"), string(token), op, target, upload, restore, set)
	srv := &http.Server{Addr: ":8125", Handler: handler, ReadHeaderTimeout: 10 * time.Second}
	result := make(chan error, 1)
	go func() { result <- srv.ListenAndServe() }()
	select {
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return srv.Shutdown(shutdown)
	case err := <-result:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return fmt.Errorf("verification listener unavailable")
	}
}
