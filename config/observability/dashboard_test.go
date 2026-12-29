package observability

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

type grafanaDashboard struct {
	UID        string `json:"uid"`
	Title      string `json:"title"`
	Panels     []grafanaPanel
	Templating struct {
		List []grafanaVariable `json:"list"`
	} `json:"templating"`
}

type grafanaPanel struct {
	ID          int             `json:"id"`
	Title       string          `json:"title"`
	Type        string          `json:"type"`
	Targets     []grafanaTarget `json:"targets"`
	FieldConfig struct {
		Defaults struct {
			NoValue string `json:"noValue"`
		} `json:"defaults"`
	} `json:"fieldConfig"`
	Options struct {
		Content string `json:"content"`
	} `json:"options"`
}

type grafanaTarget struct {
	Expr string `json:"expr"`
}

type grafanaVariable struct {
	Name  string `json:"name"`
	Type  string `json:"type"`
	Query string `json:"query"`
}

func loadDashboard(t *testing.T) grafanaDashboard {
	t.Helper()
	content, err := os.ReadFile("dashboard.json")
	if err != nil {
		t.Fatal(err)
	}
	var dashboard grafanaDashboard
	if err := json.Unmarshal(content, &dashboard); err != nil {
		t.Fatalf("dashboard.json is not valid JSON: %v", err)
	}
	return dashboard
}

// TestDashboardStructureAndQueries enforces the dashboard contract: identity
// filters, every state, conservative replica deduplication and explicit no-data.
func TestDashboardStructureAndQueries(t *testing.T) {
	dashboard := loadDashboard(t)
	if dashboard.UID == "" || dashboard.Title == "" {
		t.Fatal("dashboard needs a stable uid and title")
	}

	variables := map[string]grafanaVariable{}
	for _, variable := range dashboard.Templating.List {
		variables[variable.Name] = variable
	}
	for _, name := range []string{"kind", "namespace"} {
		variable, ok := variables[name]
		if !ok {
			t.Fatalf("missing %q filter variable", name)
		}
		if variable.Query == "" || !strings.Contains(variable.Query, "homeassistant_operator_resource_condition") {
			t.Fatalf("%q variable must query the operator gauge: %q", name, variable.Query)
		}
	}

	exprs := map[string]string{}
	noDataPanels := 0
	textPanels := 0
	for _, panel := range dashboard.Panels {
		if panel.Type == "text" {
			textPanels++
			if !strings.Contains(strings.ToUpper(panel.Options.Content), "NO DATA") {
				t.Fatalf("text panel %q must explain missing data", panel.Title)
			}
		}
		if panel.FieldConfig.Defaults.NoValue == "NO DATA" {
			noDataPanels++
		}
		for _, target := range panel.Targets {
			if strings.TrimSpace(target.Expr) == "" {
				t.Fatalf("panel %q has an empty query", panel.Title)
			}
			exprs[panel.Title] = target.Expr
			if strings.Contains(target.Expr, "kube_state_metrics") || strings.Contains(target.Expr, "{job=") {
				t.Fatalf("panel %q depends on an external exporter or log-derived series", panel.Title)
			}
			if !strings.Contains(target.Expr, "max by") && !strings.Contains(target.Expr, "min by") &&
				!strings.Contains(target.Expr, "homeassistant_operator_resource_observer_synced") {
				t.Fatalf("panel %q does not deduplicate replicas: %s", panel.Title, target.Expr)
			}
		}
	}
	if noDataPanels == 0 {
		t.Fatal("at least one panel must render an explicit NO DATA state")
	}
	if textPanels == 0 {
		t.Fatal("dashboard must explain that NO DATA is not healthy")
	}

	requiredStates := map[string]string{
		"not ready":   `status="false"`,
		"unknown":     `status="unknown"`,
		"reconciling": `condition="Reconciling"`,
		"degraded":    `condition="Degraded"`,
	}
	all := strings.Join(valuesOf(exprs), "\n")
	for state, fragment := range requiredStates {
		if !strings.Contains(all, fragment) {
			t.Fatalf("dashboard does not represent %s state (%s)", state, fragment)
		}
	}
	if !strings.Contains(exprs["Telemetry"], "homeassistant_operator_resource_observer_synced") {
		t.Fatal("telemetry panel must use the synchronization gauge")
	}
	// The Ready view must be conservative: min across replicas so a single
	// False/Unknown replica cannot be overridden by another replica's True.
	if !strings.Contains(exprs["Ready resources"], "min by (kind, namespace, name)") {
		t.Fatalf("Ready table must conservatively aggregate replicas: %s", exprs["Ready resources"])
	}
	for _, title := range []string{"NotReady resources", "Unknown resources", "Reconciling resources", "Degraded resources"} {
		if !strings.Contains(exprs[title], "max by (kind, namespace, name)") {
			t.Fatalf("%s must surface any replica reporting the problem: %s", title, exprs[title])
		}
	}
	if !strings.Contains(exprs["Declared integrations not running"], "min by (namespace, name, integration)") {
		t.Fatalf("Declared integrations not running must surface any replica reporting a missing integration: %s", exprs["Declared integrations not running"])
	}
}

func valuesOf(values map[string]string) []string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		out = append(out, value)
	}
	return out
}

// TestReadyQueriesAggregateBeforeThreshold is a regression test for the ordering
// that matters: `== 1` must apply after `min by`, otherwise a replica reporting
// True is counted even when another replica reports False or Unknown.
func TestReadyQueriesAggregateBeforeThreshold(t *testing.T) {
	dashboard := loadDashboard(t)
	for _, title := range []string{"Ready", "Ready resources"} {
		var expr string
		for _, panel := range dashboard.Panels {
			if panel.Title != title {
				continue
			}
			for _, target := range panel.Targets {
				expr = target.Expr
			}
		}
		if expr == "" {
			t.Fatalf("panel %q has no query", title)
		}
		assertThresholdAfterMin(t, title, expr)
	}
}

func assertThresholdAfterMin(t *testing.T, title, expr string) {
	t.Helper()
	prefix := "min by (kind, namespace, name) ("
	start := strings.Index(expr, prefix)
	if start < 0 {
		t.Fatalf("%s does not aggregate replicas with min by: %s", title, expr)
	}
	rest := expr[start+len(prefix):]
	closeParen := strings.Index(rest, ")")
	if closeParen < 0 {
		t.Fatalf("%s has an unbalanced min by expression: %s", title, expr)
	}
	if strings.Contains(rest[:closeParen], "== 1") {
		t.Fatalf("%s applies == 1 inside min by; divergent replicas are filtered before aggregation: %s", title, expr)
	}
	after := strings.TrimLeft(rest[closeParen+1:], ") ")
	if !strings.HasPrefix(after, "== 1") {
		t.Fatalf("%s must compare the aggregated value with == 1: %s", title, expr)
	}
}
