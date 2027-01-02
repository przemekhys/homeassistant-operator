package observability

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	dto "github.com/prometheus/client_model/go"
	hav1 "github.com/przemekhys/homeassistant-operator/api/v1"
	"github.com/przemekhys/homeassistant-operator/internal/controller"
	"github.com/przemekhys/homeassistant-operator/internal/haclient"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	crmetrics "sigs.k8s.io/controller-runtime/pkg/metrics"
)

func contractFamily(t *testing.T, name string) *dto.MetricFamily {
	t.Helper()
	families, err := crmetrics.Registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	var match *dto.MetricFamily
	for _, family := range families {
		if family.GetName() == name {
			if match != nil {
				t.Fatalf("duplicate metric family %q", name)
			}
			match = family
		}
	}
	if match == nil {
		t.Fatalf("metric family %q is not registered", name)
	}
	return match
}

func familyLabelNames(family *dto.MetricFamily) []string {
	if len(family.GetMetric()) == 0 {
		return nil
	}
	names := make([]string, 0, len(family.GetMetric()[0].GetLabel()))
	for _, label := range family.GetMetric()[0].GetLabel() {
		names = append(names, label.GetName())
	}
	return names
}

func TestMetricsContractRemainsBoundedAndUnique(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := hav1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	reconciler := &controller.HomeAssistantAreaReconciler{
		Client: fake.NewClientBuilder().WithScheme(scheme).Build(),
		Scheme: scheme,
	}
	if _, err := reconciler.Reconcile(context.Background(), ctrl.Request{NamespacedName: types.NamespacedName{Namespace: "default", Name: "missing"}}); err != nil {
		t.Fatal(err)
	}
	ha := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }))
	defer ha.Close()
	if err := haclient.NewClient(ha.URL).CheckHealth(context.Background()); err != nil {
		t.Fatal(err)
	}

	reconcile := contractFamily(t, "homeassistant_operator_reconcile_total")
	if reconcile.GetType() != dto.MetricType_COUNTER {
		t.Fatalf("reconcile total type = %s", reconcile.GetType())
	}
	if got := familyLabelNames(reconcile); len(got) > 0 && !reflect.DeepEqual(got, []string{"controller", "result"}) {
		t.Fatalf("reconcile total labels = %v", got)
	}
	duration := contractFamily(t, "homeassistant_operator_reconcile_duration_seconds")
	if duration.GetType() != dto.MetricType_HISTOGRAM {
		t.Fatalf("reconcile duration type = %s", duration.GetType())
	}
	haRequests := contractFamily(t, "homeassistant_operator_ha_api_requests_total")
	if got := familyLabelNames(haRequests); len(got) > 0 {
		want := []string{"controller", "operation", "result", "status_class"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("HA API metric labels = %v, want %v", got, want)
		}
	}

	families, err := crmetrics.Registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	reconcileFamilies := []string{}
	for _, family := range families {
		if strings.Contains(family.GetName(), "reconcile_total") {
			reconcileFamilies = append(reconcileFamilies, family.GetName())
		}
		for _, metric := range family.GetMetric() {
			for _, label := range metric.GetLabel() {
				key := strings.ToLower(label.GetName())
				for _, forbidden := range []string{"uid", "url", "error_message", "resource_name", "pod_name"} {
					if key == forbidden {
						t.Fatalf("unbounded metric label %q on %q", label.GetName(), family.GetName())
					}
				}
			}
		}
	}
	// Exactly the existing controller-runtime and project families; no parallel
	// OpenTelemetry metrics SDK duplicate was introduced.
	wantReconcile := map[string]bool{
		"controller_runtime_reconcile_total":     true,
		"homeassistant_operator_reconcile_total": true,
	}
	foundDomain := false
	for _, name := range reconcileFamilies {
		if !wantReconcile[name] {
			t.Fatalf("unexpected reconcile metric family %q", name)
		}
		if name == "homeassistant_operator_reconcile_total" {
			foundDomain = true
		}
	}
	if !foundDomain {
		t.Fatalf("domain reconcile metric family missing from %v", reconcileFamilies)
	}
}
