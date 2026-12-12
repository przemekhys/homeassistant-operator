package controller

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// The operational map is published documentation, but its inventory and metric
// names come from code. These tests are the drift guard: they fail when a
// registered controller, its metric label or an exposed metric changes without
// the reference being updated. They read files rather than the cluster, so they
// run in `make test` without envtest.
const (
	operationalMapDocPath = "docs/reference/operational-questions.md"
	operatorMainPath      = "cmd/main.go"
)

var operationalQuestionIDs = []string{
	"REC-1", "REC-2", "API-1", "API-2", "API-3", "DEG-1", "READY-1",
}

// controller-runtime metric names the reference documents. They live in an
// internal package of the dependency, so they cannot be imported here; re-check
// this list when controller-runtime is upgraded.
var controllerRuntimeMetrics = []string{
	"controller_runtime_reconcile_total",
	"controller_runtime_reconcile_errors_total",
	"controller_runtime_terminal_reconcile_errors_total",
	"controller_runtime_reconcile_panics_total",
	"controller_runtime_reconcile_time_seconds",
	"controller_runtime_max_concurrent_reconciles",
	"controller_runtime_active_workers",
	"workqueue_depth",
	"workqueue_adds_total",
	"workqueue_queue_duration_seconds",
	"workqueue_work_duration_seconds",
	"workqueue_retries_total",
	"leader_election_master_status",
}

var (
	registrationPattern = regexp.MustCompile(`&controller\.([A-Za-z0-9]+?)Reconciler\{`)
	namedPattern        = regexp.MustCompile(`\.Named\("([^"]+)"\)`)
	headingLabelPattern = regexp.MustCompile("`([A-Za-z0-9]+)`")
	matrixRowPattern    = regexp.MustCompile("^\\| `([A-Za-z0-9]+)` \\|(.*)$")
	questionRowPattern  = regexp.MustCompile(`(?m)^\| (REC-1|REC-2|API-1|API-2|API-3|DEG-1|READY-1) \| ([^|]+) \|`)
	operatorMetricName  = regexp.MustCompile(`"(homeassistant_[a-z0-9_]+)"`)

	// operatorMetricNameInText matches a metric name in prose or a table cell,
	// where it is not necessarily quoted in Go string syntax.
	operatorMetricNameInText = regexp.MustCompile(`homeassistant_[a-z0-9_]+`)
)

// TestOperationalMapMatchesControllerInventory asserts that every reconciler
// registered in the operator entry point has a row in the coverage matrix, a
// section with all seven questions, and the same answer status in both places.
func TestOperationalMapMatchesControllerInventory(t *testing.T) {
	page := readRepoFile(t, operationalMapDocPath)
	labels := controllerLabelsFromCode(t)

	matrix := parseCoverageMatrix(t, page)
	sections := parseControllerSections(t, page)

	kinds := registeredReconcilerKinds(t)
	expectedLabels := map[string]string{}
	for _, kind := range kinds {
		label := labels[kind]
		if other, ok := expectedLabels[label]; ok {
			t.Fatalf("controllers %s and %s share the metric label %q", other, kind, label)
		}
		expectedLabels[label] = kind
	}
	for label := range matrix {
		if _, ok := expectedLabels[label]; !ok {
			t.Errorf("coverage matrix documents %q, which is not a registered controller", label)
		}
	}
	for label := range sections {
		if _, ok := expectedLabels[label]; !ok {
			t.Errorf("controller section documents %q, which is not a registered controller", label)
		}
	}

	for label, kind := range expectedLabels {
		t.Run(label, func(t *testing.T) {
			statuses, ok := matrix[label]
			if !ok {
				t.Fatalf("coverage matrix has no row for %q (kind %s); add it to %s", label, kind, operationalMapDocPath)
			}
			if len(statuses) != len(operationalQuestionIDs) {
				t.Fatalf("matrix row %q has %d statuses, want %d", label, len(statuses), len(operationalQuestionIDs))
			}
			for i, status := range statuses {
				if !allowedOperationalStatus(status) {
					t.Errorf("matrix row %q column %s has unknown status %q", label, operationalQuestionIDs[i], status)
				}
			}

			body, ok := sections[label]
			if !ok {
				t.Fatalf("no controller section documents %q; add a heading with the label in %s", label, operationalMapDocPath)
			}

			documented := map[string]string{}
			for _, match := range questionRowPattern.FindAllStringSubmatch(body, -1) {
				documented[match[1]] = normalizeOperationalStatus(match[2])
			}
			for i, questionID := range operationalQuestionIDs {
				status, ok := documented[questionID]
				if !ok {
					t.Errorf("section %q has no %s row", label, questionID)
					continue
				}
				if !allowedOperationalStatus(status) {
					t.Errorf("section %q row %s has unknown status %q", label, questionID, status)
				}
				if status != statuses[i] {
					t.Errorf("section %q says %s is %q, matrix says %q", label, questionID, status, statuses[i])
				}
			}
		})
	}
}

