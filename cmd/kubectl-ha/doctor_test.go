package main

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	hav1 "github.com/przemekhys/homeassistant-operator/api/v1"
	"github.com/przemekhys/homeassistant-operator/internal/cli"
)

func TestDoctorCommandContractSevenCategories(t *testing.T) {
	reader := fakeReader(t, doctorFixture()...)
	var out, errOut bytes.Buffer
	code := runCommand(context.Background(), []string{"doctor", "home", "--namespace", "test"}, &out, &errOut, factoryFor(reader, allowAll))
	if code != 0 {
		t.Fatalf("code = %d, stderr = %s, stdout = %s", code, errOut.String(), out.String())
	}
	if errOut.Len() != 0 {
		t.Fatalf("unexpected stderr: %s", errOut.String())
	}
	text := out.String()
	for _, category := range []string{
		"[ok] permissions",
		"[ok] dependencies",
		"[ok] required-secrets",
		"[ok] ha-connectivity",
		"[ok] versions",
		"[ok] mount-conflicts",
		"[ok] restore-blockers",
	} {
		if !strings.Contains(text, category) {
			t.Fatalf("doctor output missing %q:\n%s", category, text)
		}
	}
	for _, want := range []string{"HomeAssistant: test/home", "Format: read-only checks", "no automatic repair"} {
		if !strings.Contains(text, want) {
			t.Fatalf("doctor output missing %q:\n%s", want, text)
		}
	}
}

func TestDoctorCommandProblemAndPartialCategories(t *testing.T) {
	home := doctorFixture()[0].(*hav1.HomeAssistant)
	home.Spec.SecretsFrom = &hav1.SecretReference{Name: "missing-secret"}
	reader := fakeReader(t, home)
	var out, errOut bytes.Buffer
	code := runCommand(context.Background(), []string{"doctor", "home", "--namespace", "test"}, &out, &errOut, factoryFor(reader, allowAll))
	if code != 1 {
		t.Fatalf("code = %d, want 1; stdout=%s stderr=%s", code, out.String(), errOut.String())
	}
	if errOut.Len() != 0 {
		t.Fatalf("diagnostic findings should not write stderr: %s", errOut.String())
	}
	text := out.String()
	for _, want := range []string{
		"[problem] dependencies",
		"[problem] required-secrets",
		"missing-secret",
		"next step:",
		"[ok] ha-connectivity",
		"[ok] versions",
		"[ok] mount-conflicts",
		"[ok] restore-blockers",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("doctor output missing %q:\n%s", want, text)
		}
	}
}

func TestDoctorCommandJSON(t *testing.T) {
	reader := fakeReader(t, doctorFixture()...)
	var out, errOut bytes.Buffer
	code := runCommand(context.Background(), []string{"doctor", "home", "-n", "test", "-o", "json"}, &out, &errOut, factoryFor(reader, allowAll))
	if code != 0 {
		t.Fatalf("code = %d, stderr = %s, stdout = %s", code, errOut.String(), out.String())
	}
	var report cli.DoctorReport
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, out.String())
	}
	if report.Namespace != "test" || report.Home != "home" {
		t.Fatalf("report identity = %s/%s", report.Namespace, report.Home)
	}
	if len(report.Categories) != 7 {
		t.Fatalf("categories = %d, want 7", len(report.Categories))
	}
	for _, category := range report.Categories {
		if category.State != "ok" {
			t.Fatalf("category %s state = %s: %+v", category.Category, category.State, category.Checks)
		}
	}
}

func TestDoctorCommandMissingHomeDoesNotProduceReport(t *testing.T) {
	reader := fakeReader(t)
	var out, errOut bytes.Buffer
	code := runCommand(context.Background(), []string{"doctor", "home", "--namespace", "test"}, &out, &errOut, factoryFor(reader, allowAll))
	if code != 2 {
		t.Fatalf("code = %d, want 2", code)
	}
	if out.Len() != 0 {
		t.Fatalf("report should not be written: %s", out.String())
	}
	if !strings.Contains(errOut.String(), "was not found") {
		t.Fatalf("stderr = %q", errOut.String())
	}
}
