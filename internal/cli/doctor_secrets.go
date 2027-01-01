package cli

import (
	"context"
	"fmt"
	"sort"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	hav1 "github.com/przemekhys/homeassistant-operator/api/v1"
)

type secretRequirement struct {
	Name    string
	Keys    []string
	Sources []string
}

type secretRequirementSet struct {
	order  []string
	byName map[string]*secretRequirement
}

func newSecretRequirementSet() *secretRequirementSet {
	return &secretRequirementSet{byName: map[string]*secretRequirement{}}
}

func (s *secretRequirementSet) add(name string, keys []string, source string) {
	if name == "" {
		return
	}
	requirement, ok := s.byName[name]
	if !ok {
		requirement = &secretRequirement{Name: name}
		s.byName[name] = requirement
		s.order = append(s.order, name)
	}
	for _, key := range keys {
		if key == "" {
			continue
		}
		present := false
		for _, existing := range requirement.Keys {
			if existing == key {
				present = true
				break
			}
		}
		if !present {
			requirement.Keys = append(requirement.Keys, key)
		}
	}
	sourcePresent := false
	for _, existing := range requirement.Sources {
		if existing == source {
			sourcePresent = true
			break
		}
	}
	if !sourcePresent {
		requirement.Sources = append(requirement.Sources, source)
	}
}

func (s *secretRequirementSet) list() []secretRequirement {
	result := make([]secretRequirement, 0, len(s.order))
	for _, name := range s.order {
		requirement := *s.byName[name]
		sort.Strings(requirement.Keys)
		result = append(result, requirement)
	}
	return result
}

func defaultString(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}

func requirementFromSelector(set *secretRequirementSet, selector *hav1.SecretKeySelector, source string, defaultKey string) {
	if selector == nil {
		return
	}
	keys := []string{}
	if selector.Key != "" {
		keys = append(keys, selector.Key)
	} else if defaultKey != "" {
		keys = append(keys, defaultKey)
	}
	set.add(selector.Name, keys, source)
}

func collectSecretRequirements(home *hav1.HomeAssistant, configs []hav1.HomeAssistantConfiguration, secretCRs []hav1.HomeAssistantSecrets) *secretRequirementSet {
	set := newSecretRequirementSet()
	if home.Spec.SecretsFrom != nil {
		set.add(home.Spec.SecretsFrom.Name, []string{"secrets.yaml"}, "HomeAssistant spec.secretsFrom")
	}
	collectBootstrapSecretRequirements(set, home)
	collectBootstrapTokenRequirement(set, home)
	if home.Status.Backup != nil && home.Status.Backup.KeySecretRef != nil {
		ref := home.Status.Backup.KeySecretRef
		keys := []string{}
		if ref.Key != "" {
			keys = append(keys, ref.Key)
		}
		set.add(ref.Name, keys, "HomeAssistant status.backup.keySecretRef")
	}
	for i := range secretCRs {
		cr := &secretCRs[i]
		for _, ref := range cr.Spec.SecretRefs {
			set.add(ref.Name, ref.Keys, fmt.Sprintf("HomeAssistantSecrets/%s", cr.Name))
		}
	}
	for i := range configs {
		config := &configs[i]
		if config.Spec.Recorder != nil && (config.Spec.Recorder.Enabled == nil || *config.Spec.Recorder.Enabled) {
			requirementFromSelector(set, config.Spec.Recorder.DatabaseSecretRef, fmt.Sprintf("HomeAssistantConfiguration/%s spec.recorder.databaseSecretRef", config.Name), "value")
		}
		if config.Spec.MQTT != nil {
			requirementFromSelector(set, config.Spec.MQTT.PasswordRef, fmt.Sprintf("HomeAssistantConfiguration/%s spec.mqtt.passwordRef", config.Name), "password")
		}
	}
	return set
}

