package cli

import (
	"context"
	"fmt"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	hav1 "github.com/przemekhys/homeassistant-operator/api/v1"
)

type permissionRequirement struct {
	verb     string
	group    string
	resource string
	name     string
}

func (p permissionRequirement) description() string {
	verb := p.verb
	group := p.group
	if group == "" {
		group = "core"
	}
	if p.name != "" {
		return fmt.Sprintf("%s %s/%s named %q", verb, group, p.resource, p.name)
	}
	return fmt.Sprintf("%s %s/%s", verb, group, p.resource)
}

func requiredPermissions(home string) []permissionRequirement {
	homeGroup := hav1.GroupVersion.Group
	requirements := []permissionRequirement{
		{"get", homeGroup, "homeassistants", home},
		{"list", "", "pods", ""},
		{"list", "", "persistentvolumeclaims", ""},
		{"list", homeGroup, "homeassistantconfigurations", ""},
		{"list", homeGroup, "homeassistantsecrets", ""},
		{"list", homeGroup, "homeassistantautomations", ""},
		{"list", homeGroup, "homeassistantscenes", ""},
		{"list", homeGroup, "homeassistantscripts", ""},
		{"list", homeGroup, "homeassistantintegrations", ""},
		{"list", homeGroup, "homeassistantareas", ""},
		{"list", homeGroup, "homeassistantfloors", ""},
		{"list", homeGroup, "homeassistantlabels", ""},
		{"list", homeGroup, "homeassistantcommunityrepositories", ""},
		{"list", "ha.homeassistant.io", "homeassistantmigrations", ""},
	}
	return requirements
}

func checkPermissions(ctx context.Context, api *APIClient, namespace string, home *hav1.HomeAssistant) CategoryResult {
	destinationCategory := CategoryPermissions
	if api.Auth == nil {
		return newCategory(destinationCategory, []CheckResult{
			checkUnknown("authorization review is not configured", "Verify Kubernetes client configuration and re-run doctor", "SelfSubjectAccessReview could not be queried"),
		})
	}
	var checks []CheckResult
	var allowed []string
	for _, requirement := range requiredPermissions(home.Name) {
		allowedResult, err := api.Auth.Can(ctx, requirement.verb, requirement.group, requirement.resource, namespace, requirement.name)
		if err != nil {
			availability, reason := ClassifyError(err)
			checks = append(checks, checkUnknown(
				fmt.Sprintf("cannot verify permission for %s: %s", requirement.description(), reason),
				fmt.Sprintf("Verify permission to review authorization (or grant %s), then re-run doctor", requirement.description()),
				fmt.Sprintf("authorization query availability=%s", availability),
			))
			continue
		}
		if !allowedResult {
			checks = append(checks, checkProblem(
				fmt.Sprintf("missing permission: %s", requirement.description()),
				fmt.Sprintf("Grant read access for %s or use a kubeconfig identity that has it; this CLI does not elevate privileges", requirement.description()),
				fmt.Sprintf("SelfSubjectAccessReview allowed=false for %s in namespace %s", requirement.description(), namespace),
			))
			continue
		}
		allowed = append(allowed, requirement.description())
	}
	if len(checks) == 0 {
		checks = append(checks, checkOK("all required read permissions are allowed", fmt.Sprintf("%d read/authorization checks allowed", len(allowed))))
	}
	return newCategory(destinationCategory, checks)
}

func checkDependencies(ctx context.Context, api *APIClient, namespace string, home *hav1.HomeAssistant) CategoryResult {
	list := &hav1.HomeAssistantConfigurationList{}
	if err := api.Reader.List(ctx, list, client.InNamespace(namespace)); err != nil {
		availability, reason := ClassifyError(err)
		return newCategory(CategoryDependencies, []CheckResult{
			checkUnknown(
				fmt.Sprintf("cannot inspect HomeAssistantConfiguration dependencies: %s", reason),
				"Verify read access to homeassistantconfigurations and re-run doctor",
				fmt.Sprintf("availability=%s", availability),
			),
		})
	}
	var matching []hav1.HomeAssistantConfiguration
	for i := range list.Items {
		item := &list.Items[i]
		if item.Spec.HomeAssistantRef.Name == home.Name {
			matching = append(matching, *item)
		}
	}
	if len(matching) == 0 {
		return newCategory(CategoryDependencies, []CheckResult{
			checkProblem(
				fmt.Sprintf("no HomeAssistantConfiguration references HomeAssistant %q", home.Name),
				fmt.Sprintf("Create a HomeAssistantConfiguration with spec.homeAssistantRef.name=%q, or correct the existing reference; do not modify generated resources", home.Name),
				"HomeAssistantConfiguration list was readable but returned no matching reference",
			),
		})
	}
	var checks []CheckResult
	for i := range matching {
		config := &matching[i]
		freshness := FreshnessFor(config.Generation, config.Status.ObservedGeneration)
		ready := findCondition(config.Status.Conditions, "Ready")
		if ready == nil {
			checks = append(checks, checkUnknown(
				fmt.Sprintf("HomeAssistantConfiguration %s has no Ready condition", config.Name),
				fmt.Sprintf("Inspect HomeAssistantConfiguration %s status and events; wait for a successful reconciliation", config.Name),
			))
			continue
		}
		if freshness != FreshnessCurrent || conditionFreshness(ready, config.Generation) != FreshnessCurrent {
			checks = append(checks, checkUnknown(
				fmt.Sprintf("HomeAssistantConfiguration %s status is not current (generation %d, observed %d)", config.Name, config.Generation, config.Status.ObservedGeneration),
				fmt.Sprintf("Wait for the operator to observe HomeAssistantConfiguration %s, then re-run doctor", config.Name),
			))
			continue
		}
		switch ready.Status {
		case metav1.ConditionTrue:
			checks = append(checks, checkOK(
				fmt.Sprintf("HomeAssistantConfiguration %s is ready", config.Name),
				fmt.Sprintf("Ready=True reason=%s message=%s", ready.Reason, SanitizeMessage(ready.Message)),
			))
		case metav1.ConditionFalse:
			checks = append(checks, checkProblem(
				fmt.Sprintf("HomeAssistantConfiguration %s is not ready: %s: %s", config.Name, ready.Reason, SanitizeMessage(ready.Message)),
				fmt.Sprintf("Inspect HomeAssistantConfiguration %s and fix its configuration; the operator will reconcile it without manual generated-resource changes", config.Name),
				fmt.Sprintf("Ready=False reason=%s", ready.Reason),
			))
		default:
			checks = append(checks, checkUnknown(
				fmt.Sprintf("HomeAssistantConfiguration %s readiness is unknown: %s", config.Name, ready.Reason),
				fmt.Sprintf("Inspect HomeAssistantConfiguration %s status and events, then re-run doctor", config.Name),
			))
		}
	}
	return newCategory(CategoryDependencies, checks)
}
