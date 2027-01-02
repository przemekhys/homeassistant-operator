package cli

import (
	"testing"

	hav1 "github.com/przemekhys/homeassistant-operator/api/v1"
)

func boolPtr(value bool) *bool { return &value }

func requirementByName(requirements []secretRequirement, name string) *secretRequirement {
	for i := range requirements {
		if requirements[i].Name == name {
			return &requirements[i]
		}
	}
	return nil
}

func containsKey(requirement *secretRequirement, key string) bool {
	if requirement == nil {
		return false
	}
	for _, existing := range requirement.Keys {
		if existing == key {
			return true
		}
	}
	return false
}

func TestCollectSecretRequirementsBootstrapActivation(t *testing.T) {
	home := testHome()
	home.Spec.Bootstrap = &hav1.BootstrapSpec{
		Enabled: false,
		Credentials: &hav1.BootstrapCredentials{
			SecretRef: &hav1.CredentialsSecretRef{Name: "disabled-creds"},
		},
	}
	if got := requirementByName(collectSecretRequirements(home, nil, nil).list(), "disabled-creds"); got != nil {
		t.Fatalf("disabled bootstrap must not require credentials Secret: %+v", got)
	}

	home.Spec.Bootstrap.Enabled = true
	got := requirementByName(collectSecretRequirements(home, nil, nil).list(), "disabled-creds")
	if got == nil || !containsKey(got, "username") || !containsKey(got, "password") {
		t.Fatalf("enabled bootstrap credentials requirement = %+v", got)
	}

	home = testHome()
	home.Spec.Bootstrap = &hav1.BootstrapSpec{
		Enabled: false,
		OperatorAccount: &hav1.OperatorAccountSpec{
			Mode:            "dedicated",
			TokenSecretName: "operator-token",
		},
	}
	got = requirementByName(collectSecretRequirements(home, nil, nil).list(), "operator-token")
	if got == nil || !containsKey(got, "token") {
		t.Fatalf("dedicated operator token requirement must remain: %+v", got)
	}
}

func TestCollectSecretRequirementsBootstrapTokenEvidence(t *testing.T) {
	defaultName := "home-homeassistant-api-token"

	home := testHome()
	home.Status.Bootstrap = &hav1.BootstrapStatus{Completed: true}
	if got := requirementByName(collectSecretRequirements(home, nil, nil).list(), defaultName); got != nil {
		t.Fatalf("completion alone must not add fallback token Secret requirement: %+v", got)
	}

	home.Status.Bootstrap = &hav1.BootstrapStatus{Completed: true, APITokenReady: true}
	if got := requirementByName(collectSecretRequirements(home, nil, nil).list(), defaultName); got == nil {
		t.Fatal("token readiness evidence must add the fallback token Secret requirement")
	}

	home.Status.Bootstrap = &hav1.BootstrapStatus{APITokenSecretName: "recorded-token"}
	if got := requirementByName(collectSecretRequirements(home, nil, nil).list(), "recorded-token"); got == nil {
		t.Fatal("recorded APITokenSecretName must be used when present")
	}

	home = testHome()
	home.Spec.Bootstrap = &hav1.BootstrapSpec{Enabled: true, CreateAPIToken: true}
	if got := requirementByName(collectSecretRequirements(home, nil, nil).list(), defaultName); got == nil {
		t.Fatal("active legacy bootstrap token requirement must add the fallback token Secret requirement")
	}

	home.Spec.Bootstrap.OperatorAccount = &hav1.OperatorAccountSpec{Mode: "dedicated", TokenSecretName: "dedicated-token"}
	requirements := collectSecretRequirements(home, nil, nil).list()
	if got := requirementByName(requirements, defaultName); got != nil {
		t.Fatalf("dedicated account must not add the legacy fallback token requirement: %+v", got)
	}
	if got := requirementByName(requirements, "dedicated-token"); got == nil {
		t.Fatal("dedicated token requirement was lost")
	}
}

func TestCollectSecretRequirementsExplicitTokenSecretNameOnly(t *testing.T) {
	defaultName := "home-homeassistant-api-token"
	home := testHome()
	home.Spec.Bootstrap = &hav1.BootstrapSpec{
		Enabled:            true,
		CreateAPIToken:     true,
		APITokenSecretName: "explicit-token",
	}
	requirements := collectSecretRequirements(home, nil, nil).list()
	if got := requirementByName(requirements, "explicit-token"); got == nil {
		t.Fatal("explicit apiTokenSecretName requirement missing")
	}
	if got := requirementByName(requirements, defaultName); got != nil {
		t.Fatalf("explicit apiTokenSecretName must suppress generated default: %+v", got)
	}

	home.Status.Bootstrap = &hav1.BootstrapStatus{APITokenSecretName: "recorded-token"}
	requirements = collectSecretRequirements(home, nil, nil).list()
	if got := requirementByName(requirements, "recorded-token"); got == nil {
		t.Fatal("recorded token Secret requirement missing")
	}
	if got := requirementByName(requirements, "explicit-token"); got != nil {
		t.Fatalf("doctor should check only the controller's recorded token Secret: %+v", got)
	}
	if got := requirementByName(requirements, defaultName); got != nil {
		t.Fatalf("doctor should not add an unused generated token Secret: %+v", got)
	}
}

