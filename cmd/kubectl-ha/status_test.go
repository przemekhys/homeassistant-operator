package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/przemekhys/homeassistant-operator/internal/cli"
)

func TestStatusCommandContract(t *testing.T) {
	reader := fakeReader(t, statusFixture()...)
	var out, errOut bytes.Buffer
	code := runCommand(context.Background(), []string{"status", "home", "--namespace", "test"}, &out, &errOut, factoryFor(reader, allowAll))
	if code != 0 {
		t.Fatalf("code = %d, stderr = %s, stdout = %s", code, errOut.String(), out.String())
	}
	if errOut.Len() != 0 {
		t.Fatalf("unexpected stderr: %s", errOut.String())
	}
	text := out.String()
	for _, want := range []string{
		"HomeAssistant: test/home",
		"Context: test-context",
		"Conditions:",
		"Ready=True",
		"Pods (available):",
		"PVCs (available):",
		"Home Assistant API observation: value=available",
		"Synchronization:",
		"Backup observation:",
		"Observed at:",
		"Last successful backup archive time:",
		"Readiness:",
		"Infrastructure: ready",
		"Application: ready",
		"Backup: ready",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("status output missing %q:\n%s", want, text)
		}
	}
}

type forbiddenPodsReader struct{ client.Reader }

func (r forbiddenPodsReader) List(ctx context.Context, list client.ObjectList, opts ...client.ListOption) error {
	if _, ok := list.(*corev1.PodList); ok {
		return apierrors.NewForbidden(schema.GroupResource{Resource: "pods"}, "", errors.New("denied"))
	}
	return r.Reader.List(ctx, list, opts...)
}

func TestStatusCommandPartialResultAndCode(t *testing.T) {
	reader := forbiddenPodsReader{Reader: fakeReader(t, statusFixture()...)}
	var out, errOut bytes.Buffer
	code := runCommand(context.Background(), []string{"status", "home", "--namespace", "test"}, &out, &errOut, factoryFor(reader, allowAll))
	if code != 1 {
		t.Fatalf("code = %d, want 1; stdout=%s stderr=%s", code, out.String(), errOut.String())
	}
	if errOut.Len() != 0 {
		t.Fatalf("diagnostic findings should not write stderr: %s", errOut.String())
	}
	text := out.String()
	for _, want := range []string{"Pods (forbidden", "Unavailable observations:", "Infrastructure: unknown", "Conditions:"} {
		if !strings.Contains(text, want) {
			t.Fatalf("partial output missing %q:\n%s", want, text)
		}
	}
}

func TestStatusCommandJSON(t *testing.T) {
	reader := fakeReader(t, statusFixture()...)
	var out, errOut bytes.Buffer
	code := runCommand(context.Background(), []string{"status", "home", "-n", "test", "-o", "json"}, &out, &errOut, factoryFor(reader, allowAll))
	if code != 0 {
		t.Fatalf("code = %d, stderr = %s, stdout = %s", code, errOut.String(), out.String())
	}
	var report cli.StatusReport
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, out.String())
	}
	if report.Namespace != "test" || report.Home != "home" {
		t.Fatalf("report identity = %s/%s", report.Namespace, report.Home)
	}
	if report.Readiness.Infrastructure.State != "ready" || report.Readiness.Application.State != "ready" || report.Readiness.Backup.State != "ready" {
		t.Fatalf("readiness = %+v", report.Readiness)
	}
	if len(report.Conditions) == 0 || len(report.Pods) != 1 || len(report.PVCs) != 1 {
		t.Fatalf("unexpected JSON report contents: %+v", report)
	}
}

func TestStatusCommandMissingHomeIsUsageLikeError(t *testing.T) {
	reader := fakeReader(t)
	var out, errOut bytes.Buffer
	code := runCommand(context.Background(), []string{"status", "home", "--namespace", "test"}, &out, &errOut, factoryFor(reader, allowAll))
	if code != 2 {
		t.Fatalf("code = %d, want 2", code)
	}
	if out.Len() != 0 {
		t.Fatalf("no report expected for missing home: %s", out.String())
	}
	if !strings.Contains(errOut.String(), "was not found") {
		t.Fatalf("stderr = %q", errOut.String())
	}
}
