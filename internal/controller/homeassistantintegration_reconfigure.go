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
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	hav1 "github.com/przemekhys/homeassistant-operator/api/v1"
	"github.com/przemekhys/homeassistant-operator/internal/haclient"
)

// This file changes an existing config entry in place through Home Assistant's
// reconfigure flow, for integrations with and without spec.steps. An entry is only
// replaced on clear evidence that this is not possible: the integration has no
// reconfigure flow, or its form does not fit the change. In every other case the entry
// is kept, and once values were submitted it is never replaced for that change.

const (
	flowReasonReconfigured = "reconfigure_successful"
	flowTypeExternal       = "external"
	flowTypeProgress       = "progress"
	flowTypeSection        = "expandable"

	// menuOptionField is the name under which a menuOption is recorded: the key with
	// which it is submitted. No form has this field, so changing it never fits a form.
	menuOptionField = "next_step_id"

	secretFingerprint = "secret:"
	valueFingerprint  = "hmac-sha256:"
)

// wantedConfiguration records the current spec the way status.appliedConfiguration
// stores it. Plain values can contain a password that someone did not put in a Secret,
// so they are hashed with a key that is not in the status. The API token serves as the
// key because it is random and already at hand. A new token makes the fingerprints
// differ, which is harmless while the config hash is unchanged: the record is renewed.
func (s *stepsReconcile) wantedConfiguration() *hav1.IntegrationAppliedConfiguration {
	record := &hav1.IntegrationAppliedConfiguration{ConfigHash: s.configHash}
	fingerprint := func(name string, value any) string {
		// The values were decoded from JSON or are strings, so marshaling them cannot fail.
		data, _ := json.Marshal([]any{
			"status.appliedConfiguration", s.integration.Namespace, s.integration.Name, name, value,
		})
		mac := hmac.New(sha256.New, []byte(s.token))
		mac.Write(data)
		return fmt.Sprintf("%s%x", valueFingerprint, mac.Sum(nil))
	}
	add := func(stepID string, answer flowAnswer) {
		field := func(name, fingerprint string) {
			record.Fields = append(record.Fields, hav1.IntegrationAppliedField{StepID: stepID, Name: name, Fingerprint: fingerprint})
		}
		for name := range answer.fingerprint.plainValues {
			field(name, fingerprint(name, answer.values[name]))
		}
		for name, ref := range answer.fingerprint.secretRefs {
			field(name, secretFingerprint+ref)
		}
		if answer.menuOption != "" {
			field(menuOptionField, fingerprint(menuOptionField, answer.menuOption))
		}
	}
	add("", s.answers.first)
	for stepID, answer := range s.answers.steps {
		add(stepID, answer)
	}
	slices.SortFunc(record.Fields, func(a, b hav1.IntegrationAppliedField) int {
		return cmp.Or(cmp.Compare(a.StepID, b.StepID), cmp.Compare(a.Name, b.Name))
	})
	return record
}

// configurationChange lists the field names that differ between the applied and the
// wanted configuration.
type configurationChange struct {
	changed map[string]bool // still in the spec
	removed []string        // no longer in the spec
	// uncertain is set when it is unknown which value the entry has for a field.
	uncertain bool
	// secretVersionsOnly is set when nothing but the version of referenced Secrets differs.
	secretVersionsOnly bool
}

// compareConfigurations compares by field name, because the forms that create and change
// an entry have different step IDs. Without a record every field counts as changed.
func compareConfigurations(applied, wanted *hav1.IntegrationAppliedConfiguration) configurationChange {
	change := configurationChange{changed: map[string]bool{}, secretVersionsOnly: applied != nil}
	before, after := fingerprintsByName(applied), fingerprintsByName(wanted)
	for name, old := range before {
		if slices.Contains(slices.Collect(maps.Values(old)), "") {
			change.uncertain = true
		}
		if _, ok := after[name]; !ok {
			change.removed = append(change.removed, name)
		}
	}
	slices.Sort(change.removed)
	for name, current := range after {
		old := before[name]
		oldValue, oldSingle := singleFingerprint(old)
		value, single := singleFingerprint(current)
		known := !slices.Contains(slices.Collect(maps.Values(old)), "")
		// The same value may have moved to another step.
		if len(old) > 0 && known && (maps.Equal(old, current) || (oldSingle && single && oldValue == value)) {
			continue
		}
		change.changed[name] = true
		if !oldSingle || !single || !sameSecretReference(oldValue, value) {
			change.secretVersionsOnly = false
		}
	}
	return change
}

