package cli

import (
	"context"
	"errors"
	"strings"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"

	hav1 "github.com/przemekhys/homeassistant-operator/api/v1"
)

func newForbiddenListError() error {
	return apierrors.NewForbidden(schema.GroupResource{Resource: "homeassistantcommunityrepositories"}, "", errors.New("denied"))
}

func TestCollectSyncFiltersByHomeAssistantRef(t *testing.T) {
	configMatching := &hav1.HomeAssistantConfiguration{
		ObjectMeta: metav1.ObjectMeta{Name: "cfg-home", Namespace: "test", Generation: 2},
		Spec:       hav1.HomeAssistantConfigurationSpec{HomeAssistantRef: hav1.HomeAssistantReference{Name: "home"}},
		Status: hav1.HomeAssistantConfigurationStatus{
			ObservedGeneration: 1,
			Conditions:         []metav1.Condition{{Type: "Ready", Status: metav1.ConditionTrue, Reason: "ConfigurationGenerated"}},
			LastError:          `upstream returned {"password":"supersecret value"}`,
		},
	}
	configOther := &hav1.HomeAssistantConfiguration{
		ObjectMeta: metav1.ObjectMeta{Name: "cfg-other", Namespace: "test", Generation: 1},
		Spec:       hav1.HomeAssistantConfigurationSpec{HomeAssistantRef: hav1.HomeAssistantReference{Name: "away"}},
	}
	automation := &hav1.HomeAssistantAutomation{
		ObjectMeta: metav1.ObjectMeta{Name: "auto-home", Namespace: "test", Generation: 1},
		Spec:       hav1.HomeAssistantAutomationSpec{HomeAssistantRef: hav1.HomeAssistantReference{Name: "home"}},
		Status:     hav1.HomeAssistantAutomationStatus{ObservedGeneration: 1},
	}
	reader := newTestReader(t, configMatching, configOther, automation)
	kinds := collectSync(context.Background(), reader, "test", "home", metav1.Now())
	if len(kinds) != 10 {
		t.Fatalf("sync kinds = %d, want 10", len(kinds))
	}
	byKind := map[string]SyncKindView{}
	for _, kind := range kinds {
		byKind[kind.Kind] = kind
		if kind.Observation.Availability != AvailabilityAvailable {
			t.Fatalf("kind %s observation = %s (%s)", kind.Kind, kind.Observation.Availability, kind.Observation.Reason)
		}
	}
	configKind := byKind["HomeAssistantConfiguration"]
	if len(configKind.Resources) != 1 || configKind.Resources[0].Name != "cfg-home" {
		t.Fatalf("configuration resources = %+v", configKind.Resources)
	}
	if configKind.Resources[0].Freshness != FreshnessStale {
		t.Fatalf("expected stale resource, got %s", configKind.Resources[0].Freshness)
	}
	if configKind.Resources[0].LastError != syncLastErrorSummary {
		t.Fatalf("LastError = %q, want fixed safe summary", configKind.Resources[0].LastError)
	}
	if strings.Contains(configKind.Resources[0].LastError, "supersecret") {
		t.Fatal("LastError leaked raw response body")
	}
	autoKind := byKind["HomeAssistantAutomation"]
	if len(autoKind.Resources) != 1 || autoKind.Resources[0].Name != "auto-home" {
		t.Fatalf("automation resources = %+v", autoKind.Resources)
	}
	if len(byKind["HomeAssistantSecrets"].Resources) != 0 {
		t.Fatalf("missing kind should report no resources, got %+v", byKind["HomeAssistantSecrets"].Resources)
	}
}

type failingListReader struct {
	client.Reader
	failResource string
	err          error
}

func (r failingListReader) List(ctx context.Context, list client.ObjectList, opts ...client.ListOption) error {
	if r.failResource == "HomeAssistantCommunityRepository" {
		if _, ok := list.(*hav1.HomeAssistantCommunityRepositoryList); ok {
			return r.err
		}
	}
	return r.Reader.List(ctx, list, opts...)
}

func TestCollectSyncReportsUnavailableKindWithoutClaimingSuccess(t *testing.T) {
	scheme, err := NewScheme()
	if err != nil {
		t.Fatal(err)
	}
	base := newTestReader(t)
	reader := failingListReader{
		Reader:       base,
		failResource: "HomeAssistantCommunityRepository",
		err:          newForbiddenListError(),
	}
	_ = scheme
	kinds := collectSync(context.Background(), reader, "test", "home", metav1.Now())
	if len(kinds) != 10 {
		t.Fatalf("sync kinds = %d, want 10", len(kinds))
	}
	var found bool
	for _, kind := range kinds {
		if kind.Kind == "HomeAssistantCommunityRepository" {
			found = true
			if kind.Observation.Availability != AvailabilityForbidden {
				t.Fatalf("observation = %s, want forbidden", kind.Observation.Availability)
			}
			if kind.Observation.Reason == "" || strings.Contains(kind.Observation.Reason, "secret-value") {
				t.Fatalf("unexpected reason %q", kind.Observation.Reason)
			}
		}
	}
	if !found {
		t.Fatal("missing repository sync kind")
	}
}