func allowedOperationalStatus(status string) bool {
	switch status {
	case "available", "partial", "gap", "not applicable":
		return true
	default:
		return false
	}
}

// TestOperationalMapListsEveryRegisteredMetric asserts that every metric the
// operator package names appears in the reference, so a rename cannot leave a
// dead metric name in the published page, and that every homeassistant_* name
// in the reference is still exposed by the code, so a removed metric cannot
// leave a false claim behind. The operator's own metric names are read from the
// package source; controller-runtime names come from a snapshot.
func TestOperationalMapListsEveryRegisteredMetric(t *testing.T) {
	page := readRepoFile(t, operationalMapDocPath)

	names := metricNamesFromOperatorSource(t)
	if len(names) == 0 {
		t.Fatal("no homeassistant_* metric names found in internal/controller; the source scan is stale")
	}
	exposed := map[string]bool{}
	for _, name := range names {
		exposed[name] = true
		if !strings.Contains(page, name) {
			t.Errorf("metric %q is exposed by the operator but missing from %s", name, operationalMapDocPath)
		}
	}
	for _, name := range metricNamesFromReference(t, page) {
		if exposed[name] {
			continue
		}
		// PromQL queries legitimately reference the generated suffixes of a
		// histogram family. They are not separate registered metrics.
		if base := canonicalHistogramMetricName(name); base != name && exposed[base] {
			continue
		}
		t.Errorf("reference names metric %q, which the operator does not expose", name)
	}

	for _, name := range controllerRuntimeMetrics {
		if !strings.Contains(page, name) {
			t.Errorf("metric %q is documented by the reference but missing from %s", name, operationalMapDocPath)
		}
	}
}

// TestOperationalMapQuestionIDsAreStable asserts that the question identifiers
// used by the review procedure are exactly the seven the reference defines.
func TestOperationalMapQuestionIDsAreStable(t *testing.T) {
	page := readRepoFile(t, operationalMapDocPath)

	questionTable := extractSection(page, "## Questions")
	if questionTable == "" {
		t.Fatalf("%s has no Questions section", operationalMapDocPath)
	}
	seen := map[string]bool{}
	for _, match := range regexp.MustCompile("`((?:REC|API|DEG|READY)-[0-9]+)`").FindAllStringSubmatch(questionTable, -1) {
		seen[match[1]] = true
	}
	for _, questionID := range operationalQuestionIDs {
		if !seen[questionID] {
			t.Errorf("question %q is not defined in the Questions table", questionID)
		}
	}
	if len(seen) != len(operationalQuestionIDs) {
		t.Errorf("Questions table defines %d identifiers, the review procedure expects %d", len(seen), len(operationalQuestionIDs))
	}

	contributing := readRepoFile(t, "docs/development/contributing.md")
	if !strings.Contains(contributing, "operational-questions.md") {
		t.Error("contributing guide does not link to the operational questions reference")
	}
}

// TestConditionObserverCoversEveryRegisteredController keeps the metric label
// set and the cache snapshot in step: a controller registered in the operator
// entry point must have its kind read by the condition observer, otherwise its
// resources silently publish no condition series.
func TestConditionObserverCoversEveryRegisteredController(t *testing.T) {
	registered := map[string]bool{}
	for _, kind := range registeredReconcilerKinds(t) {
		registered[kind] = true
	}
	observed := map[string]bool{}
	for _, source := range managedConditionSources() {
		observed[source.kind] = true
		if !registered[source.kind] {
			t.Errorf("condition observer lists %q, which is not registered in %s", source.kind, operatorMainPath)
		}
	}
	for kind := range registered {
		if !observed[kind] {
			t.Errorf("controller %q is registered but the condition observer does not read its kind", kind)
		}
	}
}

