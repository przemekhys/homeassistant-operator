package cli

import (
	"fmt"
	"io"
	"sort"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	hav1 "github.com/przemekhys/homeassistant-operator/api/v1"
)

type ConditionView struct {
	Type               string                 `json:"type"`
	Status             metav1.ConditionStatus `json:"status"`
	Reason             string                 `json:"reason,omitempty"`
	Message            string                 `json:"message,omitempty"`
	ObservedGeneration int64                  `json:"observedGeneration,omitempty"`
	LastTransitionTime *metav1.Time           `json:"lastTransitionTime,omitempty"`
}

type PodView struct {
	Name     string `json:"name"`
	Phase    string `json:"phase"`
	Ready    bool   `json:"ready"`
	Restarts int32  `json:"restarts"`
}

type PVCView struct {
	Name         string `json:"name"`
	Phase        string `json:"phase"`
	Capacity     string `json:"capacity,omitempty"`
	StorageClass string `json:"storageClass,omitempty"`
}

type SyncResourceView struct {
	Name               string          `json:"name"`
	Generation         int64           `json:"generation,omitempty"`
	ObservedGeneration int64           `json:"observedGeneration,omitempty"`
	Freshness          Freshness       `json:"freshness"`
	Conditions         []ConditionView `json:"conditions,omitempty"`
	LastError          string          `json:"lastError,omitempty"`
	Phase              string          `json:"phase,omitempty"`
}

type SyncKindView struct {
	Kind        string             `json:"kind"`
	Observation Observation        `json:"observation"`
	Resources   []SyncResourceView `json:"resources"`
}

type BackupLocationView struct {
	ID      string `json:"id"`
	Outcome string `json:"outcome"`
}

type BackupAttemptView struct {
	Source      string               `json:"source,omitempty"`
	RequestID   string               `json:"requestID,omitempty"`
	BackupID    string               `json:"backupID,omitempty"`
	Outcome     string               `json:"outcome,omitempty"`
	CompletedAt *metav1.Time         `json:"completedAt,omitempty"`
	Locations   []BackupLocationView `json:"locations,omitempty"`
}

type BackupRequestView struct {
	ID        string       `json:"id,omitempty"`
	Phase     string       `json:"phase,omitempty"`
	BackupID  string       `json:"backupID,omitempty"`
	ClaimedAt *metav1.Time `json:"claimedAt,omitempty"`
}

type BackupView struct {
	Observation            Observation        `json:"observation"`
	ObservedAt             *metav1.Time       `json:"observedAt,omitempty"`
	LastAttempt            *BackupAttemptView `json:"lastAttempt,omitempty"`
	LastSuccessfulBackupAt *metav1.Time       `json:"lastSuccessfulBackupAt,omitempty"`
	Request                *BackupRequestView `json:"request,omitempty"`
}

type Assessment struct {
	State    string   `json:"state"`
	Evidence []string `json:"evidence,omitempty"`
}

const (
	AssessmentReady    = "ready"
	AssessmentNotReady = "not-ready"
	AssessmentUnknown  = "unknown"
)

type StatusReport struct {
	Context            string          `json:"context"`
	Namespace          string          `json:"namespace"`
	Home               string          `json:"home"`
	CollectedAt        metav1.Time     `json:"collectedAt"`
	Generation         int64           `json:"generation,omitempty"`
	ObservedGeneration int64           `json:"observedGeneration,omitempty"`
	StatusFreshness    Freshness       `json:"statusFreshness"`
	Phase              string          `json:"phase,omitempty"`
	Ready              bool            `json:"ready"`
	Version            string          `json:"version,omitempty"`
	Conditions         []ConditionView `json:"conditions"`
	PodsObservation    Observation     `json:"podsObservation"`
	Pods               []PodView       `json:"pods"`
	PVCsObservation    Observation     `json:"pvcsObservation"`
	PVCs               []PVCView       `json:"pvcs"`
	HAAvailability     Observation     `json:"haAvailability"`
	Sync               []SyncKindView  `json:"sync"`
	Backup             BackupView      `json:"backup"`
	Readiness          ReadinessView   `json:"readiness"`
	PartialErrors      []Observation   `json:"partialErrors,omitempty"`
}

type ReadinessView struct {
	Infrastructure Assessment `json:"infrastructure"`
	Application    Assessment `json:"application"`
	Backup         Assessment `json:"backup"`
}