func TestCollectSecretRequirementsDedicatedRecoveryCredentials(t *testing.T) {
	home := testHome()
	home.Spec.Bootstrap = &hav1.BootstrapSpec{
		Enabled: false,
		Credentials: &hav1.BootstrapCredentials{
			SecretRef: &hav1.CredentialsSecretRef{Name: "owner-recovery"},
		},
		OperatorAccount: &hav1.OperatorAccountSpec{
			Mode:              "dedicated",
			TokenSecretName:   "operator-token",
			RecoveryRequestID: "recovery-1",
		},
	}
	requirements := collectSecretRequirements(home, nil, nil).list()
	if got := requirementByName(requirements, "owner-recovery"); got == nil {
		t.Fatal("pending dedicated recovery must require owner credentials even when bootstrap is disabled")
	}
	if got := requirementByName(requirements, "operator-token"); got == nil {
		t.Fatal("dedicated operator token requirement missing")
	}
}

func TestCollectSecretRequirementsRecorderDefaultsAndDisabled(t *testing.T) {
	configHome := func(recorder *hav1.RecorderConfig) []hav1.HomeAssistantConfiguration {
		return []hav1.HomeAssistantConfiguration{{
			Spec: hav1.HomeAssistantConfigurationSpec{
				HomeAssistantRef: hav1.HomeAssistantReference{Name: "home"},
				Recorder:         recorder,
			},
		}}
	}

	omittedKey := &hav1.RecorderConfig{DatabaseSecretRef: &hav1.SecretKeySelector{Name: "db-secret"}}
	got := requirementByName(collectSecretRequirements(testHome(), configHome(omittedKey), nil).list(), "db-secret")
	if got == nil || !containsKey(got, "value") {
		t.Fatalf("recorder default key must be value: %+v", got)
	}

	explicit := &hav1.RecorderConfig{DatabaseSecretRef: &hav1.SecretKeySelector{Name: "db-custom", Key: "custom"}}
	got = requirementByName(collectSecretRequirements(testHome(), configHome(explicit), nil).list(), "db-custom")
	if got == nil || !containsKey(got, "custom") || containsKey(got, "value") {
		t.Fatalf("recorder explicit key = %+v", got)
	}

	disabled := &hav1.RecorderConfig{Enabled: boolPtr(false), DatabaseSecretRef: &hav1.SecretKeySelector{Name: "disabled-db"}}
	if got := requirementByName(collectSecretRequirements(testHome(), configHome(disabled), nil).list(), "disabled-db"); got != nil {
		t.Fatalf("disabled recorder must not require database Secret: %+v", got)
	}

	enabled := &hav1.RecorderConfig{Enabled: boolPtr(true), DatabaseSecretRef: &hav1.SecretKeySelector{Name: "enabled-db"}}
	if got := requirementByName(collectSecretRequirements(testHome(), configHome(enabled), nil).list(), "enabled-db"); got == nil {
		t.Fatal("enabled recorder database Secret requirement missing")
	}
}

func TestCollectSecretRequirementsLegacyTokenOverride(t *testing.T) {
	home := testHome()
	home.Spec.Bootstrap = &hav1.BootstrapSpec{
		Enabled:            true,
		APITokenSecretName: "legacy-override",
		OperatorAccount:    &hav1.OperatorAccountSpec{Mode: "legacy"},
	}
	home.Status.Bootstrap = &hav1.BootstrapStatus{APITokenSecretName: "recorded-token"}
	requirements := collectSecretRequirements(home, nil, nil).list()
	if got := requirementByName(requirements, "legacy-override"); got == nil {
		t.Fatal("legacy operator account with explicit apiTokenSecretName must use that override")
	}
	if got := requirementByName(requirements, "recorded-token"); got != nil {
		t.Fatalf("legacy override must replace recorded status Secret requirement: %+v", got)
	}
}

func TestCollectSecretRequirementsDedicatedRecoveryConsumed(t *testing.T) {
	home := testHome()
	home.Spec.Bootstrap = &hav1.BootstrapSpec{
		Enabled: false,
		Credentials: &hav1.BootstrapCredentials{
			SecretRef: &hav1.CredentialsSecretRef{Name: "owner-recovery"},
		},
		OperatorAccount: &hav1.OperatorAccountSpec{
			Mode:              "dedicated",
			TokenSecretName:   "operator-token",
			RecoveryRequestID: "recovery-1",
		},
	}
	home.Status.Bootstrap = &hav1.BootstrapStatus{
		OperatorAccount: &hav1.OperatorAccountStatus{
			LastRecoveryRequestID: "recovery-1",
			RecoveryResult:        "Succeeded",
		},
	}
	requirements := collectSecretRequirements(home, nil, nil).list()
	if got := requirementByName(requirements, "owner-recovery"); got != nil {
		t.Fatalf("already consumed recovery ID must not require owner credentials: %+v", got)
	}
	if got := requirementByName(requirements, "operator-token"); got == nil {
		t.Fatal("dedicated operator token requirement missing")
	}

	home.Spec.Bootstrap.OperatorAccount.RecoveryRequestID = "recovery-2"
	requirements = collectSecretRequirements(home, nil, nil).list()
	if got := requirementByName(requirements, "owner-recovery"); got == nil {
		t.Fatal("new recovery ID must require owner credentials")
	}
}
