package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"

	"github.com/spf13/cobra"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	hav1 "github.com/przemekhys/homeassistant-operator/api/v1"
	hav1alpha1 "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
	"github.com/przemekhys/homeassistant-operator/internal/haclient"
	"github.com/przemekhys/homeassistant-operator/internal/migration"
)

var importOperation = migration.Import

func main() {
	if err := newRootCommand().Execute(); err != nil {
		reportCommandError(err)
		os.Exit(1)
	}
}

func reportCommandError(err error) {
	fmt.Fprintln(os.Stderr, err)
}

func newRootCommand() *cobra.Command {
	root := &cobra.Command{
		Use:           "ha-operator-migrate",
		Short:         "Safely scan and import an existing Home Assistant",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.AddCommand(
		newVersionCommand(), newScanCommand(), newImportCommand(), newPreflightCommand(),
		newStatusCommand(), newVerifyCommand(), newCancelCommand(), newApproveCommand(),
		newDiagnosticsCommand(), newBackupOutcomeProductionCommand(),
	)
	return root
}

func kubeOptions(cmd *cobra.Command) (string, string, error) {
	kubeconfig, err := cmd.Flags().GetString("kubeconfig")
	if err != nil {
		return "", "", err
	}
	contextName, err := cmd.Flags().GetString("context")
	if err != nil {
		return "", "", err
	}
	return kubeconfig, contextName, nil
}

func addKubeFlags(cmd *cobra.Command) {
	cmd.Flags().String("kubeconfig", "", "Path to kubeconfig file")
	cmd.Flags().String("context", "", "Kubeconfig context to use")
}

func sourceToken(
	ctx context.Context,
	kube client.Client,
	namespace, name, key string,
) (string, error) {
	secret := &corev1.Secret{}
	if err := kube.Get(ctx, client.ObjectKey{Namespace: namespace, Name: name}, secret); err != nil {
		return "", fmt.Errorf("read source token reference: %w", err)
	}
	token, ok := secret.Data[key]
	if !ok || len(token) == 0 {
		return "", fmt.Errorf("source token reference has no value")
	}
	return string(token), nil
}

func safeSourceID(raw string) (string, error) {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" ||
		parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", fmt.Errorf("source URL must be HTTPS and not contain credentials, query parameters, or fragments")
	}
	return parsed.String(), nil
}

func newScanCommand() *cobra.Command {
	var sourceURL, tokenSecret, tokenKey, namespace, targetName string
	cmd := &cobra.Command{
		Use:   "scan",
		Short: "Read a source without writing HA or Kubernetes",
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			sourceID, err := safeSourceID(sourceURL)
			if err != nil {
				return err
			}
			kubeconfig, contextName, err := kubeOptions(cmd)
			if err != nil {
				return err
			}
			kube, _, err := migrationKubeClientWithOptions(kubeconfig, contextName)
			if err != nil {
				return err
			}
			token, err := sourceToken(ctx, kube, namespace, tokenSecret, tokenKey)
			if err != nil {
				return err
			}
			target := &hav1.HomeAssistant{}
			if err := kube.Get(ctx, client.ObjectKey{Namespace: namespace, Name: targetName}, target); err != nil {
				return fmt.Errorf("read target: %w", err)
			}
			report, err := migration.Scan(
				ctx,
				haclient.NewMigrationSourceReadClient(sourceID),
				migration.ScanRequest{
					SourceID: sourceID,
					Token:    token,
					Target: migration.Target{
						Namespace: namespace,
						Name:      target.Name,
						UID:       string(target.UID),
					},
				},
			)
			if err != nil {
				return err
			}
			return json.NewEncoder(cmd.OutOrStdout()).Encode(report)
		},
	}
	cmd.Flags().StringVar(&sourceURL, "source-url", "", "Home Assistant source URL")
	cmd.Flags().
		StringVar(&tokenSecret, "source-token-secret", "", "Secret containing the source token")
	cmd.Flags().
		StringVar(&tokenKey, "source-token-key", "token", "Key in the source token Secret")
	cmd.Flags().StringVar(&namespace, "namespace", "", "Target namespace")
	cmd.Flags().StringVar(&targetName, "target", "", "Target HomeAssistant name")
	addKubeFlags(cmd)
	_ = cmd.MarkFlagRequired("source-url")
	_ = cmd.MarkFlagRequired("source-token-secret")
	_ = cmd.MarkFlagRequired("namespace")
	_ = cmd.MarkFlagRequired("target")
	return cmd
}

