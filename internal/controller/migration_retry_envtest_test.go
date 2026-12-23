package controller

import (
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	ha "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
	"github.com/przemekhys/homeassistant-operator/internal/migration"
	"github.com/przemekhys/homeassistant-operator/internal/migrationprotocol"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

var _ = Describe("Migration retry admission", func() {
	It("records separate risk and backup approvals without changing the original dispatch", func() {
		token := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{GenerateName: "retry-token-", Namespace: "default"}, Data: map[string][]byte{"token": []byte("test-token")}}
		key := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{GenerateName: "retry-key-", Namespace: "default"}, Data: map[string][]byte{"key": []byte("test-key")}}
		Expect(k8sClient.Create(ctx, token)).To(Succeed())
		Expect(k8sClient.Create(ctx, key)).To(Succeed())
		DeferCleanup(func() { _ = k8sClient.Delete(ctx, token); _ = k8sClient.Delete(ctx, key) })
		old := &ha.HomeAssistantMigration{ObjectMeta: metav1.ObjectMeta{GenerateName: "retry-original-", Namespace: "default"}, Spec: ha.HomeAssistantMigrationSpec{
			ExecutionProtocol: "v1", SourceID: "https://source.example", SourceEndpoint: "https://source.example", ReportID: "report",
			Target: ha.MigrationTarget{Name: "target", UID: "target-uid"}, BackupScopeDigest: "sha256:" + strings.Repeat("a", 64),
			SourceWorkload:       &ha.MigrationSourceWorkload{Kind: "Deployment", Name: "source", UID: "source-uid"},
			ArchiveStorage:       &ha.MigrationArchiveStorage{PVCName: "old-archive", DescriptorName: "old-descriptor"},
			SourceTokenSecretRef: &corev1.SecretKeySelector{LocalObjectReference: corev1.LocalObjectReference{Name: token.Name}, Key: "token"},
			RecoveryKeySecretRef: &corev1.SecretKeySelector{LocalObjectReference: corev1.LocalObjectReference{Name: key.Name}, Key: "key"},
			Verification:         []ha.MigrationVerificationItem{{Kind: "TodoItems", ID: "todo.test", ExpectedDigest: "sha256:" + strings.Repeat("b", 64)}},
		}}
		Expect(k8sClient.Create(ctx, old)).To(Succeed())
		DeferCleanup(func() { _ = k8sClient.Delete(ctx, old) })
		_, err := migration.ApproveStage(ctx, k8sClient, old.Namespace, old.Name, "backup-settings-stable")
		Expect(err).NotTo(HaveOccurred())
		_, err = migration.ApproveStage(ctx, k8sClient, old.Namespace, old.Name, "backup", true)
		Expect(err).NotTo(HaveOccurred())
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(old), old)).To(Succeed())
		request, err := acceptBackupRequest(ctx, k8sClient, k8sClient, old)
		Expect(err).NotTo(HaveOccurred())
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(old), old)).To(Succeed())
		marker := ha.MigrationExecutionAttempt{Stage: "backup", RequestID: request.RequestID}
		old.Spec.ExecutionAttempts = []ha.MigrationExecutionAttempt{marker}
		old.Spec.ExecutionDispatches = []ha.MigrationExecutionAttempt{marker}
		Expect(k8sClient.Update(ctx, old)).To(Succeed())
		before := old.DeepCopy()

		next := &ha.HomeAssistantMigration{ObjectMeta: metav1.ObjectMeta{GenerateName: "retry-next-", Namespace: "default"}, Spec: *old.Spec.DeepCopy()}
		next.Spec.ExecutionRequests, next.Spec.ExecutionAttempts, next.Spec.ExecutionDispatches, next.Spec.Approvals = nil, nil, nil, nil
		next.Spec.ArchiveStorage = &ha.MigrationArchiveStorage{PVCName: "new-archive", DescriptorName: "new-descriptor"}
		Expect(k8sClient.Create(ctx, next)).To(Succeed())
		DeferCleanup(func() { _ = k8sClient.Delete(ctx, next) })
		view, err := migration.AcknowledgeBackupRetry(ctx, k8sClient, old.Namespace, old.Name, next.Name, true, true)
		Expect(err).NotTo(HaveOccurred())
		Expect(view.State).To(Equal("RiskAcknowledged"))
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(next), next)).To(Succeed())
		Expect(next.Spec.RetryOf.RequestID).To(Equal(request.RequestID))
		Expect(next.Spec.ExecutionRequests).To(BeEmpty())
		Expect(migrationprotocol.ValidateAccepted(next)).To(Succeed())
		_, err = buildMigrationRequest(ctx, k8sClient, next, "backup", migrationRequestObservation{})
		Expect(err).To(HaveOccurred())
		_, err = migration.ApproveStage(ctx, k8sClient, next.Namespace, next.Name, "backup-settings-stable")
		Expect(err).NotTo(HaveOccurred())
		_, err = migration.ApproveStage(ctx, k8sClient, next.Namespace, next.Name, "backup", true)
		Expect(err).NotTo(HaveOccurred())
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(next), next)).To(Succeed())
		second, err := acceptBackupRequest(ctx, k8sClient, k8sClient, next)
		Expect(err).NotTo(HaveOccurred())
		Expect(second.RequestID).NotTo(Equal(request.RequestID))
		Expect(second.OperationUID).NotTo(Equal(request.OperationUID))
		current := &ha.HomeAssistantMigration{}
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(old), current)).To(Succeed())
		Expect(current.Spec).To(Equal(before.Spec))
	})
})
