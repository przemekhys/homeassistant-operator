package cli

import (
	"bytes"
	"strings"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	hav1 "github.com/przemekhys/homeassistant-operator/api/v1"
)

func TestAssessInfrastructure(t *testing.T) {
	available := Observation{Availability: AvailabilityAvailable}
	readyPods := []PodView{{Name: "home-0", Phase: "Running", Ready: true}}
	boundPVCs := []PVCView{{Name: "home-data", Phase: "Bound"}}
	tests := []struct {
		name    string
		podsObs Observation
		pvcsObs Observation
		pods    []PodView
		pvcs    []PVCView
		want    string
	}{
		{"all ready", available, available, readyPods, boundPVCs, AssessmentReady},
		{"pending pod", available, available, []PodView{{Name: "home-0", Phase: "Pending", Ready: false}}, boundPVCs, AssessmentNotReady},
		{"no pods", available, available, nil, boundPVCs, AssessmentNotReady},
		{"unbound pvc", available, available, readyPods, []PVCView{{Name: "home-data", Phase: "Pending"}}, AssessmentNotReady},
		{"no pvcs", available, available, readyPods, nil, AssessmentNotReady},
		{"pods forbidden", Observation{Availability: AvailabilityForbidden, Reason: "access denied"}, available, readyPods, boundPVCs, AssessmentUnknown},
		{"pvcs timeout", available, Observation{Availability: AvailabilityConnectionError, Reason: "request timed out"}, readyPods, boundPVCs, AssessmentUnknown},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := AssessInfrastructure(tt.podsObs, tt.pvcsObs, tt.pods, tt.pvcs)
			if got.State != tt.want {
				t.Fatalf("state = %q, want %q (evidence %v)", got.State, tt.want, got.Evidence)
			}
		})
	}
}

func testHome() *hav1.HomeAssistant {
	return &hav1.HomeAssistant{
		ObjectMeta: metav1.ObjectMeta{Name: "home", Namespace: "test", Generation: 2},
		Spec:       hav1.HomeAssistantSpec{Version: "2026.12.3"},
		Status: hav1.HomeAssistantStatus{
			ObservedGeneration: 2,
			Ready:              true,
			Version:            "2026.12.3",
			Conditions: []metav1.Condition{
				{Type: "Ready", Status: metav1.ConditionTrue, Reason: "StatefulSetReady", Message: "running", ObservedGeneration: 2},
			},
		},
	}
}

func TestAssessApplication(t *testing.T) {
	tests := []struct {
		name      string
		mutate    func(*hav1.HomeAssistant)
		freshness Freshness
		want      string
	}{
		{"ready", func(*hav1.HomeAssistant) {}, FreshnessCurrent, AssessmentReady},
		{"not ready", func(h *hav1.HomeAssistant) {
			h.Status.Ready = false
			h.Status.Conditions[0].Status = metav1.ConditionFalse
		}, FreshnessCurrent, AssessmentNotReady},
		{"stale status", func(*hav1.HomeAssistant) {}, FreshnessStale, AssessmentUnknown},
		{"missing condition", func(h *hav1.HomeAssistant) { h.Status.Conditions = nil }, FreshnessCurrent, AssessmentUnknown},
		{"condition stale", func(h *hav1.HomeAssistant) { h.Status.Conditions[0].ObservedGeneration = 1 }, FreshnessCurrent, AssessmentUnknown},
		{"conflicting ready flag", func(h *hav1.HomeAssistant) { h.Status.Ready = false }, FreshnessCurrent, AssessmentUnknown},
		{"integrations not running", func(h *hav1.HomeAssistant) {
			h.Status.Conditions = append(h.Status.Conditions, metav1.Condition{Type: "IntegrationsReady", Status: metav1.ConditionFalse, Reason: "DeclaredIntegrationNotRunning", Message: "mqtt", ObservedGeneration: 2})
		}, FreshnessCurrent, AssessmentNotReady},
		{"integrations unknown", func(h *hav1.HomeAssistant) {
			h.Status.Conditions = append(h.Status.Conditions, metav1.Condition{Type: "IntegrationsReady", Status: metav1.ConditionUnknown, Reason: "ObservationUnavailable", ObservedGeneration: 2})
		}, FreshnessCurrent, AssessmentUnknown},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			home := testHome()
			tt.mutate(home)
			got := AssessApplication(home, tt.freshness)
			if got.State != tt.want {
				t.Fatalf("state = %q, want %q (evidence %v)", got.State, tt.want, got.Evidence)
			}
		})
	}
}