func collectBootstrapSecretRequirements(set *secretRequirementSet, home *hav1.HomeAssistant) {
	bootstrap := home.Spec.Bootstrap
	if bootstrap == nil {
		return
	}
	account := bootstrap.OperatorAccount
	dedicatedRecoveryPending := account != nil && account.Mode == "dedicated" &&
		account.RecoveryRequestID != "" &&
		account.RecoveryRequestID != observedRecoveryRequestID(home)
	if (bootstrap.Enabled || dedicatedRecoveryPending) && bootstrap.Credentials != nil && bootstrap.Credentials.SecretRef != nil {
		ref := bootstrap.Credentials.SecretRef
		set.add(ref.Name, []string{
			defaultString(ref.UsernameKey, "username"),
			defaultString(ref.PasswordKey, "password"),
		}, "HomeAssistant spec.bootstrap.credentials.secretRef")
	}
	if account != nil && account.Mode == "dedicated" && account.TokenSecretName != "" {
		set.add(account.TokenSecretName, []string{"token"}, "HomeAssistant spec.bootstrap.operatorAccount.tokenSecretName")
	}
}

func collectBootstrapTokenRequirement(set *secretRequirementSet, home *hav1.HomeAssistant) {
	bootstrap := home.Spec.Bootstrap
	if bootstrap != nil && bootstrap.APITokenSecretName != "" &&
		bootstrap.OperatorAccount != nil && bootstrap.OperatorAccount.Mode == "legacy" {
		set.add(bootstrap.APITokenSecretName, []string{"token"}, "HomeAssistant spec.bootstrap.apiTokenSecretName")
		return
	}
	status := home.Status.Bootstrap
	if status != nil && status.APITokenSecretName != "" {
		set.add(status.APITokenSecretName, []string{"token"}, "HomeAssistant status.bootstrap")
		return
	}
	explicitName := bootstrap != nil && bootstrap.APITokenSecretName != ""
	if (status != nil && status.APITokenReady) || activeLegacyTokenRequirement(home) || explicitName {
		source := "HomeAssistant status.bootstrap"
		if explicitName {
			source = "HomeAssistant spec.bootstrap.apiTokenSecretName"
		}
		set.add(effectiveAPITokenSecretName(home), []string{"token"}, source)
	}
}

func observedRecoveryRequestID(home *hav1.HomeAssistant) string {
	if home.Status.Bootstrap == nil || home.Status.Bootstrap.OperatorAccount == nil {
		return ""
	}
	return home.Status.Bootstrap.OperatorAccount.LastRecoveryRequestID
}

func activeLegacyTokenRequirement(home *hav1.HomeAssistant) bool {
	bootstrap := home.Spec.Bootstrap
	if bootstrap == nil || !bootstrap.Enabled || !bootstrap.CreateAPIToken {
		return false
	}
	return bootstrap.OperatorAccount == nil || bootstrap.OperatorAccount.Mode != "dedicated"
}

func effectiveAPITokenSecretName(home *hav1.HomeAssistant) string {
	if home.Spec.Bootstrap != nil && home.Spec.Bootstrap.APITokenSecretName != "" {
		return home.Spec.Bootstrap.APITokenSecretName
	}
	return home.Name + "-homeassistant-api-token"
}