// fingerprintsByName returns the fingerprint per step for every field name.
func fingerprintsByName(record *hav1.IntegrationAppliedConfiguration) map[string]map[string]string {
	byName := map[string]map[string]string{}
	if record == nil {
		return byName
	}
	for _, field := range record.Fields {
		if byName[field.Name] == nil {
			byName[field.Name] = map[string]string{}
		}
		byName[field.Name][field.StepID] = field.Fingerprint
	}
	return byName
}

// singleFingerprint returns the fingerprint if it is the same in all steps.
func singleFingerprint(byStep map[string]string) (string, bool) {
	distinct := slices.Compact(slices.Sorted(maps.Values(byStep)))
	if len(distinct) != 1 {
		return "", false
	}
	return distinct[0], true
}

// sameSecretReference reports whether both fingerprints are the same key of the same
// Secret (and the same file name), whatever its version.
func sameSecretReference(a, b string) bool {
	withoutVersion := func(fingerprint string) string {
		ref, isSecret := strings.CutPrefix(fingerprint, secretFingerprint)
		parts := strings.Split(ref, "/") // name, key, version and, for a file, its name
		if !isSecret || len(parts) < 3 {
			return ""
		}
		return strings.Join(slices.Delete(parts, 2, 3), "/")
	}
	reference := withoutVersion(a)
	return reference != "" && reference == withoutVersion(b)
}

// appliedRecord returns the record of the applied configuration, or nil if there is none
// that belongs to status.configHash.
func (s *stepsReconcile) appliedRecord() *hav1.IntegrationAppliedConfiguration {
	record := s.integration.Status.AppliedConfiguration
	if record == nil || record.ConfigHash != s.integration.Status.ConfigHash {
		return nil
	}
	return record
}

// updateEntry makes the existing config entry match the spec. It returns an obstacle, and
// has done nothing, if the entry can only be replaced.
func (s *stepsReconcile) updateEntry(
	ctx context.Context, entry haclient.ConfigEntry,
) (obstacle string, _ ctrl.Result, _ error) {
	status := &s.integration.Status
	record, wanted := s.appliedRecord(), s.wantedConfiguration()
	change := compareConfigurations(record, wanted)
	inSync := status.ConfigHash == s.configHash && !change.uncertain
	if !inSync {
		if result, held, err := s.holdForLastAttempt(ctx); held {
			return "", result, err
		}
		if entry.Domain != s.integration.Spec.Domain {
			// Home Assistant would run the flow of the new integration on the old entry.
			return s.cannotUpdate(ctx, "spec.domain changed")
		}
		// Values that only moved between configuration and steps change the hash, not the entry.
		inSync = record != nil && len(change.changed) == 0 && len(change.removed) == 0
	}
	switch {
	case inSync:
		result, err := s.ready(ctx, reasonIntegrationConfigured, "Integration is configured and active")
		return "", result, err
	case len(change.removed) > 0:
		return s.cannotUpdate(ctx, "removed from the spec: "+strings.Join(change.removed, ", "))
	case len(wanted.Fields) == 0:
		return s.cannotUpdate(ctx, "the spec has no fields")
	case entry.Source == "ignore":
		return s.cannotUpdate(ctx, "the entry is an ignored discovery")
	case !entry.SupportsReconfigure && configFlowLoaded(entry):
		return s.cannotUpdate(ctx, "the integration has no reconfigure flow")
	case !entry.SupportsReconfigure:
		result, err := s.fail(ctx, stepFailure("Configuration changed, but Home Assistant has not set up config entry %s "+
			"(state %s), so the operator cannot tell whether it can be changed in place", entry.EntryID, safeFlowKey(entry.State)))
		return "", result, err
	}
	return s.runReconfigureFlow(ctx, change)
}

