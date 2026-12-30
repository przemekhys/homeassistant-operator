/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package controller

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	hav1 "github.com/przemekhys/homeassistant-operator/api/v1"
	"github.com/przemekhys/homeassistant-operator/internal/haclient"
)

// This file holds the reconcile path of integrations that set spec.steps. It is
// separate from the single-step path because it follows stricter rules: only
// entries created by the operator are replaced or deleted, failed flows back off,
// and a flow whose outcome is unknown is not repeated. Changing an entry in place
// follows the same rules for every integration and also uses stepsReconcile; see
// homeassistantintegration_reconfigure.go.

const (
	// flowRetryMin is the delay after the first failed flow, and between checks
	// that do not run a flow. It doubles with every further failure up to flowRetryMax.
	flowRetryMin = 30 * time.Second
	flowRetryMax = time.Hour
	// entryRecheckInterval is how often the operator looks whether the user resolved
	// a situation in Home Assistant that it does not resolve itself.
	entryRecheckInterval = time.Minute
	// staleStatusRetry is the delay after a status write lost against a newer resource version.
	staleStatusRetry = time.Second
	// flowSubmitTimeout is long because Home Assistant sets up the new config entry
	// before it answers the last step.
	flowSubmitTimeout = 2 * time.Minute

	flowTypeCreateEntry = "create_entry"
	flowTypeAbort       = "abort"
	flowTypeForm        = "form"
	flowTypeMenu        = "menu"

	flowReasonAlreadyConfigured = "already_configured"
)

// flowKeyPattern matches the keys Home Assistant uses for errors and abort reasons.
// Integrations sometimes put free text, such as an exception, in their place.
var flowKeyPattern = regexp.MustCompile(`^[a-z0-9_]+$`)

// flowAnswer is the resolved answer to one Config Flow step.
type flowAnswer struct {
	menuOption  string
	values      map[string]interface{}
	files       []pendingFile
	fingerprint configFingerprint
}

func (a flowAnswer) hasFields() bool {
	return len(a.values) > 0 || len(a.files) > 0
}

// flowAnswers holds spec.configuration (first) and spec.steps resolved for one reconcile.
type flowAnswers struct {
	first flowAnswer
	steps map[string]flowAnswer
}