// controllerLabelsFromCode returns kind -> metric label. A reconciler without
// .Named() defaults to the lower-cased kind in controller-runtime, which is how
// the migration controller is registered.
func controllerLabelsFromCode(t *testing.T) map[string]string {
	t.Helper()

	bodies := setupWithManagerBodies(t)
	labels := map[string]string{}
	for _, kind := range registeredReconcilerKinds(t) {
		typeName := kind + "Reconciler"
		body, ok := bodies[typeName]
		if !ok {
			t.Fatalf("no SetupWithManager found for %s; update the label check if the reconciler was renamed", typeName)
		}
		label := strings.ToLower(kind)
		if match := namedPattern.FindStringSubmatch(body); match != nil {
			label = match[1]
		}
		labels[kind] = label
	}
	return labels
}

// registeredReconcilerKinds reads the actual registrations in cmd/main.go. The
// condition observer is not a reconciler and has no controller entry.
func registeredReconcilerKinds(t *testing.T) []string {
	t.Helper()

	source := readRepoFile(t, operatorMainPath)
	seen := map[string]bool{}
	var kinds []string
	for _, match := range registrationPattern.FindAllStringSubmatch(source, -1) {
		if seen[match[1]] {
			continue
		}
		seen[match[1]] = true
		kinds = append(kinds, match[1])
	}
	if len(kinds) == 0 {
		t.Fatalf("no reconciler registrations found in %s", operatorMainPath)
	}
	sort.Strings(kinds)
	return kinds
}

func setupWithManagerBodies(t *testing.T) map[string]string {
	t.Helper()

	bodies := map[string]string{}
	for _, file := range append(controllerPackageFiles(t), haclientPackageFiles(t)...) {
		source, err := os.ReadFile(file)
		if err != nil {
			t.Fatalf("read %s: %v", file, err)
		}
		pattern := regexp.MustCompile(`(?s)func \(r \*([A-Za-z0-9]+)\) SetupWithManager\([^)]*\)[^{]*\{(.*?)\n\}`)
		for _, match := range pattern.FindAllStringSubmatch(string(source), -1) {
			bodies[match[1]] = match[2]
		}
	}
	return bodies
}