func (r *StatusReport) Complete() bool {
	if r.PodsObservation.Availability != AvailabilityAvailable ||
		r.PVCsObservation.Availability != AvailabilityAvailable {
		return false
	}
	for _, kind := range r.Sync {
		if kind.Observation.Availability != AvailabilityAvailable {
			return false
		}
	}
	return true
}

func (r *StatusReport) ExitCode() int {
	if !r.Complete() {
		return 1
	}
	for _, assessment := range []Assessment{r.Readiness.Infrastructure, r.Readiness.Application, r.Readiness.Backup} {
		if assessment.State != AssessmentReady {
			return 1
		}
	}
	return 0
}

func convertConditions(conditions []metav1.Condition) []ConditionView {
	views := make([]ConditionView, 0, len(conditions))
	for _, condition := range conditions {
		view := ConditionView{
			Type:               condition.Type,
			Status:             condition.Status,
			Reason:             condition.Reason,
			Message:            SanitizeMessage(condition.Message),
			ObservedGeneration: condition.ObservedGeneration,
		}
		if !condition.LastTransitionTime.IsZero() {
			time := condition.LastTransitionTime
			view.LastTransitionTime = &time
		}
		views = append(views, view)
	}
	return views
}

func podReady(pod PodView) bool {
	return pod.Phase == "Running" && pod.Ready
}

func AssessInfrastructure(podsObservation, pvcsObservation Observation, pods []PodView, pvcs []PVCView) Assessment {
	if podsObservation.Availability != AvailabilityAvailable || pvcsObservation.Availability != AvailabilityAvailable {
		evidence := []string{}
		if podsObservation.Availability != AvailabilityAvailable {
			evidence = append(evidence, fmt.Sprintf("pods: %s", podsObservation.Reason))
		}
		if pvcsObservation.Availability != AvailabilityAvailable {
			evidence = append(evidence, fmt.Sprintf("PVCs: %s", pvcsObservation.Reason))
		}
		return Assessment{State: AssessmentUnknown, Evidence: evidence}
	}
	var evidence []string
	if len(pods) == 0 {
		evidence = append(evidence, "no pods match this HomeAssistant")
	} else {
		for _, pod := range pods {
			if !podReady(pod) {
				evidence = append(evidence, fmt.Sprintf("pod %s is %s (ready=%t)", pod.Name, pod.Phase, pod.Ready))
			}
		}
	}
	if len(pvcs) == 0 {
		evidence = append(evidence, "no PVCs match this HomeAssistant")
	} else {
		for _, pvc := range pvcs {
			if pvc.Phase != "Bound" {
				evidence = append(evidence, fmt.Sprintf("PVC %s is %s", pvc.Name, pvc.Phase))
			}
		}
	}
	if len(evidence) > 0 {
		return Assessment{State: AssessmentNotReady, Evidence: evidence}
	}
	evidence = append(evidence, fmt.Sprintf("%d pod(s) running and ready", len(pods)))
	evidence = append(evidence, fmt.Sprintf("%d PVC(s) bound", len(pvcs)))
	return Assessment{State: AssessmentReady, Evidence: evidence}
}

func AssessApplication(ha *hav1.HomeAssistant, freshness Freshness) Assessment {
	if freshness != FreshnessCurrent {
		return Assessment{State: AssessmentUnknown, Evidence: []string{fmt.Sprintf("HomeAssistant status generation is %s (generation %d, observed %d)", freshness, ha.Generation, ha.Status.ObservedGeneration)}}
	}
	ready := findCondition(ha.Status.Conditions, "Ready")
	if ready == nil {
		return Assessment{State: AssessmentUnknown, Evidence: []string{"Ready condition is not present"}}
	}
	if conditionFreshness(ready, ha.Generation) != FreshnessCurrent {
		return Assessment{State: AssessmentUnknown, Evidence: []string{fmt.Sprintf("Ready condition is stale for generation %d", ha.Generation)}}
	}
	switch ready.Status {
	case metav1.ConditionFalse:
		return Assessment{State: AssessmentNotReady, Evidence: []string{fmt.Sprintf("Ready=False (%s): %s", ready.Reason, SanitizeMessage(ready.Message))}}
	case metav1.ConditionUnknown:
		return Assessment{State: AssessmentUnknown, Evidence: []string{fmt.Sprintf("Ready=Unknown (%s): %s", ready.Reason, SanitizeMessage(ready.Message))}}
	}
	if !ha.Status.Ready {
		return Assessment{State: AssessmentUnknown, Evidence: []string{"Ready condition is True but status.ready is false (conflicting observations)"}}
	}
	evidence := []string{fmt.Sprintf("Ready=True (%s): %s", ready.Reason, SanitizeMessage(ready.Message))}
	if integrations := findCondition(ha.Status.Conditions, "IntegrationsReady"); integrations != nil {
		if conditionFreshness(integrations, ha.Generation) != FreshnessCurrent {
			return Assessment{State: AssessmentUnknown, Evidence: append(evidence, "IntegrationsReady condition is stale")}
		}
		switch integrations.Status {
		case metav1.ConditionFalse:
			return Assessment{State: AssessmentNotReady, Evidence: append(evidence, fmt.Sprintf("IntegrationsReady=False (%s): %s", integrations.Reason, SanitizeMessage(integrations.Message)))}
		case metav1.ConditionUnknown:
			return Assessment{State: AssessmentUnknown, Evidence: append(evidence, fmt.Sprintf("IntegrationsReady=Unknown (%s): %s", integrations.Reason, SanitizeMessage(integrations.Message)))}
		}
		evidence = append(evidence, fmt.Sprintf("IntegrationsReady=True (%s)", integrations.Reason))
	}
	return Assessment{State: AssessmentReady, Evidence: evidence}
}