// configFlowLoaded reports whether Home Assistant is known to have loaded the config flow
// of the entry's integration. Until then it reports that no entry of the integration
// supports reconfigure. It loads the config flow before it sets up an entry, so a setup
// that failed later is evidence too: that is the state of an entry whose host or
// password is out of date.
func configFlowLoaded(entry haclient.ConfigEntry) bool {
	switch entry.State {
	case "loaded", "setup_retry":
		return true
	case "setup_error":
		return entry.Reason != "" && entry.Reason != "Import error"
	default:
		return false
	}
}

// cannotUpdate cancels the flow and reports the obstacle to the caller, which replaces the
// entry or keeps an adopted one. Once Home Assistant received the values for this change,
// it fails instead, because the entry must not be replaced any more.
func (s *stepsReconcile) cannotUpdate(ctx context.Context, obstacle string) (string, ctrl.Result, error) {
	if attempt := s.matchingAttempt(); s.submitted || (attempt != nil && attempt.Refused) {
		result, err := s.fail(ctx, refusal("The change was submitted to Home Assistant but cannot be completed: %s. "+
			"The config entry keeps its previous configuration", obstacle))
		return "", result, err
	}
	s.discardFlow(ctx)
	s.resp, s.uploadedIDs, s.answered = nil, nil, make(map[string]bool)
	logf.FromContext(ctx).Info("Config entry cannot be changed in place",
		"entryID", s.integration.Status.EntryID, "obstacle", obstacle)
	return obstacle, ctrl.Result{}, nil
}

func replacingMessage(obstacle string) string {
	return fmt.Sprintf("Configuration changed and cannot be applied in place (%s), re-creating config entry", obstacle)
}

// keepAdoptedEntry reports a change that would need an entry to be replaced that the
// operator did not create. The attempt avoids opening the same form at every recheck.
func (s *stepsReconcile) keepAdoptedEntry(ctx context.Context, obstacle string) (ctrl.Result, error) {
	next := metav1.NewTime(time.Now().Add(flowRetryMax))
	attempt := s.currentAttempt()
	attempt.NextAttemptTime = &next
	attempt.Reason = reasonAdoptedEntryKept
	attempt.Message = fmt.Sprintf(
		"Configuration changed and cannot be applied in place (%s), but config entry %s was not created by the operator "+
			"and is left as it is. Delete it in Home Assistant to let the operator create a new one, or revert the change",
		obstacle, s.integration.Status.EntryID)
	return s.notReady(ctx, attempt.Reason, attempt.Message, entryRecheckInterval)
}

// refusal describes a change that reached Home Assistant and was not applied.
func refusal(format string, args ...any) *flowFailure {
	failure := stepFailure(format, args...)
	failure.reason = reasonReconfigureRejected
	failure.refused = true
	return failure
}