func TestAssessBackup(t *testing.T) {
	observed := metav1.NewTime(time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC))
	archive := metav1.NewTime(time.Date(2026, 12, 31, 10, 20, 30, 0, time.UTC))
	base := func() *hav1.HomeAssistant {
		home := testHome()
		home.Spec.Backup = &hav1.BackupSpec{Enabled: true}
		home.Status.Backup = &hav1.BackupStatus{
			ObservedAt:               &observed,
			LastSuccessfulBackupTime: &archive,
			LastAttempt:              &hav1.BackupAttemptStatus{Source: "HomeAssistant", Outcome: "Succeeded", CompletedAt: &archive},
		}
		home.Status.Conditions = append(home.Status.Conditions, metav1.Condition{Type: "BackupObservationReady", Status: metav1.ConditionTrue, Reason: "Observed", ObservedGeneration: 2})
		return home
	}
	tests := []struct {
		name      string
		mutate    func(*hav1.HomeAssistant)
		freshness Freshness
		want      string
	}{
		{"ready", func(*hav1.HomeAssistant) {}, FreshnessCurrent, AssessmentReady},
		{"disabled", func(h *hav1.HomeAssistant) { h.Spec.Backup.Enabled = false }, FreshnessCurrent, AssessmentNotReady},
		{"stale status", func(*hav1.HomeAssistant) {}, FreshnessStale, AssessmentUnknown},
		{"missing condition", func(h *hav1.HomeAssistant) { h.Status.Conditions = h.Status.Conditions[:1] }, FreshnessCurrent, AssessmentUnknown},
		{"unavailable observation", func(h *hav1.HomeAssistant) {
			h.Status.Conditions[len(h.Status.Conditions)-1].Status = metav1.ConditionFalse
			h.Status.Conditions[len(h.Status.Conditions)-1].Reason = "ObservationUnavailable"
		}, FreshnessCurrent, AssessmentUnknown},
		{"failed last attempt with historical success", func(h *hav1.HomeAssistant) {
			h.Status.Backup.LastAttempt.Outcome = "Failed"
		}, FreshnessCurrent, AssessmentNotReady},
		{"unknown last attempt with historical success", func(h *hav1.HomeAssistant) {
			h.Status.Backup.LastAttempt.Outcome = "Unknown"
		}, FreshnessCurrent, AssessmentUnknown},
		{"no recorded attempt with historical success", func(h *hav1.HomeAssistant) {
			h.Status.Backup.LastAttempt = nil
		}, FreshnessCurrent, AssessmentUnknown},
		{"succeeded without timestamp", func(h *hav1.HomeAssistant) {
			h.Status.Backup.LastSuccessfulBackupTime = nil
		}, FreshnessCurrent, AssessmentUnknown},
		{"no successful evidence", func(h *hav1.HomeAssistant) {
			h.Status.Backup.LastAttempt = nil
			h.Status.Backup.LastSuccessfulBackupTime = nil
		}, FreshnessCurrent, AssessmentUnknown},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			home := base()
			tt.mutate(home)
			got := AssessBackup(home, tt.freshness, backupObservation(home, tt.freshness))
			if got.State != tt.want {
				t.Fatalf("state = %q, want %q (evidence %v)", got.State, tt.want, got.Evidence)
			}
		})
	}
}

func TestWriteStatusReportsBackupTimesAndReadinessSeparately(t *testing.T) {
	observed := metav1.NewTime(time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC))
	archive := metav1.NewTime(time.Date(2026, 12, 31, 10, 20, 30, 0, time.UTC))
	home := testHome()
	home.Spec.Backup = &hav1.BackupSpec{Enabled: true}
	home.Status.Backup = &hav1.BackupStatus{
		ObservedAt:               &observed,
		LastSuccessfulBackupTime: &archive,
		LastAttempt:              &hav1.BackupAttemptStatus{Source: "Operator", Outcome: "Failed", CompletedAt: &observed},
	}
	report := &StatusReport{
		Context: "ctx", Namespace: "test", Home: "home", CollectedAt: observed,
		Conditions:      []ConditionView{{Type: "Ready", Status: metav1.ConditionTrue, Reason: "StatefulSetReady"}},
		PodsObservation: Observation{Availability: AvailabilityAvailable}, Pods: []PodView{{Name: "home-0", Phase: "Running", Ready: true}},
		PVCsObservation: Observation{Availability: AvailabilityAvailable}, PVCs: []PVCView{{Name: "home-data", Phase: "Bound"}},
		Backup: buildBackupView(home, backupObservation(home, FreshnessCurrent)),
		Readiness: ReadinessView{
			Infrastructure: Assessment{State: AssessmentReady},
			Application:    Assessment{State: AssessmentNotReady},
			Backup:         Assessment{State: AssessmentNotReady},
		},
	}
	var out bytes.Buffer
	if err := WriteStatus(&out, report); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	for _, want := range []string{
		"Observed at: 2027-01-02T03:04:05Z",
		"Last successful backup archive time: 2026-12-31T10:20:30Z",
		"Infrastructure: ready",
		"Application: not-ready",
		"Backup: not-ready",
		"Backup observation:",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("output missing %q:\n%s", want, text)
		}
	}
}

func TestPodReady(t *testing.T) {
	if !podReady(PodView{Phase: "Running", Ready: true}) {
		t.Fatal("running ready pod should be ready")
	}
	if podReady(PodView{Phase: "Pending", Ready: true}) || podReady(PodView{Phase: "Running", Ready: false}) {
		t.Fatal("non-running or unready pod must not be ready")
	}
}