// hash returns a stable hash of the answers. Like calculateConfigHash it covers
// Secret references, not their contents. Unlike it, it tells "1" from 1.
func (a flowAnswers) hash(domain string) string {
	type hashedAnswer struct {
		MenuOption string
		Values     map[string]interface{}
		SecretRefs map[string]string
	}
	hashed := func(answer flowAnswer) hashedAnswer {
		plain := make(map[string]interface{}, len(answer.fingerprint.plainValues))
		for key := range answer.fingerprint.plainValues {
			plain[key] = answer.values[key]
		}
		return hashedAnswer{MenuOption: answer.menuOption, Values: plain, SecretRefs: answer.fingerprint.secretRefs}
	}
	steps := make(map[string]hashedAnswer, len(a.steps))
	for stepID, answer := range a.steps {
		steps[stepID] = hashed(answer)
	}
	// Map keys are marshaled in sorted order. The values were decoded from JSON or
	// are strings, so marshaling them cannot fail.
	data, _ := json.Marshal(struct {
		Domain string
		First  hashedAnswer
		Steps  map[string]hashedAnswer
	}{domain, hashed(a.first), steps})
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

// resolveSteps resolves the values of every spec.steps entry.
func (r *HomeAssistantIntegrationReconciler) resolveSteps(
	ctx context.Context, integration *hav1.HomeAssistantIntegration,
) (map[string]flowAnswer, error) {
	answers := make(map[string]flowAnswer, len(integration.Spec.Steps))
	for _, step := range integration.Spec.Steps {
		values, files, fp, err := r.resolveConfiguration(ctx, integration.Namespace, step.Configuration)
		if err != nil {
			return nil, fmt.Errorf("step %q: %w", step.StepID, err)
		}
		answer := flowAnswer{values: values, files: files, fingerprint: fp}
		if step.MenuOption != nil {
			answer.menuOption = *step.MenuOption
		}
		answers[step.StepID] = answer
	}
	return answers, nil
}

// stepsReconcile carries the inputs of one reconcile of an integration with spec.steps,
// or of one that changes its config entry in place.
type stepsReconcile struct {
	r           *HomeAssistantIntegrationReconciler
	integration *hav1.HomeAssistantIntegration
	haClient    *haclient.Client
	// submitClient is haClient with the longer limit for submitting a step.
	submitClient *haclient.Client
	token        string
	answers      flowAnswers
	configHash   string
	generation   int64

	// State of the Config Flow, once started.
	resp        *haclient.FlowResponse
	answered    map[string]bool
	uploadedIDs []string
	// submitted is set once the status records that a step may have been submitted.
	submitted bool
	// appliedBefore is the applied configuration from before that, while the entry is
	// changed in place. It is valid again if Home Assistant did not apply the change.
	appliedBefore *hav1.IntegrationAppliedConfiguration
}

func (r *HomeAssistantIntegrationReconciler) newStepsReconcile(
	integration *hav1.HomeAssistantIntegration,
	haClient *haclient.Client,
	token string,
	answers flowAnswers,
	configHash string,
) *stepsReconcile {
	submitTimeout := r.FlowSubmitTimeout
	if submitTimeout == 0 {
		submitTimeout = flowSubmitTimeout
	}
	return &stepsReconcile{
		r: r, integration: integration, haClient: haClient, token: token, answers: answers,
		submitClient: haClient.ForSlowRequests(submitTimeout),
		configHash:   configHash, generation: integration.Generation,
		answered: make(map[string]bool),
	}
}

// reconcileSteps converges an integration that sets spec.steps.
func (s *stepsReconcile) reconcileSteps(ctx context.Context) (ctrl.Result, error) {
	log := logf.FromContext(ctx)
	status := &s.integration.Status

	if status.EntryID == "" {
		if result, held, err := s.holdForLastAttempt(ctx); held {
			return result, err
		}
	}

	entries, err := s.haClient.ListConfigEntries(ctx, s.token)
	if err != nil {
		log.Error(err, "Failed to list config entries, will retry")
		return s.notReady(ctx, reasonIntegrationHANotReady,
			fmt.Sprintf("Failed to list config entries: %v", err), flowRetryMin)
	}

	if status.EntryID != "" {
		entryID := status.EntryID
		isCurrent := func(entry haclient.ConfigEntry) bool { return entry.EntryID == entryID }
		if index := slices.IndexFunc(entries, isCurrent); index < 0 {
			log.Info("Config entry no longer exists in HA", "entryID", entryID)
			// The operator may have deleted it itself without being able to record that.
			s.forgetEntry()
		} else {
			obstacle, result, err := s.updateEntry(ctx, entries[index])
			if obstacle == "" {
				return result, err
			}
			if status.EntryOrigin != hav1.IntegrationEntryCreated {
				return s.keepAdoptedEntry(ctx, obstacle)
			}
			if result, stop, err := s.removeReplacedEntry(ctx, obstacle); stop {
				return result, err
			}
			entries = slices.DeleteFunc(entries, isCurrent)
		}
	}

	candidates, err := s.unclaimedEntries(ctx, entries)
	if err != nil {
		return ctrl.Result{}, err
	}
	switch len(candidates) {
	case 0:
		return s.runFlow(ctx)
	case 1:
		return s.adopt(ctx, candidates[0])
	default:
		return s.notReady(ctx, reasonAdoptionAmbiguous, s.ambiguousMessage(len(candidates)), entryRecheckInterval)
	}
}

// matchingAttempt returns the recorded attempt if it was made with the current spec and Secrets.
func (s *stepsReconcile) matchingAttempt() *hav1.IntegrationFlowAttempt {
	attempt := s.integration.Status.FlowAttempt
	if attempt == nil || attempt.ConfigHash != s.configHash || attempt.ObservedGeneration != s.generation {
		return nil
	}
	return attempt
}

// currentAttempt returns the recorded attempt, or a new one after a spec or Secret change.
func (s *stepsReconcile) currentAttempt() *hav1.IntegrationFlowAttempt {
	if attempt := s.matchingAttempt(); attempt != nil {
		return attempt
	}
	attempt := &hav1.IntegrationFlowAttempt{ConfigHash: s.configHash, ObservedGeneration: s.generation}
	if old := s.integration.Status.FlowAttempt; old != nil {
		attempt.PreviousEntryRemoved = old.PreviousEntryRemoved
	}
	s.integration.Status.FlowAttempt = attempt
	return attempt
}

// holdForLastAttempt keeps reporting the last failure while it must not be retried yet.
// Status updates and Home Assistant changes also trigger reconciles, so the delay
// has to be enforced here and not only through RequeueAfter.
func (s *stepsReconcile) holdForLastAttempt(ctx context.Context) (ctrl.Result, bool, error) {
	attempt := s.matchingAttempt()
	if attempt == nil {
		return ctrl.Result{}, false, nil
	}
	var wait time.Duration
	if !attempt.OutcomeUnknown {
		if attempt.NextAttemptTime == nil {
			return ctrl.Result{}, false, nil
		}
		if wait = time.Until(attempt.NextAttemptTime.Time); wait <= 0 {
			return ctrl.Result{}, false, nil
		}
	}
	if s.integration.Status.EntryID != "" && (wait == 0 || wait > entryRecheckInterval) {
		wait = entryRecheckInterval // to notice when the user deletes the entry
	}
	s.setConditions(metav1.ConditionFalse, attempt.Reason, attempt.Message)
	result, err := s.save(ctx, ctrl.Result{RequeueAfter: wait})
	return result, true, err
}

// forgetEntry clears an entry that is gone from Home Assistant. A new attempt keeps
// that fact, so that the message of a later failure can mention it. The old attempt was
// about changing the entry.
func (s *stepsReconcile) forgetEntry() {
	status := &s.integration.Status
	status.EntryID, status.EntryOrigin, status.AppliedConfiguration, status.FlowAttempt = "", "", nil, nil
	s.currentAttempt().PreviousEntryRemoved = true
}

// removeReplacedEntry deletes the entry the operator created for an older configuration.
// The obstacle tells why the entry cannot be changed in place.
func (s *stepsReconcile) removeReplacedEntry(ctx context.Context, obstacle string) (ctrl.Result, bool, error) {
	status := &s.integration.Status
	log := logf.FromContext(ctx)
	log.Info("Configuration changed, removing old config entry",
		"entryID", status.EntryID, "oldHash", status.ConfigHash, "newHash", s.configHash)
	if err := s.haClient.RemoveConfigEntry(ctx, s.token, status.EntryID); err != nil {
		log.Error(err, "Failed to remove old config entry")
		message := fmt.Sprintf("Failed to remove old config entry: %v", err)
		s.emit(corev1.EventTypeWarning, eventIntegrationFailed, message)
		result, saveErr := s.notReady(ctx, reasonConfigFlowFailed, message, flowRetryMin)
		return result, true, saveErr
	}
	s.forgetEntry()
	// Record the removal now: a later step can fail, and the message then has to say so.
	if result, err := s.save(ctx, ctrl.Result{}); err != nil || result.RequeueAfter > 0 {
		return result, true, err
	}
	s.emit(corev1.EventTypeNormal, eventIntegrationReconfigured, replacingMessage(obstacle))
	return ctrl.Result{}, false, nil
}

// unclaimedEntries returns the domain's config entries that no other
// HomeAssistantIntegration of the same HomeAssistant holds. Ignored discoveries are
// also listed by Home Assistant as entries but configure nothing. The resources are
// read uncached: the cache can miss an entry that the previous reconcile just stored.
func (s *stepsReconcile) unclaimedEntries(
	ctx context.Context, entries []haclient.ConfigEntry,
) ([]haclient.ConfigEntry, error) {
	list := &hav1.HomeAssistantIntegrationList{}
	var reader client.Reader = s.r.Client
	if s.r.APIReader != nil {
		reader = s.r.APIReader
	}
	if err := reader.List(ctx, list, client.InNamespace(s.integration.Namespace)); err != nil {
		return nil, fmt.Errorf("failed to list HomeAssistantIntegrations: %w", err)
	}
	claimed := make(map[string]bool, len(list.Items))
	for i := range list.Items {
		other := &list.Items[i]
		if other.Name != s.integration.Name &&
			other.Spec.HomeAssistantRef.Name == s.integration.Spec.HomeAssistantRef.Name {
			claimed[other.Status.EntryID] = true
		}
	}
	var unclaimed []haclient.ConfigEntry
	for _, entry := range entries {
		if entry.Domain == s.integration.Spec.Domain && entry.Source != "ignore" && !claimed[entry.EntryID] {
			unclaimed = append(unclaimed, entry)
		}
	}
	return unclaimed, nil
}

func (s *stepsReconcile) ambiguousMessage(count int) string {
	return fmt.Sprintf("Home Assistant has %d %s config entries that no other resource manages; "+
		"the operator does not choose one to adopt. Remove the entries that are not needed",
		count, s.integration.Spec.Domain)
}

func (s *stepsReconcile) adopt(ctx context.Context, entry haclient.ConfigEntry) (ctrl.Result, error) {
	domain := s.integration.Spec.Domain
	logf.FromContext(ctx).Info("Adopting existing integration", "domain", domain, "entryID", entry.EntryID)
	s.integration.Status.EntryID = entry.EntryID
	s.integration.Status.EntryOrigin = hav1.IntegrationEntryAdopted
	s.emit(corev1.EventTypeNormal, eventIntegrationAdopted,
		fmt.Sprintf("Adopted existing %s integration (entryID: %s)", domain, entry.EntryID))
	return s.ready(ctx, reasonAlreadyConfigured, fmt.Sprintf("Adopted existing %s integration", domain))
}

// flowFailure describes why a Config Flow failed.
type flowFailure struct {
	reason  string
	message string
	// unreachable marks a request that failed because there was no connection to Home
	// Assistant or it was lost. It says nothing about the configuration and does not
	// lengthen the backoff.
	unreachable bool
	// refused marks values for an existing entry that reached Home Assistant and were
	// not applied. The entry is not replaced afterwards.
	refused bool
}

func stepFailure(format string, args ...interface{}) *flowFailure {
	return &flowFailure{reason: reasonConfigFlowFailed, message: fmt.Sprintf(format, args...)}
}

// runFlow starts a Config Flow and answers its steps until it creates an entry, aborts, or
// fails. It ends because every step is answered at most once.
func (s *stepsReconcile) runFlow(ctx context.Context) (ctrl.Result, error) {
	log := logf.FromContext(ctx)
	resp, err := s.haClient.StartConfigFlow(ctx, s.token, s.integration.Spec.Domain)
	if err != nil {
		log.Error(err, "Failed to start config flow")
		failure := stepFailure("Failed to start config flow: %v", err)
		failure.unreachable = isUnreachable(err)
		return s.fail(ctx, failure)
	}
	s.resp = resp
	for {
		switch s.resp.Type {
		case flowTypeCreateEntry:
			return s.created(ctx)
		case flowTypeAbort:
			return s.aborted(ctx)
		}
		stepID := s.resp.StepID
		payload, failure := s.answer(ctx)
		if failure != nil {
			return s.fail(ctx, failure)
		}
		if !s.submitted {
			if result, err := s.recordSubmission(ctx); err != nil || result.RequeueAfter > 0 {
				s.discardFlow(ctx)
				return result, err
			}
		}
		next, err := s.submitClient.SubmitConfigFlow(ctx, s.token, s.resp.FlowID, payload)
		if haclient.IsOutcomeUnknown(err) {
			log.Error(err, "Outcome of config flow step is unknown", "stepID", stepID)
			cleanupUploadedFiles(ctx, s.haClient, s.token, s.uploadedIDs)
			return s.outcomeUnknown(ctx, fmt.Sprintf("Config flow step %q was submitted, but its outcome is unknown (%v)", stepID, err))
		}
		if err != nil {
			log.Error(err, "Failed to submit config flow step", "stepID", stepID)
			failure := stepFailure("Failed to submit config flow step %q: %v", stepID, err)
			failure.unreachable = isUnreachable(err)
			return s.fail(ctx, failure)
		}
		s.answered[stepID] = true
		s.resp = next
	}
}

// answer builds the submission for the current step.
func (s *stepsReconcile) answer(ctx context.Context) (map[string]interface{}, *flowFailure) {
	resp := s.resp
	if s.answered[resp.StepID] {
		if formErrors := describeFormErrors(resp); formErrors != "" {
			return nil, stepFailure("Home Assistant rejected config flow step %q: %s", resp.StepID, formErrors)
		}
		return nil, stepFailure("Config flow returned to a step it had already been given an answer for%s", describeStep(resp))
	}
	answer, listed := s.answers.steps[resp.StepID]
	if len(s.answered) == 0 && s.answers.first.hasFields() {
		if listed {
			return nil, stepFailure(
				"spec.configuration and spec.steps both answer the first config flow step %q; use only one of them", resp.StepID)
		}
		answer, listed = s.answers.first, true
	}

	switch resp.Type {
	case flowTypeMenu:
		options := safeMenuOptions(resp)
		if answer.menuOption == "" {
			return nil, stepFailure("Config flow step %q is a menu and needs a spec.steps entry with menuOption (options: %s)",
				resp.StepID, options)
		}
		if names := resp.MenuOptionNames(); len(names) > 0 && !slices.Contains(names, answer.menuOption) {
			return nil, stepFailure("Config flow step %q does not offer the configured menuOption (options: %s)",
				resp.StepID, options)
		}
		return map[string]interface{}{"next_step_id": answer.menuOption}, nil
	case flowTypeForm:
		if !listed {
			if isGenericCameraUserConfirm(s.integration.Spec.Domain, resp) {
				return map[string]interface{}{"confirmed_ok": true}, nil
			}
			return nil, stepFailure("Config flow step %q is a form without a matching spec.steps entry", resp.StepID)
		}
		if answer.menuOption != "" {
			return nil, stepFailure("Config flow step %q is a form, but its spec.steps entry sets menuOption", resp.StepID)
		}
		return s.formPayload(ctx, answer)
	default:
		return nil, stepFailure("Config flow step %q has unsupported type %s", resp.StepID, safeFlowKey(resp.Type))
	}
}

func (s *stepsReconcile) formPayload(ctx context.Context, answer flowAnswer) (map[string]interface{}, *flowFailure) {
	payload := make(map[string]interface{}, len(answer.values)+len(answer.files))
	for key, value := range answer.values {
		payload[key] = value
	}
	uploaded, err := uploadFiles(ctx, s.haClient, s.token, s.resp.DataSchema, answer.files, payload)
	s.uploadedIDs = append(s.uploadedIDs, uploaded...)
	if err == nil {
		return payload, nil
	}
	failure := stepFailure("Config flow step %q: %v", s.resp.StepID, err)
	failure.reason = reasonFileUploadFailed
	failure.unreachable = isUnreachable(err)
	var fieldErr *fileFieldError
	if errors.As(err, &fieldErr) {
		failure.reason = reasonFileFieldInvalid
	}
	return nil, failure
}

// recordSubmission stores, before the first step is submitted, that the outcome of the
// flow is unknown. If the operator stops before it can store the result, the next one
// finds this record and does not repeat the flow.
func (s *stepsReconcile) recordSubmission(ctx context.Context) (ctrl.Result, error) {
	attempt := s.currentAttempt()
	attempt.OutcomeUnknown = true
	attempt.NextAttemptTime = nil
	attempt.Reason = reasonConfigFlowOutcomeUnknown
	attempt.Message = s.unknownMessage("The operator stopped while a config flow was in progress")
	result, err := s.save(ctx, ctrl.Result{})
	s.submitted = err == nil && result.RequeueAfter == 0
	return result, err
}

// created records the entry of a finished flow.
func (s *stepsReconcile) created(ctx context.Context) (ctrl.Result, error) {
	domain := s.integration.Spec.Domain
	entry, err := haclient.ParseConfigEntryResult(s.resp)
	if err != nil {
		logf.FromContext(ctx).Error(err, "Config flow created an entry without a readable entry ID")
		return s.outcomeUnknown(ctx, "Home Assistant reported a created config entry, but its ID could not be read")
	}
	logf.FromContext(ctx).Info("Integration configured via config flow", "domain", domain, "entryID", entry.EntryID)
	s.integration.Status.EntryID = entry.EntryID
	s.integration.Status.EntryOrigin = hav1.IntegrationEntryCreated
	s.emit(corev1.EventTypeNormal, eventIntegrationConfigured,
		fmt.Sprintf("Integration %s configured (entryID: %s)", domain, entry.EntryID))
	return s.ready(ctx, reasonIntegrationConfigured, fmt.Sprintf("Integration %s configured via config flow", domain))
}

// aborted handles a flow that Home Assistant ended itself.
func (s *stepsReconcile) aborted(ctx context.Context) (ctrl.Result, error) {
	if s.resp.Reason != flowReasonAlreadyConfigured {
		return s.fail(ctx, stepFailure("Config flow aborted: %s", safeFlowKey(s.resp.Reason)))
	}
	entries, err := s.haClient.ListConfigEntries(ctx, s.token)
	if err != nil {
		return s.fail(ctx, stepFailure("Config flow aborted: already_configured; failed to list config entries: %v", err))
	}
	candidates, err := s.unclaimedEntries(ctx, entries)
	if err != nil {
		return s.fail(ctx, stepFailure("Config flow aborted: already_configured; failed to look up the entries of other resources"))
	}
	switch len(candidates) {
	case 0:
		return s.fail(ctx, stepFailure(
			"Config flow aborted: already_configured, but there is no %s config entry that this resource can adopt",
			s.integration.Spec.Domain))
	case 1:
		cleanupUploadedFiles(ctx, s.haClient, s.token, s.uploadedIDs)
		return s.adopt(ctx, candidates[0])
	default:
		failure := stepFailure("Config flow aborted: already_configured. %s", s.ambiguousMessage(len(candidates)))
		failure.reason = reasonAdoptionAmbiguous
		return s.fail(ctx, failure)
	}
}

// discardFlow removes the uploaded files and aborts the flow if it is still open.
func (s *stepsReconcile) discardFlow(ctx context.Context) {
	cleanupUploadedFiles(ctx, s.haClient, s.token, s.uploadedIDs)
	if s.resp == nil || s.resp.FlowID == "" || s.resp.Type == flowTypeCreateEntry || s.resp.Type == flowTypeAbort {
		return
	}
	if err := s.haClient.AbortConfigFlow(ctx, s.token, s.resp.FlowID); err != nil {
		logf.FromContext(ctx).Info("Failed to abort config flow", "error", err.Error())
	}
}

// fail ends the flow and schedules the next one.
func (s *stepsReconcile) fail(ctx context.Context, failure *flowFailure) (ctrl.Result, error) {
	s.discardFlow(ctx)
	attempt := s.currentAttempt()
	delay := flowRetryMin
	if !failure.unreachable {
		attempt.Failures++
		delay = flowRetryDelay(attempt.Failures)
	}
	attempt.Refused = attempt.Refused || failure.refused
	if s.submitted && s.integration.Status.EntryID != "" {
		s.integration.Status.AppliedConfiguration = s.appliedBefore
	}
	message := failure.message
	if attempt.PreviousEntryRemoved {
		message += ". The previous config entry has already been removed"
	}
	next := metav1.NewTime(time.Now().Add(delay))
	attempt.OutcomeUnknown = false
	attempt.NextAttemptTime = &next
	attempt.Reason = failure.reason
	attempt.Message = message
	s.emit(corev1.EventTypeWarning, eventIntegrationFailed,
		fmt.Sprintf("Config flow for %s failed: %s", s.integration.Spec.Domain, message))
	s.setConditions(metav1.ConditionFalse, failure.reason, message)
	return s.save(ctx, ctrl.Result{RequeueAfter: delay})
}

// flowRetryDelay doubles flowRetryMin with every failure after the first, up to flowRetryMax.
func flowRetryDelay(failures int32) time.Duration {
	delay := flowRetryMin
	for ; failures > 1 && delay < flowRetryMax; failures-- {
		delay *= 2
	}
	return min(delay, flowRetryMax)
}

// outcomeUnknown stops until the spec or a Secret changes. It does not touch the flow,
// which Home Assistant may still be working on.
func (s *stepsReconcile) outcomeUnknown(ctx context.Context, what string) (ctrl.Result, error) {
	attempt := s.currentAttempt()
	attempt.OutcomeUnknown = true
	attempt.NextAttemptTime = nil
	attempt.Reason = reasonConfigFlowOutcomeUnknown
	attempt.Message = s.unknownMessage(what)
	s.emit(corev1.EventTypeWarning, eventIntegrationFailed,
		fmt.Sprintf("Config flow for %s: %s", s.integration.Spec.Domain, attempt.Message))
	s.setConditions(metav1.ConditionFalse, attempt.Reason, attempt.Message)
	return s.save(ctx, ctrl.Result{})
}

func (s *stepsReconcile) unknownMessage(what string) string {
	check := fmt.Sprintf("Home Assistant has a new %s config entry", s.integration.Spec.Domain)
	if entryID := s.integration.Status.EntryID; entryID != "" {
		check = fmt.Sprintf("config entry %s has the new configuration in Home Assistant", entryID)
	}
	message := fmt.Sprintf("%s. Check whether %s; "+
		"the operator does not continue until the spec or a referenced Secret changes", what, check)
	if s.currentAttempt().PreviousEntryRemoved {
		message += ". The previous config entry has already been removed"
	}
	return message
}

func (s *stepsReconcile) ready(ctx context.Context, reason, message string) (ctrl.Result, error) {
	s.integration.Status.ConfigHash = s.configHash
	s.integration.Status.AppliedConfiguration = s.wantedConfiguration()
	s.integration.Status.FlowAttempt = nil
	s.setConditions(metav1.ConditionTrue, reason, message)
	return s.save(ctx, ctrl.Result{})
}

// notReady reports a state that did not involve a Config Flow.
func (s *stepsReconcile) notReady(
	ctx context.Context, reason, message string, requeueAfter time.Duration,
) (ctrl.Result, error) {
	s.setConditions(metav1.ConditionFalse, reason, message)
	return s.save(ctx, ctrl.Result{RequeueAfter: requeueAfter})
}

func (s *stepsReconcile) setConditions(ready metav1.ConditionStatus, reason, message string) {
	status := &s.integration.Status
	status.ObservedGeneration = s.generation
	status.LastError = ""
	if ready != metav1.ConditionTrue {
		status.LastError = message
	}
	setReadyTransition(&status.Conditions, ready, reason, message, s.generation)
	setReconcilingTransition(&status.Conditions, isWaitingReason(reason), message, s.generation)
}

// save writes the status and returns result. Before a step is submitted the write
// carries the resource version the reconcile started from, so a reconcile that read
// an outdated status stops here instead of repeating a flow. Afterwards, or once a
// flow created an entry without asking for a step, the result has to be stored even
// if the resource changed in the meantime: the entry exists whatever the spec says
// now, and ConfigHash tells the next reconcile what it holds.
func (s *stepsReconcile) save(ctx context.Context, result ctrl.Result) (ctrl.Result, error) {
	desired := s.integration.Status.DeepCopy()
	err := s.r.Status().Update(ctx, s.integration)
	if err == nil {
		return result, nil
	}
	mustStore := s.submitted || (s.resp != nil && s.resp.Type == flowTypeCreateEntry)
	if mustStore && k8serrors.IsConflict(err) {
		err = updateStatusWithConflictRetry(ctx, s.r.Client, s.integration, -1, func() bool {
			s.integration.Status = *desired
			return true
		})
		if err == nil {
			return result, nil
		}
	} else if k8serrors.IsConflict(err) {
		return ctrl.Result{RequeueAfter: staleStatusRetry}, nil
	}
	return ctrl.Result{}, fmt.Errorf("failed to update integration status: %w", err)
}

func (s *stepsReconcile) emit(eventType, reason, message string) {
	s.r.emitEvent(s.integration, eventType, reason, message)
}

// isUnreachable reports a request that failed on the connection. A timeout does not
// count: the entries were just listed, so Home Assistant is up but the flow hangs.
func isUnreachable(err error) bool {
	var haErr *haclient.Error
	if !errors.As(err, &haErr) || haErr.Type != haclient.ErrorTypeNotReady {
		return false
	}
	var netErr net.Error
	return !errors.As(haErr.Err, &netErr) || !netErr.Timeout()
}

// safeFlowKey returns a key reported by Home Assistant, or a placeholder when it is
// not a plain key: free text can contain submitted values.
func safeFlowKey(value any) string {
	if key, ok := value.(string); ok && flowKeyPattern.MatchString(key) {
		return key
	}
	return "(text withheld)"
}

func safeMenuOptions(resp *haclient.FlowResponse) string {
	names := resp.MenuOptionNames()
	for i, name := range names {
		names[i] = safeFlowKey(name)
	}
	return strings.Join(names, ", ")
}

// describeStep renders the step ID and the form errors of a flow response for a message.
func describeStep(resp *haclient.FlowResponse) string {
	if resp.StepID == "" {
		return ""
	}
	description := fmt.Sprintf(", step %q", resp.StepID)
	if formErrors := describeFormErrors(resp); formErrors != "" {
		description += ", errors: " + formErrors
	}
	return description
}

// describeFormErrors lists the errors of a rejected form, or returns "" when there are none.
func describeFormErrors(resp *haclient.FlowResponse) string {
	formErrors := resp.FormErrors()
	fields := make([]string, 0, len(formErrors))
	for field, value := range formErrors {
		fields = append(fields, fmt.Sprintf("%s=%s", field, safeFlowKey(value)))
	}
	sort.Strings(fields)
	return strings.Join(fields, ", ")
}