// runReconfigureFlow submits the change to the entry's reconfigure flow. The first form
// has to hold every changed field. Later forms are answered by the same rules.
func (s *stepsReconcile) runReconfigureFlow(
	ctx context.Context, change configurationChange,
) (obstacle string, _ ctrl.Result, _ error) {
	log := logf.FromContext(ctx)
	failed := func(failure *flowFailure) (string, ctrl.Result, error) {
		result, err := s.fail(ctx, failure)
		return "", result, err
	}
	status := &s.integration.Status
	// Some integrations contact the device before they show the form.
	resp, err := s.submitClient.StartReconfigureFlow(ctx, s.token, s.integration.Spec.Domain, status.EntryID)
	if err != nil {
		log.Error(err, "Failed to start reconfigure flow", "entryID", status.EntryID)
		failure := stepFailure("Failed to start reconfigure flow: %v", err)
		failure.unreachable = isUnreachable(err)
		return failed(failure)
	}
	s.resp = resp
	switch resp.Type {
	case flowTypeForm, flowTypeMenu, flowTypeExternal, flowTypeProgress, flowTypeCreateEntry:
	case flowTypeAbort:
		return failed(stepFailure("Home Assistant aborted the reconfigure flow before it asked for values: %s", safeFlowKey(resp.Reason)))
	default:
		// This says nothing about the integration, so it is no reason to replace the entry.
		return failed(stepFailure("Failed to start reconfigure flow: unexpected answer of type %s", safeFlowKey(resp.Type)))
	}

	for s.resp.Type != flowTypeAbort && s.resp.Type != flowTypeCreateEntry {
		stepID := s.resp.StepID
		if s.submitted {
			if formErrors := describeFormErrors(s.resp); formErrors != "" {
				return failed(refusal("Home Assistant rejected reconfigure step %q: %s", stepID, formErrors))
			}
		}
		answer, obstacle := s.fillForm(change.changed)
		if obstacle != "" {
			return s.cannotUpdate(ctx, obstacle)
		}
		payload, failure := s.formPayload(ctx, answer)
		if failure != nil {
			failure.refused = s.submitted
			return failed(failure)
		}
		if !s.submitted {
			s.markUncertain(change.changed)
			if result, err := s.recordSubmission(ctx); err != nil || result.RequeueAfter > 0 {
				s.discardFlow(ctx)
				return "", result, err
			}
		}
		next, err := s.submitClient.SubmitConfigFlow(ctx, s.token, s.resp.FlowID, payload)
		if haclient.IsOutcomeUnknown(err) {
			log.Error(err, "Outcome of reconfigure step is unknown", "stepID", stepID)
			cleanupUploadedFiles(ctx, s.haClient, s.token, s.uploadedIDs)
			result, err := s.outcomeUnknown(ctx, fmt.Sprintf(
				"Reconfigure step %q was submitted, but its outcome is unknown (%v)", stepID, err))
			return "", result, err
		}
		if err != nil {
			log.Error(err, "Failed to submit reconfigure step", "stepID", stepID)
			failure := refusal("Failed to submit reconfigure step %q: %v. The config entry keeps its previous configuration", stepID, err)
			if failure.unreachable = isUnreachable(err); failure.unreachable && len(s.answered) == 0 {
				failure.refused, failure.reason = false, reasonConfigFlowFailed // nothing was submitted
			}
			return failed(failure)
		}
		s.answered[stepID] = true
		s.resp = next
	}
	return s.reconfigureFinished(ctx, change)
}

// markUncertain records that the entry may hold the old or the new value of the changed
// fields, until the outcome of the submit is stored. If that never happens, not even
// reverting the spec makes the operator assume that the entry is up to date.
func (s *stepsReconcile) markUncertain(changed map[string]bool) {
	status := &s.integration.Status
	s.appliedBefore = status.AppliedConfiguration
	isChanged := func(field hav1.IntegrationAppliedField) bool { return changed[field.Name] }
	marked := &hav1.IntegrationAppliedConfiguration{ConfigHash: status.ConfigHash}
	if record := s.appliedRecord(); record != nil {
		marked.Fields = slices.DeleteFunc(slices.Clone(record.Fields), isChanged)
	}
	for _, field := range s.wantedConfiguration().Fields {
		if isChanged(field) {
			field.Fingerprint = ""
			marked.Fields = append(marked.Fields, field)
		}
	}
	status.AppliedConfiguration = marked
}

// reconfigureFinished handles a flow that Home Assistant ended after a submit.
func (s *stepsReconcile) reconfigureFinished(
	ctx context.Context, change configurationChange,
) (obstacle string, result ctrl.Result, err error) {
	entryID := s.integration.Status.EntryID
	if s.resp.Type == flowTypeCreateEntry {
		result, err = s.outcomeUnknown(ctx, "Home Assistant reported a new config entry instead of a changed one")
		return "", result, err
	}
	message := ""
	switch s.resp.Reason {
	case flowReasonReconfigured:
		message = fmt.Sprintf("Config entry %s changed in place", entryID)
	case flowReasonAlreadyConfigured:
		// Some integrations also find the entry itself. That is no failure if the operator
		// has nothing new to submit but a Secret that was saved again.
		if change.secretVersionsOnly && s.isOnlyEntry(ctx) {
			message = fmt.Sprintf("Home Assistant reports that config entry %s already has this configuration", entryID)
		}
	}
	if message == "" {
		result, err = s.fail(ctx, refusal("Home Assistant did not apply the change: %s. Config entry %s keeps its previous "+
			"configuration. If the new configuration is meant for a different device or account, delete the entry in "+
			"Home Assistant to let the operator create a new one", safeFlowKey(s.resp.Reason), entryID))
		return "", result, err
	}
	logf.FromContext(ctx).Info("Config entry changed in place", "entryID", entryID, "reason", s.resp.Reason)
	s.emit(corev1.EventTypeNormal, eventIntegrationReconfigured, message)
	result, err = s.ready(ctx, reasonIntegrationConfigured, message)
	return "", result, err
}

