package cli

import (
	"context"
	"fmt"
	"io"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	CheckOK      = "ok"
	CheckProblem = "problem"
	CheckUnknown = "unknown"

	CategoryPermissions  = "permissions"
	CategoryDependencies = "dependencies"
	CategorySecrets      = "required-secrets"
	CategoryConnectivity = "ha-connectivity"
	CategoryVersions     = "versions"
	CategoryMounts       = "mount-conflicts"
	CategoryRestore      = "restore-blockers"
)

type CheckResult struct {
	State    string   `json:"state"`
	Reason   string   `json:"reason"`
	Evidence []string `json:"evidence,omitempty"`
	NextStep string   `json:"nextStep,omitempty"`
}

type CategoryResult struct {
	Category string        `json:"category"`
	State    string        `json:"state"`
	Checks   []CheckResult `json:"checks"`
}

type DoctorReport struct {
	Context     string           `json:"context"`
	Namespace   string           `json:"namespace"`
	Home        string           `json:"home"`
	CollectedAt metav1.Time      `json:"collectedAt"`
	Categories  []CategoryResult `json:"categories"`
}

func checkOK(reason string, evidence ...string) CheckResult {
	return CheckResult{State: CheckOK, Reason: reason, Evidence: evidence}
}

func checkProblem(reason, nextStep string, evidence ...string) CheckResult {
	if nextStep == "" {
		nextStep = "Inspect the referenced observations and resolve the reported cause; this command does not apply automatic repairs."
	}
	return CheckResult{State: CheckProblem, Reason: reason, Evidence: evidence, NextStep: nextStep}
}

func checkUnknown(reason, nextStep string, evidence ...string) CheckResult {
	if nextStep == "" {
		nextStep = "Verify access and the referenced observations, then re-run doctor; do not treat an unobserved state as healthy."
	}
	return CheckResult{State: CheckUnknown, Reason: reason, Evidence: evidence, NextStep: nextStep}
}

func newCategory(category string, checks []CheckResult) CategoryResult {
	state := CheckOK
	if len(checks) == 0 {
		checks = []CheckResult{checkUnknown("no control was executed", "Verify the doctor implementation and re-run the read-only check")}
	}
	for _, check := range checks {
		if check.State == CheckProblem {
			state = CheckProblem
			break
		}
		if check.State == CheckUnknown {
			state = CheckUnknown
		}
	}
	return CategoryResult{Category: category, State: state, Checks: checks}
}

func (r *DoctorReport) ExitCode() int {
	for _, category := range r.Categories {
		if category.State != CheckOK {
			return 1
		}
	}
	return 0
}

func WriteDoctor(writer io.Writer, report *DoctorReport) error {
	w := &outputWriter{writer: writer}
	fmt.Fprintf(w, "HomeAssistant: %s/%s\n", report.Namespace, report.Home)
	fmt.Fprintf(w, "Context: %s\n", report.Context)
	fmt.Fprintf(w, "Collected: %s\n", report.CollectedAt.UTC().Format("2006-01-02T15:04:05Z"))
	fmt.Fprintln(w, "Format: read-only checks; no automatic repair or state change")
	for _, category := range report.Categories {
		fmt.Fprintf(w, "\n[%s] %s\n", category.State, category.Category)
		for _, check := range category.Checks {
			fmt.Fprintf(w, "  %s: %s\n", check.State, check.Reason)
			for _, evidence := range check.Evidence {
				fmt.Fprintf(w, "    evidence: %s\n", evidence)
			}
			if check.NextStep != "" {
				fmt.Fprintf(w, "    next step: %s\n", check.NextStep)
			}
		}
	}
	return w.err
}

func RunDoctor(ctx context.Context, api *APIClient, namespace, name, contextName string) (*DoctorReport, error) {
	if api == nil || api.Reader == nil {
		return nil, fmt.Errorf("Kubernetes read client is not configured")
	}
	home, err := readHome(ctx, api.Reader, namespace, name)
	if err != nil {
		return nil, err
	}
	report := &DoctorReport{
		Context:     contextName,
		Namespace:   namespace,
		Home:        name,
		CollectedAt: metav1.NewTime(time.Now().UTC()),
	}
	report.Categories = []CategoryResult{
		checkPermissions(ctx, api, namespace, home),
		checkDependencies(ctx, api, namespace, home),
		checkSecrets(ctx, api, namespace, home),
		checkConnectivity(home),
		checkVersions(home),
		checkMounts(home),
		checkRestore(ctx, api, namespace, home),
	}
	return report, nil
}