func AssessBackup(ha *hav1.HomeAssistant, freshness Freshness, observation Observation) Assessment {
	if ha.Spec.Backup == nil || !ha.Spec.Backup.Enabled {
		return Assessment{State: AssessmentNotReady, Evidence: []string{"backup is not enabled in spec.backup"}}
	}
	if freshness != FreshnessCurrent {
		return Assessment{State: AssessmentUnknown, Evidence: []string{fmt.Sprintf("HomeAssistant status generation is %s", freshness)}}
	}
	condition := findCondition(ha.Status.Conditions, "BackupObservationReady")
	if condition == nil {
		return Assessment{State: AssessmentUnknown, Evidence: []string{"BackupObservationReady condition is not present"}}
	}
	if conditionFreshness(condition, ha.Generation) != FreshnessCurrent {
		return Assessment{State: AssessmentUnknown, Evidence: []string{"BackupObservationReady condition is stale"}}
	}
	if condition.Status != metav1.ConditionTrue || condition.Reason != "Observed" {
		return Assessment{State: AssessmentUnknown, Evidence: []string{fmt.Sprintf("backup information is not currently observed (%s=%s, %s): %s", condition.Type, condition.Status, condition.Reason, SanitizeMessage(condition.Message))}}
	}
	backup := ha.Status.Backup
	if backup == nil || backup.ObservedAt == nil {
		return Assessment{State: AssessmentUnknown, Evidence: []string{"backup observation has no observedAt timestamp"}}
	}
	evidence := []string{fmt.Sprintf("backup information observed at %s", backup.ObservedAt.UTC().Format("2006-01-02T15:04:05Z"))}
	if backup.LastAttempt != nil {
		evidence = append(evidence, fmt.Sprintf("last attempt outcome is %s", backup.LastAttempt.Outcome))
		if backup.LastAttempt.Outcome == "Failed" {
			return Assessment{State: AssessmentNotReady, Evidence: evidence}
		}
		if backup.LastAttempt.Outcome == "Running" {
			return Assessment{State: AssessmentUnknown, Evidence: evidence}
		}
		if backup.LastAttempt.Outcome == "Succeeded" {
			if backup.LastSuccessfulBackupTime == nil {
				return Assessment{State: AssessmentUnknown, Evidence: append(evidence, "last successful archive timestamp is missing")}
			}
			return Assessment{State: AssessmentReady, Evidence: evidence}
		}
		evidence = append(evidence, fmt.Sprintf("last attempt outcome %q is not proof of success", backup.LastAttempt.Outcome))
		if backup.LastSuccessfulBackupTime != nil {
			evidence = append(evidence, fmt.Sprintf("last successful backup archive time is historical only: %s", backup.LastSuccessfulBackupTime.UTC().Format("2006-01-02T15:04:05Z")))
		}
		return Assessment{State: AssessmentUnknown, Evidence: evidence}
	}
	if backup.LastSuccessfulBackupTime != nil {
		evidence = append(evidence, fmt.Sprintf("last successful backup archive time is historical only (no current attempt): %s", backup.LastSuccessfulBackupTime.UTC().Format("2006-01-02T15:04:05Z")))
		return Assessment{State: AssessmentUnknown, Evidence: evidence}
	}
	evidence = append(evidence, "no successful backup evidence in the current observation")
	return Assessment{State: AssessmentUnknown, Evidence: evidence}
}