func newImportCommand() *cobra.Command {
	var reportPath, reportID, namespace, targetName, migrationName string
	var tokenSecret, tokenKey string
	var recoverySecret, recoveryKey string
	var executionConfig string
	var confirm bool
	cmd := &cobra.Command{
		Use:   "import",
		Short: "Create a paused migration from an approved report",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if !confirm {
				return fmt.Errorf("import requires --confirm")
			}
			contents, err := os.ReadFile(reportPath)
			if err != nil {
				return fmt.Errorf("read report: %w", err)
			}
			var report migration.Report
			if err := json.Unmarshal(contents, &report); err != nil {
				return fmt.Errorf("parse report: %w", err)
			}
			if report.Target.Namespace != namespace || report.Target.Name != targetName {
				return fmt.Errorf("report target does not match command target")
			}
			if err := report.Finalize(); err != nil {
				return err
			}
			if reportID == "" || reportID != report.ID {
				return fmt.Errorf("migration import report ID does not match report content")
			}
			if executionConfig != "" {
				if _, err := safeSourceID(report.SourceID); err != nil {
					return err
				}
			}
			kubeconfig, contextName, err := kubeOptions(cmd)
			if err != nil {
				return err
			}
			kube, scheme, err := migrationKubeClientWithOptions(kubeconfig, contextName)
			if err != nil {
				return err
			}
			var executionInput *migration.ResolvedExecutionInput
			if executionConfig != "" {
				if tokenSecret == "" {
					return fmt.Errorf("execution config requires a source token reference")
				}
				raw, err := os.ReadFile(executionConfig)
				if err != nil {
					return fmt.Errorf("read execution config: %w", err)
				}
				config, err := migration.DecodeExecutionInputBytes(raw)
				if err != nil {
					return err
				}
				token, err := sourceToken(cmd.Context(), kube, namespace, tokenSecret, tokenKey)
				if err != nil {
					return err
				}
				workload, verification, err := migration.ResolveExecutionInput(
					cmd.Context(), kube, haclient.NewMigrationSourceReadClient(report.SourceID), token, namespace, config,
				)
				if err != nil {
					return err
				}
				var targetCredential *hav1alpha1.MigrationSecretIdentity
				if config.TargetVerificationSecret != nil {
					if config.TargetVerificationSecret.Name == tokenSecret || config.TargetVerificationSecret.Name == recoverySecret {
						return fmt.Errorf("target verification credential must use a separate Secret")
					}
					targetCredential, err = migration.ReadSecretIdentity(cmd.Context(), kube, namespace, config.TargetVerificationSecret)
					if err != nil {
						return fmt.Errorf("target verification credential unavailable")
					}
				}
				executionInput = &migration.ResolvedExecutionInput{
					SourceWorkload:               workload,
					TargetVerificationCredential: targetCredential,
					ArchiveStorage: &hav1alpha1.MigrationArchiveStorage{
						PVCName: config.ArchiveStorage.PVCName, DescriptorName: config.ArchiveStorage.DescriptorName,
						StorageClassName: config.ArchiveStorage.StorageClassName,
					},
					Verification: verification,
				}
			}
			var tokenRef *corev1.SecretKeySelector
			if tokenSecret != "" {
				tokenRef = &corev1.SecretKeySelector{LocalObjectReference: corev1.LocalObjectReference{Name: tokenSecret}, Key: tokenKey}
			}
			var recoveryRef *corev1.SecretKeySelector
			if recoverySecret != "" {
				recoveryRef = &corev1.SecretKeySelector{
					LocalObjectReference: corev1.LocalObjectReference{Name: recoverySecret}, Key: recoveryKey,
				}
			}
			result, err := importOperation(
				cmd.Context(),
				kube,
				migration.ImportRequest{
					Report:               &report,
					ReportID:             reportID,
					Namespace:            namespace,
					Name:                 migrationName,
					Confirmed:            confirm,
					SourceTokenSecretRef: tokenRef,
					RecoveryKeySecretRef: recoveryRef,
					Scheme:               scheme,
					ExecutionInput:       executionInput,
				},
			)
			if err != nil {
				var partial *migration.PartialImportError
				if errors.As(err, &partial) && result != nil {
					if writeErr := json.NewEncoder(cmd.OutOrStdout()).Encode(result); writeErr != nil {
						return fmt.Errorf("write partial import result: %w", writeErr)
					}
					return fmt.Errorf("migration import is partial; inspect the operation before retrying")
				}
				return err
			}
			return json.NewEncoder(cmd.OutOrStdout()).Encode(result)
		},
	}
	cmd.Flags().StringVar(&reportPath, "report", "", "Path to the approved scan report")
	cmd.Flags().StringVar(&reportID, "report-id", "", "Approved report content ID")
	cmd.Flags().StringVar(&namespace, "namespace", "", "Target namespace")
	cmd.Flags().StringVar(&targetName, "target", "", "Target HomeAssistant name")
	cmd.Flags().StringVar(&migrationName, "name", "", "Name for HomeAssistantMigration")
	cmd.Flags().StringVar(&tokenSecret, "source-token-secret", "", "Source token Secret in the target namespace")
	cmd.Flags().StringVar(&tokenKey, "source-token-key", "token", "Key in the source token Secret")
	cmd.Flags().StringVar(&recoverySecret, "recovery-key-secret", "", "Recovery key Secret in the target namespace")
	cmd.Flags().StringVar(&recoveryKey, "recovery-key-key", "key", "Key in the recovery key Secret")
	cmd.Flags().StringVar(&executionConfig, "execution-config", "", "Path to migration-input/v1 execution configuration")
	cmd.Flags().
		BoolVar(&confirm, "confirm", false, "Acknowledge creation of the migration operation")
	addKubeFlags(cmd)
	_ = cmd.MarkFlagRequired("report")
	_ = cmd.MarkFlagRequired("report-id")
	_ = cmd.MarkFlagRequired("namespace")
	_ = cmd.MarkFlagRequired("target")
	_ = cmd.MarkFlagRequired("name")
	return cmd
}