func verifySecret(ctx context.Context, reader client.Reader, namespace string, requirement secretRequirement) CheckResult {
	secret := &corev1.Secret{}
	err := reader.Get(ctx, client.ObjectKey{Namespace: namespace, Name: requirement.Name}, secret)
	if err != nil {
		sources := fmt.Sprintf("referenced by %s", joinStrings(requirement.Sources))
		if apierrors.IsNotFound(err) {
			return checkProblem(
				fmt.Sprintf("required Secret %q is missing (%s)", requirement.Name, sources),
				fmt.Sprintf("Create or restore Secret %q in namespace %s or correct the reference; never paste credential values into command output", requirement.Name, namespace),
				sources,
			)
		}
		availability, reason := ClassifyError(err)
		if availability == AvailabilityForbidden {
			return checkUnknown(
				fmt.Sprintf("cannot verify Secret %q: access denied (%s)", requirement.Name, sources),
				fmt.Sprintf("Allow get on secrets/%s or have an authorized operator verify it; this check cannot confirm existence", requirement.Name),
				fmt.Sprintf("availability=%s", availability),
			)
		}
		return checkUnknown(
			fmt.Sprintf("cannot verify Secret %q: %s", requirement.Name, reason),
			fmt.Sprintf("Check cluster connectivity and read access for Secret %q, then re-run doctor", requirement.Name),
			fmt.Sprintf("availability=%s", availability),
		)
	}
	missingKeys := []string{}
	for _, key := range requirement.Keys {
		if _, ok := secret.Data[key]; !ok {
			missingKeys = append(missingKeys, key)
		}
	}
	if len(missingKeys) > 0 {
		sort.Strings(missingKeys)
		return checkProblem(
			fmt.Sprintf("Secret %q is missing required key(s): %s", requirement.Name, joinStrings(missingKeys)),
			fmt.Sprintf("Add the missing key(s) to Secret %q or fix the reference; credential values must be managed in Kubernetes, not this CLI", requirement.Name),
			fmt.Sprintf("referenced by %s", joinStrings(requirement.Sources)),
		)
	}
	return checkOK(
		fmt.Sprintf("Secret %q exists and satisfies its required key references", requirement.Name),
		fmt.Sprintf("referenced by %s (values intentionally not displayed)", joinStrings(requirement.Sources)),
	)
}

func joinStrings(values []string) string {
	result := ""
	for i, value := range values {
		if i > 0 {
			result += ", "
		}
		result += value
	}
	return result
}

func checkSecrets(ctx context.Context, api *APIClient, namespace string, home *hav1.HomeAssistant) CategoryResult {
	var checks []CheckResult
	configList := &hav1.HomeAssistantConfigurationList{}
	var configs []hav1.HomeAssistantConfiguration
	if err := api.Reader.List(ctx, configList, client.InNamespace(namespace)); err != nil {
		availability, reason := ClassifyError(err)
		checks = append(checks, checkUnknown(
			fmt.Sprintf("cannot enumerate HomeAssistantConfiguration Secret references: %s", reason),
			"Allow list on homeassistantconfigurations and re-run doctor; Secret values are never displayed",
			fmt.Sprintf("availability=%s", availability),
		))
	} else {
		for i := range configList.Items {
			item := &configList.Items[i]
			if item.Spec.HomeAssistantRef.Name == home.Name {
				configs = append(configs, *item)
			}
		}
	}
	crList := &hav1.HomeAssistantSecretsList{}
	var secretCRs []hav1.HomeAssistantSecrets
	if err := api.Reader.List(ctx, crList, client.InNamespace(namespace)); err != nil {
		availability, reason := ClassifyError(err)
		checks = append(checks, checkUnknown(
			fmt.Sprintf("cannot enumerate HomeAssistantSecrets references: %s", reason),
			"Allow list on homeassistantsecrets and re-run doctor; Secret values are never displayed",
			fmt.Sprintf("availability=%s", availability),
		))
	} else {
		for i := range crList.Items {
			item := &crList.Items[i]
			if item.Spec.HomeAssistantRef.Name == home.Name {
				secretCRs = append(secretCRs, *item)
			}
		}
	}
	if home.Spec.Bootstrap != nil {
		account := home.Spec.Bootstrap.OperatorAccount
		if account != nil && account.Mode == "dedicated" && account.TokenSecretName == "" {
			checks = append(checks, checkProblem(
				"dedicated operator account does not name a token Secret",
				"Set spec.bootstrap.operatorAccount.tokenSecretName to a Secret that can hold the operator token",
				"OperatorAccount mode=dedicated but tokenSecretName is empty",
			))
		}
	}
	requirements := collectSecretRequirements(home, configs, secretCRs)
	if len(requirements.list()) == 0 && len(checks) == 0 {
		return newCategory(CategorySecrets, []CheckResult{checkOK("no required Secret references were found")})
	}
	for _, requirement := range requirements.list() {
		checks = append(checks, verifySecret(ctx, api.Reader, namespace, requirement))
	}
	return newCategory(CategorySecrets, checks)
}