func buildBackupView(ha *hav1.HomeAssistant, observation Observation) BackupView {
	view := BackupView{Observation: observation}
	if ha.Status.Backup == nil {
		return view
	}
	backup := ha.Status.Backup
	view.ObservedAt = backup.ObservedAt
	view.LastSuccessfulBackupAt = backup.LastSuccessfulBackupTime
	if backup.LastAttempt != nil {
		attempt := &BackupAttemptView{
			Source:      backup.LastAttempt.Source,
			RequestID:   backup.LastAttempt.RequestID,
			BackupID:    backup.LastAttempt.BackupID,
			Outcome:     backup.LastAttempt.Outcome,
			CompletedAt: backup.LastAttempt.CompletedAt,
		}
		for _, location := range backup.LastAttempt.Locations {
			attempt.Locations = append(attempt.Locations, BackupLocationView{ID: location.ID, Outcome: location.Outcome})
		}
		view.LastAttempt = attempt
	}
	if backup.Request != nil {
		view.Request = &BackupRequestView{
			ID:        backup.Request.ID,
			Phase:     backup.Request.Phase,
			BackupID:  backup.Request.BackupID,
			ClaimedAt: backup.Request.ClaimedAt,
		}
	}
	return view
}

func WriteStatus(writer io.Writer, report *StatusReport) error {
	w := &outputWriter{writer: writer}
	fmt.Fprintf(w, "HomeAssistant: %s/%s\n", report.Namespace, report.Home)
	fmt.Fprintf(w, "Context: %s\n", report.Context)
	fmt.Fprintf(w, "Collected: %s\n", report.CollectedAt.UTC().Format("2006-01-02T15:04:05Z"))
	fmt.Fprintf(w, "Phase: %s | Ready: %t | Version: %s | Status generation: %s (generation %d, observed %d)\n",
		report.Phase, report.Ready, valueOrUnknown(report.Version), report.StatusFreshness, report.Generation, report.ObservedGeneration)

	fmt.Fprintln(w, "\nConditions:")
	if len(report.Conditions) == 0 {
		fmt.Fprintln(w, "  (none observed)")
	}
	for _, condition := range report.Conditions {
		fmt.Fprintf(w, "  %s=%s reason=%s message=%s", condition.Type, condition.Status, condition.Reason, condition.Message)
		if condition.ObservedGeneration > 0 {
			fmt.Fprintf(w, " observedGeneration=%d", condition.ObservedGeneration)
		}
		fmt.Fprintln(w)
	}

	fmt.Fprintf(w, "\nPods (%s", report.PodsObservation.Availability)
	if report.PodsObservation.Reason != "" {
		fmt.Fprintf(w, ": %s", report.PodsObservation.Reason)
	}
	fmt.Fprintln(w, "):")
	if len(report.Pods) == 0 {
		fmt.Fprintln(w, "  (none)")
	}
	for _, pod := range report.Pods {
		fmt.Fprintf(w, "  %s phase=%s ready=%t restarts=%d\n", pod.Name, pod.Phase, pod.Ready, pod.Restarts)
	}

	fmt.Fprintf(w, "\nPVCs (%s", report.PVCsObservation.Availability)
	if report.PVCsObservation.Reason != "" {
		fmt.Fprintf(w, ": %s", report.PVCsObservation.Reason)
	}
	fmt.Fprintln(w, "):")
	if len(report.PVCs) == 0 {
		fmt.Fprintln(w, "  (none)")
	}
	for _, pvc := range report.PVCs {
		fmt.Fprintf(w, "  %s phase=%s capacity=%s storageClass=%s\n", pvc.Name, pvc.Phase, valueOrUnknown(pvc.Capacity), valueOrUnknown(pvc.StorageClass))
	}

	fmt.Fprintf(w, "\nHome Assistant API observation: value=%s availability=%s freshness=%s",
		valueOrUnknown(report.HAAvailability.Value), report.HAAvailability.Availability, report.HAAvailability.Freshness)
	if report.HAAvailability.Reason != "" {
		fmt.Fprintf(w, " reason=%s", report.HAAvailability.Reason)
	}
	fmt.Fprintln(w)

	fmt.Fprintln(w, "\nSynchronization:")
	if len(report.Sync) == 0 {
		fmt.Fprintln(w, "  (no synchronization observations)")
	}
	for _, kind := range report.Sync {
		fmt.Fprintf(w, "  %s (%s", kind.Kind, kind.Observation.Availability)
		if kind.Observation.Reason != "" {
			fmt.Fprintf(w, ": %s", kind.Observation.Reason)
		}
		fmt.Fprintln(w, "):")
		if len(kind.Resources) == 0 {
			fmt.Fprintln(w, "    (none)")
		}
		for _, resource := range kind.Resources {
			fmt.Fprintf(w, "    %s generation=%d observedGeneration=%d freshness=%s phase=%s", resource.Name, resource.Generation, resource.ObservedGeneration, resource.Freshness, valueOrUnknown(resource.Phase))
			if resource.LastError != "" {
				fmt.Fprintf(w, " lastError=%s", resource.LastError)
			}
			fmt.Fprintln(w)
			for _, condition := range resource.Conditions {
				fmt.Fprintf(w, "      %s=%s reason=%s message=%s\n", condition.Type, condition.Status, condition.Reason, condition.Message)
			}
		}
	}

	fmt.Fprintln(w, "\nBackup observation:")
	if report.Backup.Observation.ObservedAt != nil {
		fmt.Fprintf(w, "  Observation read at: %s\n", report.Backup.Observation.ObservedAt.UTC().Format("2006-01-02T15:04:05Z"))
	}
	if report.Backup.ObservedAt == nil {
		fmt.Fprintln(w, "  Observed at: unavailable")
	} else {
		fmt.Fprintf(w, "  Observed at: %s\n", report.Backup.ObservedAt.UTC().Format("2006-01-02T15:04:05Z"))
	}
	if report.Backup.LastSuccessfulBackupAt == nil {
		fmt.Fprintln(w, "  Last successful backup archive time: not observed")
	} else {
		fmt.Fprintf(w, "  Last successful backup archive time: %s\n", report.Backup.LastSuccessfulBackupAt.UTC().Format("2006-01-02T15:04:05Z"))
	}
	if report.Backup.LastAttempt == nil {
		fmt.Fprintln(w, "  Last attempt: not observed")
	} else {
		fmt.Fprintf(w, "  Last attempt: source=%s outcome=%s backupID=%s", valueOrUnknown(report.Backup.LastAttempt.Source), valueOrUnknown(report.Backup.LastAttempt.Outcome), valueOrUnknown(report.Backup.LastAttempt.BackupID))
		if report.Backup.LastAttempt.CompletedAt != nil {
			fmt.Fprintf(w, " completedAt=%s", report.Backup.LastAttempt.CompletedAt.UTC().Format("2006-01-02T15:04:05Z"))
		}
		fmt.Fprintln(w)
		for _, location := range report.Backup.LastAttempt.Locations {
			fmt.Fprintf(w, "    location %s: %s\n", location.ID, location.Outcome)
		}
	}
	if report.Backup.Request == nil {
		fmt.Fprintln(w, "  Request: none observed")
	} else {
		fmt.Fprintf(w, "  Request: id=%s phase=%s backupID=%s\n", report.Backup.Request.ID, report.Backup.Request.Phase, valueOrUnknown(report.Backup.Request.BackupID))
	}

	fmt.Fprintln(w, "\nReadiness:")
	writeAssessment(w, "Infrastructure", report.Readiness.Infrastructure)
	writeAssessment(w, "Application", report.Readiness.Application)
	writeAssessment(w, "Backup", report.Readiness.Backup)

	if len(report.PartialErrors) > 0 {
		fmt.Fprintln(w, "\nUnavailable observations:")
		for _, observation := range report.PartialErrors {
			fmt.Fprintf(w, "  %s (%s): %s\n", observation.Source, observation.Availability, observation.Reason)
		}
	}
	return w.err
}

func writeAssessment(w io.Writer, name string, assessment Assessment) {
	fmt.Fprintf(w, "  %s: %s\n", name, assessment.State)
	for _, evidence := range assessment.Evidence {
		fmt.Fprintf(w, "    - %s\n", evidence)
	}
}

func valueOrUnknown(value string) string {
	if strings.TrimSpace(value) == "" {
		return "unknown"
	}
	return value
}

func sortPods(pods []PodView) {
	sort.Slice(pods, func(i, j int) bool { return pods[i].Name < pods[j].Name })
}

func sortPVCs(pvcs []PVCView) {
	sort.Slice(pvcs, func(i, j int) bool { return pvcs[i].Name < pvcs[j].Name })
}
