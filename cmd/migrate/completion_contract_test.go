package main

import "testing"

func TestCompletionApprovalsUseExplicitStages(t *testing.T) {
	cmd := newApproveCommand()
	for _, stage := range []string{"resume", "manual-cutover"} {
		if err := cmd.Flags().Set("stage", stage); err != nil {
			t.Fatal(err)
		}
	}
	if cmd.Flags().Lookup("confirm") == nil {
		t.Fatal("completion approval lacks --confirm")
	}
}

func TestVerifyCommandContract(t *testing.T) {
	cmd := newVerifyCommand()
	for _, flag := range []string{"namespace", "name", "output", "kubeconfig", "context"} {
		if cmd.Flags().Lookup(flag) == nil {
			t.Fatalf("verify lacks --%s", flag)
		}
	}
}