// isOnlyEntry reports whether Home Assistant has no other config entry of the domain.
func (s *stepsReconcile) isOnlyEntry(ctx context.Context) bool {
	entries, err := s.haClient.ListConfigEntries(ctx, s.token)
	return err == nil && !slices.ContainsFunc(entries, func(entry haclient.ConfigEntry) bool {
		return entry.Domain == s.integration.Spec.Domain && entry.EntryID != s.integration.Status.EntryID
	})
}

// fillForm answers the current reconfigure step with the values of the spec and, for other
// fields, with what Home Assistant filled in. It returns an obstacle if the step is not a
// form, cannot take one of the changed fields, or needs a value that nobody provides.
func (s *stepsReconcile) fillForm(changed map[string]bool) (answer flowAnswer, obstacle string) {
	if s.resp.Type != flowTypeForm {
		return answer, fmt.Sprintf("reconfigure step %q has type %s", s.resp.StepID, safeFlowKey(s.resp.Type))
	}
	if s.answered[s.resp.StepID] {
		return answer, fmt.Sprintf("reconfigure step %q was asked for again", s.resp.StepID)
	}
	fields := s.resp.DataSchema
	if !s.submitted {
		var missing []string
		for _, name := range slices.Sorted(maps.Keys(changed)) {
			if !slices.ContainsFunc(fields, func(field haclient.FlowField) bool { return field.Name == name }) {
				missing = append(missing, name)
			}
		}
		if len(missing) > 0 {
			return answer, "not in the reconfigure form: " + strings.Join(missing, ", ")
		}
	}

	wanted := fingerprintsByName(s.wantedConfiguration())
	answer.values = map[string]any{}
	for _, field := range fields {
		if _, inSpec := wanted[field.Name]; !inSpec {
			value := field.Prefilled()
			switch {
			case field.Type == flowTypeSection:
				return answer, fmt.Sprintf("the reconfigure form has a section %q", field.Name)
			case value != nil:
				answer.values[field.Name] = value
			case field.Required:
				return answer, fmt.Sprintf("the reconfigure form requires %q", field.Name)
			}
			continue
		}
		if _, single := singleFingerprint(wanted[field.Name]); !single {
			return answer, fmt.Sprintf("spec.steps has different values for %q", field.Name)
		}
		if changed[field.Name] && mayIgnoreValue(field) {
			return answer, fmt.Sprintf("Home Assistant may ignore a new value for %q", field.Name)
		}
		value, file := s.answers.lookup(field.Name)
		if file != nil {
			if !isFileSelector(field) {
				return answer, fmt.Sprintf("%q is not a file field in the reconfigure form", field.Name)
			}
			answer.files = append(answer.files, *file)
			continue
		}
		if field.Type == flowTypeSection && !coversSection(value, field.Schema) {
			return answer, fmt.Sprintf("the spec does not set all of section %q", field.Name)
		}
		answer.values[field.Name] = value
	}
	return answer, ""
}

// lookup returns the value or the file that the spec sets for a field in any step.
func (a flowAnswers) lookup(name string) (value any, file *pendingFile) {
	for _, answer := range append(slices.Collect(maps.Values(a.steps)), a.first) {
		if value, ok := answer.values[name]; ok {
			return value, nil
		}
		for i := range answer.files {
			if answer.files[i].fieldName == name {
				return nil, &answer.files[i]
			}
		}
	}
	return nil, nil
}

// mayIgnoreValue reports whether Home Assistant can answer with success without having
// used a value submitted for the field, because the field is hidden or read-only.
func mayIgnoreValue(field haclient.FlowField) bool {
	if field.IsConditional() || slices.ContainsFunc(field.Schema, mayIgnoreValue) {
		return true
	}
	for _, config := range field.Selector {
		if options, ok := config.(map[string]any); ok && options["read_only"] == true {
			return true
		}
	}
	return false
}

// coversSection reports whether the value sets every field of a form section.
func coversSection(value any, fields []haclient.FlowField) bool {
	section, ok := value.(map[string]any)
	return ok && !slices.ContainsFunc(fields, func(field haclient.FlowField) bool {
		_, set := section[field.Name]
		return !set
	})
}