func checkConnectivity(home *hav1.HomeAssistant) CategoryResult {
	freshness := FreshnessFor(home.Generation, home.Status.ObservedGeneration)
	if freshness != FreshnessCurrent {
		return newCategory(CategoryConnectivity, []CheckResult{
			checkUnknown(
				fmt.Sprintf("HomeAssistant status is not current (%s; generation %d, observed %d)", freshness, home.Generation, home.Status.ObservedGeneration),
				"Wait for the operator to observe the current HomeAssistant generation, then re-run doctor; no live HA request was made",
			),
		})
	}
	ready := findCondition(home.Status.Conditions, "Ready")
	if ready == nil {
		return newCategory(CategoryConnectivity, []CheckResult{
			checkUnknown("Ready condition is not present; Home Assistant availability is unconfirmed", "Wait for reconciliation and inspect the HomeAssistant status"),
		})
	}
	if conditionFreshness(ready, home.Generation) != FreshnessCurrent {
		return newCategory(CategoryConnectivity, []CheckResult{
			checkUnknown("Ready condition is stale for the current generation", "Wait for the operator to refresh the condition"),
		})
	}
	switch ready.Status {
	case metav1.ConditionFalse:
		return newCategory(CategoryConnectivity, []CheckResult{
			checkProblem(
				fmt.Sprintf("Home Assistant is not available: Ready=False (%s): %s", ready.Reason, SanitizeMessage(ready.Message)),
				"Inspect the Home Assistant pod and operator status for the reported reason before retrying; this CLI will not restart or repair the pod",
				fmt.Sprintf("Ready=False reason=%s", ready.Reason),
			),
		})
	case metav1.ConditionUnknown:
		return newCategory(CategoryConnectivity, []CheckResult{
			checkUnknown(
				fmt.Sprintf("Home Assistant availability is unknown: Ready=Unknown (%s): %s", ready.Reason, SanitizeMessage(ready.Message)),
				"Wait for a current observation and inspect operator logs if the condition remains Unknown",
			),
		})
	}
	if !home.Status.Ready {
		return newCategory(CategoryConnectivity, []CheckResult{
			checkUnknown("Ready condition is True but status.ready is false (conflicting observations)", "Inspect HomeAssistant status and events before assuming API availability"),
		})
	}
	evidence := []string{fmt.Sprintf("operator observation: Ready=True (%s) and status.ready=true", ready.Reason)}
	if integrations := findCondition(home.Status.Conditions, "IntegrationsReady"); integrations != nil {
		if conditionFreshness(integrations, home.Generation) != FreshnessCurrent {
			return newCategory(CategoryConnectivity, []CheckResult{
				checkUnknown("IntegrationsReady condition is stale; connectivity/configuration evidence is unconfirmed", "Wait for the operator to refresh integration observations"),
			})
		}
		switch integrations.Status {
		case metav1.ConditionFalse:
			return newCategory(CategoryConnectivity, []CheckResult{
				checkProblem(
					fmt.Sprintf("declared integrations are not running: %s: %s", integrations.Reason, SanitizeMessage(integrations.Message)),
					"Compare HomeAssistantConfiguration with the reported missing domains and use the supported reload/restart flow; then re-run doctor",
					fmt.Sprintf("IntegrationsReady=False reason=%s", integrations.Reason),
				),
			})
		case metav1.ConditionUnknown:
			return newCategory(CategoryConnectivity, []CheckResult{
				checkUnknown(
					fmt.Sprintf("integration connectivity is unconfirmed: %s: %s", integrations.Reason, SanitizeMessage(integrations.Message)),
					"Verify the running Home Assistant pod and integration setup, then re-run doctor",
				),
			})
		}
		evidence = append(evidence, fmt.Sprintf("IntegrationsReady=True (%s)", integrations.Reason))
	}
	return newCategory(CategoryConnectivity, []CheckResult{
		checkOK("Home Assistant is reported available by current operator observations; no direct HA API request was made without existing safe access", evidence...),
	})
}