func metricNamesFromOperatorSource(t *testing.T) []string {
	t.Helper()

	seen := map[string]bool{}
	var names []string
	for _, file := range append(controllerPackageFiles(t), haclientPackageFiles(t)...) {
		source, err := os.ReadFile(file)
		if err != nil {
			t.Fatalf("read %s: %v", file, err)
		}
		for _, match := range operatorMetricName.FindAllStringSubmatch(string(source), -1) {
			name := match[1]
			// haclient also contains non-metric strings such as config field
			// names that share the homeassistant_ prefix. Only the two metric
			// namespaces count here.
			if !strings.HasPrefix(name, "homeassistant_operator_") &&
				!strings.HasPrefix(name, "homeassistant_reload_") {
				continue
			}
			if seen[name] {
				continue
			}
			seen[name] = true
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names
}

// metricNamesFromReference returns every operator metric name the reference
// mentions, so the check also catches a documented metric that no longer exists.
func metricNamesFromReference(t *testing.T, page string) []string {
	t.Helper()

	seen := map[string]bool{}
	var names []string
	for _, name := range operatorMetricNameInText.FindAllString(page, -1) {
		if seen[name] {
			continue
		}
		seen[name] = true
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// canonicalHistogramMetricName maps a generated Prometheus histogram suffix
// (for example `_bucket` in a rate query) back to the registered family name.
func canonicalHistogramMetricName(name string) string {
	for _, suffix := range []string{"_bucket", "_sum", "_count"} {
		if strings.HasSuffix(name, suffix) {
			return strings.TrimSuffix(name, suffix)
		}
	}
	return name
}

// controllerPackageFiles lists the non-test Go files of this package by absolute
// path, so the checks do not depend on the test binary's working directory.
func controllerPackageFiles(t *testing.T) []string {
	t.Helper()
	return goPackageFiles(t, "controller")
}

func haclientPackageFiles(t *testing.T) []string {
	t.Helper()
	return goPackageFiles(t, "haclient")
}

func goPackageFiles(t *testing.T, pkg string) []string {
	t.Helper()

	files, err := filepath.Glob(filepath.Join(repositoryRoot(t), "internal", pkg, "*.go"))
	if err != nil {
		t.Fatalf("list %s package files: %v", pkg, err)
	}
	var production []string
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		production = append(production, file)
	}
	if len(production) == 0 {
		t.Fatalf("no Go files found in internal/%s", pkg)
	}
	return production
}

// parseCoverageMatrix returns label -> normalized statuses in question order.
func parseCoverageMatrix(t *testing.T, page string) map[string][]string {
	t.Helper()

	section := extractSection(page, "## Coverage matrix")
	if section == "" {
		t.Fatalf("%s has no Coverage matrix section", operationalMapDocPath)
	}
	matrix := map[string][]string{}
	for _, line := range strings.Split(section, "\n") {
		match := matrixRowPattern.FindStringSubmatch(line)
		if match == nil {
			continue
		}
		var statuses []string
		for _, cell := range strings.Split(strings.TrimSuffix(match[2], "|"), "|") {
			cell = strings.TrimSpace(cell)
			if cell == "" {
				continue
			}
			statuses = append(statuses, normalizeOperationalStatus(cell))
		}
		matrix[match[1]] = statuses
	}
	if len(matrix) == 0 {
		t.Fatal("coverage matrix has no rows")
	}
	return matrix
}

// parseControllerSections returns label -> section body for headings whose
// title is one or more backticked controller labels.
func parseControllerSections(t *testing.T, page string) map[string]string {
	t.Helper()

	sections := map[string]string{}
	var current []string
	flush := func() {
		if len(current) == 0 {
			return
		}
		heading := current[0]
		body := strings.Join(current[1:], "\n")
		for _, match := range headingLabelPattern.FindAllStringSubmatch(heading, -1) {
			sections[match[1]] = body
		}
		current = nil
	}

	for _, line := range strings.Split(page, "\n") {
		if strings.HasPrefix(line, "### ") {
			flush()
			current = []string{line}
			continue
		}
		if strings.HasPrefix(line, "## ") {
			flush()
			continue
		}
		if current != nil {
			current = append(current, line)
		}
	}
	flush()

	if len(sections) == 0 {
		t.Fatal("no controller sections found")
	}
	return sections
}

// extractSection returns the body of a "## " section, excluding the heading.
func extractSection(page, heading string) string {
	lines := strings.Split(page, "\n")
	start := -1
	for i, line := range lines {
		if line == heading {
			start = i + 1
			continue
		}
		if start >= 0 && strings.HasPrefix(line, "## ") {
			return strings.Join(lines[start:i], "\n")
		}
	}
	if start >= 0 {
		return strings.Join(lines[start:], "\n")
	}
	return ""
}

func normalizeOperationalStatus(status string) string {
	status = strings.ToLower(strings.TrimSpace(status))
	status = strings.ReplaceAll(status, "–", "not applicable")
	status = strings.ReplaceAll(status, "-", " ")
	status = strings.Join(strings.Fields(status), " ")
	switch status {
	case "a":
		return "available"
	case "p":
		return "partial"
	case "g":
		return "gap"
	}
	return status
}

// readRepoFile resolves a repository-relative path regardless of the working
// directory the test binary was started from.
func readRepoFile(t *testing.T, relPath string) string {
	t.Helper()

	content, err := os.ReadFile(filepath.Join(repositoryRoot(t), relPath))
	if err != nil {
		t.Fatalf("read %s: %v", relPath, err)
	}
	return string(content)
}

// repositoryRoot walks up from the working directory until it finds go.mod.
func repositoryRoot(t *testing.T) string {
	t.Helper()

	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatalf("could not find repository root above %s", dir)
		}
		dir = parent
	}
}
