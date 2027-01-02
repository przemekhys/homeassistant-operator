package cli

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	hav1 "github.com/przemekhys/homeassistant-operator/api/v1"
)

type recordingReader struct {
	client.Reader
	gets  int
	lists int
}

func (r *recordingReader) Get(ctx context.Context, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
	r.gets++
	return r.Reader.Get(ctx, key, obj, opts...)
}

func (r *recordingReader) List(ctx context.Context, list client.ObjectList, opts ...client.ListOption) error {
	r.lists++
	return r.Reader.List(ctx, list, opts...)
}

func cleanFixture() []client.Object {
	home := testHome()
	home.UID = types.UID("home-uid")
	home.Status.Version = "2026.12.3"
	home.Status.Phase = hav1.PhaseRunning
	home.Spec.Backup = &hav1.BackupSpec{Enabled: true}
	observed := metav1.NewTime(metav1.Now().Time)
	home.Status.Backup = &hav1.BackupStatus{
		ObservedAt:               &observed,
		LastSuccessfulBackupTime: &observed,
		LastAttempt:              &hav1.BackupAttemptStatus{Source: "HomeAssistant", Outcome: "Succeeded", CompletedAt: &observed},
	}
	home.Status.Conditions = append(home.Status.Conditions, metav1.Condition{Type: "BackupObservationReady", Status: metav1.ConditionTrue, Reason: "Observed", ObservedGeneration: 2})
	config := &hav1.HomeAssistantConfiguration{
		ObjectMeta: metav1.ObjectMeta{Name: "cfg", Namespace: "test", Generation: 1},
		Spec:       hav1.HomeAssistantConfigurationSpec{HomeAssistantRef: hav1.HomeAssistantReference{Name: "home"}},
		Status: hav1.HomeAssistantConfigurationStatus{
			ObservedGeneration: 1,
			Conditions:         []metav1.Condition{{Type: "Ready", Status: metav1.ConditionTrue, Reason: "ConfigurationGenerated", ObservedGeneration: 1}},
		},
	}
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "home-0", Namespace: "test", Labels: map[string]string{
			homeAssistantLabelName: homeAssistantLabelValue, homeAssistantLabelInstance: "home",
		}},
		Status: corev1.PodStatus{
			Phase:      corev1.PodRunning,
			Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}},
		},
	}
	pvc := &corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{Name: "home-data", Namespace: "test", Labels: map[string]string{
			homeAssistantLabelName: homeAssistantLabelValue, homeAssistantLabelInstance: "home",
		}},
		Status: corev1.PersistentVolumeClaimStatus{Phase: corev1.ClaimBound},
	}
	return []client.Object{home, config, pod, pvc}
}

func TestReadOnlySurfaceAndCalls(t *testing.T) {
	reader := &recordingReader{Reader: newTestReader(t, cleanFixture()...)}
	api := &APIClient{Reader: reader, Auth: allowAllAuth}
	if reflect.TypeOf(api).NumMethod() != 0 {
		t.Fatalf("APIClient exposes unexpected methods; only Reader and Auth are allowed")
	}
	ctx := context.Background()
	status, err := CollectStatus(ctx, api, "test", "home", "ctx")
	if err != nil {
		t.Fatal(err)
	}
	if status.ExitCode() != 0 {
		t.Fatalf("clean status exit = %d, readiness = %+v", status.ExitCode(), status.Readiness)
	}
	doctor, err := RunDoctor(ctx, api, "test", "home", "ctx")
	if err != nil {
		t.Fatal(err)
	}
	if doctor.ExitCode() != 0 {
		t.Fatalf("clean doctor exit = %d, categories = %+v", doctor.ExitCode(), doctor.Categories)
	}
	if reader.gets == 0 || reader.lists == 0 {
		t.Fatalf("expected read calls, gets=%d lists=%d", reader.gets, reader.lists)
	}
}

type leakyReader struct {
	client.Reader
	err error
}

func (r leakyReader) List(ctx context.Context, list client.ObjectList, opts ...client.ListOption) error {
	switch list.(type) {
	case *corev1.PodList, *hav1.HomeAssistantConfigurationList:
		return r.err
	default:
		return r.Reader.List(ctx, list, opts...)
	}
}

func TestReadErrorsAndSecretValuesDoNotLeak(t *testing.T) {
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "required", Namespace: "test"},
		Data:       map[string][]byte{"secrets.yaml": []byte("supersecret-value")},
	}
	objects := append(cleanFixture(), secret)
	home := objects[0].(*hav1.HomeAssistant)
	home.Spec.SecretsFrom = &hav1.SecretReference{Name: "required"}
	reader := leakyReader{
		Reader: newTestReader(t, objects...),
		err:    errors.New("upstream failed token=supersecret-value"),
	}
	api := &APIClient{Reader: reader, Auth: allowAllAuth}
	ctx := context.Background()
	status, err := CollectStatus(ctx, api, "test", "home", "ctx")
	if err != nil {
		t.Fatal(err)
	}
	if status.Readiness.Infrastructure.State != AssessmentUnknown {
		t.Fatalf("partial infrastructure readiness = %+v", status.Readiness.Infrastructure)
	}
	var statusOut bytes.Buffer
	if err := WriteStatus(&statusOut, status); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(statusOut.String(), "supersecret-value") {
		t.Fatal("status output leaked credential value")
	}
	for _, observation := range status.PartialErrors {
		if strings.Contains(observation.Reason, "supersecret-value") {
			t.Fatal("partial error leaked credential value")
		}
	}
	doctor, err := RunDoctor(ctx, api, "test", "home", "ctx")
	if err != nil {
		t.Fatal(err)
	}
	var doctorOut bytes.Buffer
	if err := WriteDoctor(&doctorOut, doctor); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(doctorOut.String(), "supersecret-value") {
		t.Fatal("doctor output leaked credential value")
	}
	for _, category := range doctor.Categories {
		for _, check := range category.Checks {
			if strings.Contains(check.Reason, "supersecret-value") || strings.Contains(strings.Join(check.Evidence, " "), "supersecret-value") || strings.Contains(check.NextStep, "supersecret-value") {
				t.Fatalf("doctor check leaked credential value: %+v", check)
			}
		}
	}
}
