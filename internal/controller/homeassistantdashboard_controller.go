package controller

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/util/workqueue"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
	"sigs.k8s.io/yaml"

	hav1 "github.com/przemekhys/homeassistant-operator/api/v1"
	hav1alpha1 "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
	"github.com/przemekhys/homeassistant-operator/internal/haclient"
)

const (
	dashboardFinalizer = "ha.homeassistant.io/dashboard-finalizer"
	dashboardRetry     = 30 * time.Second

	// defaultDashboardRestartAnnotationPrefix, followed by the UID of the
	// HomeAssistantDashboard, is set on the pod template to restart Home Assistant
	// after its default dashboard was saved for the first time. It stays there, so
	// one resource never requests a second restart, also when the operator restarts.
	defaultDashboardRestartAnnotationPrefix = "ha.homeassistant.io/default-dashboard-"
)

// HomeAssistantDashboardReconciler manages storage-mode Lovelace dashboards.
type HomeAssistantDashboardReconciler struct {
	client.Client
	Scheme      *runtime.Scheme
	NewHAClient func(baseURL string) *haclient.Client
}

// +kubebuilder:rbac:groups=ha.homeassistant.io,resources=homeassistantdashboards,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=ha.homeassistant.io,resources=homeassistantdashboards/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=ha.homeassistant.io,resources=homeassistantdashboards/finalizers,verbs=update
// +kubebuilder:rbac:groups=ha.homeassistant.io,resources=homeassistants,verbs=get;list;watch
// +kubebuilder:rbac:groups=core,resources=configmaps,verbs=get;list;watch
// +kubebuilder:rbac:groups=core,resources=secrets,verbs=get;list;watch
// +kubebuilder:rbac:groups=core,resources=pods,verbs=get;list;watch
// +kubebuilder:rbac:groups=apps,resources=statefulsets,verbs=get;list;watch;update;patch

func (r *HomeAssistantDashboardReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	start := time.Now()
	result, err := r.reconcile(ctx, req)
	observeReconcile(controllerNameHomeAssistantDashboard, start, result, err)
	return result, err
}

func (r *HomeAssistantDashboardReconciler) reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	ctx, _ = reconcileLogger(ctx, "HomeAssistantDashboard", "HomeAssistantDashboard", req)
	dashboard := &hav1alpha1.HomeAssistantDashboard{}
	if err := r.Get(ctx, req.NamespacedName, dashboard); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if handled, err := removeBlockedMigrationFinalizer(ctx, r.Client, dashboard, dashboardFinalizer); handled ||
		err != nil {
		return ctrl.Result{}, err
	}
	if migrationWritesBlocked(dashboard) {
		return r.observeImportedDashboard(ctx, dashboard)
	}
	if !dashboard.DeletionTimestamp.IsZero() {
		return r.reconcileDeletion(ctx, dashboard)
	}
	if !controllerutil.ContainsFinalizer(dashboard, dashboardFinalizer) {
		controllerutil.AddFinalizer(dashboard, dashboardFinalizer)
		return ctrl.Result{}, r.Update(ctx, dashboard)
	}

	config, err := r.resolveConfig(ctx, dashboard)
	if err != nil {
		return r.failed(ctx, dashboard, "SourceInvalid", err.Error())
	}
	haRef := types.NamespacedName{Name: dashboard.Spec.HomeAssistantRef.Name, Namespace: dashboard.Namespace}
	ctx, _ = withHomeAssistant(ctx, haRef.Name)
	ha, err := getHomeAssistant(ctx, r.Client, haRef)
	if err != nil {
		if apierrors.IsNotFound(err) {
			return r.failed(ctx, dashboard, "HomeAssistantNotFound", "referenced HomeAssistant was not found")
		}
		return ctrl.Result{}, err
	}
	token, err := getAPIToken(ctx, r.Client, ha)
	if err != nil {
		return r.failed(ctx, dashboard, "TokenNotAvailable", "Home Assistant API token is not available")
	}

	path := dashboard.Spec.URLPath
	if dashboard.Spec.DefaultDashboard {
		path = "lovelace"
	}
	metadata := haclient.Dashboard{
		URLPath: path, Title: dashboard.Spec.Title, Icon: dashboard.Spec.Icon,
		ShowInSidebar: dashboard.Spec.ShowInSidebar == nil || *dashboard.Spec.ShowInSidebar,
		RequireAdmin:  dashboard.Spec.RequireAdmin != nil && *dashboard.Spec.RequireAdmin,
	}
	hash := dashboardHash(config, metadata)
	haClient := r.haClientFor(ha)
	dashboards, err := haClient.ListDashboards(ctx, token)
	if err != nil {
		return r.failed(ctx, dashboard, "HomeAssistantUnavailable", fmt.Sprintf("failed to list dashboards: %v", err))
	}
	existing, conflict := findDashboard(dashboards, dashboard.Status.DashboardID, path, dashboard.Spec.DefaultDashboard)
	if conflict {
		return r.failed(ctx, dashboard, "DashboardPathConflict", "a dashboard already exists at the requested urlPath")
	}
	if dashboard.Status.DashboardID != "" && existing == nil {
		return r.failed(ctx, dashboard, "DashboardNotFound", "managed dashboard no longer exists")
	}
	if existing == nil && dashboard.Spec.DefaultDashboard {
		return r.initializeDefaultDashboard(ctx, dashboard, haClient, token, config)
	}
	created := false
	if existing == nil {
		existing, err = haClient.CreateDashboard(ctx, token, metadata)
		if err != nil {
			return r.failed(ctx, dashboard, "DashboardWriteFailed", fmt.Sprintf("failed to create dashboard: %v", err))
		}
		dashboard.Status.DashboardID = existing.ID
		created = true
	} else if existing.Mode != haclient.DashboardModeStorage {
		return r.failed(ctx, dashboard, "DashboardNotStorageManaged", "dashboard is not storage-managed")
	} else if dashboard.Status.SourceHash != hash || existing.Title != metadata.Title {
		existing, err = haClient.UpdateDashboard(ctx, token, existing.ID, metadata)
		if err != nil {
			return r.failed(ctx, dashboard, "DashboardWriteFailed", fmt.Sprintf("failed to update dashboard: %v", err))
		}
	}
	if created {
		if err := haClient.SaveDashboardConfig(ctx, token, path, config); err != nil {
			return r.failed(ctx, dashboard, "DashboardWriteFailed", fmt.Sprintf("failed to save dashboard: %v", err))
		}
	} else {
		if reason, err := syncDashboardConfig(ctx, haClient, token, path, config); err != nil {
			return r.failed(ctx, dashboard, reason, err.Error())
		}
	}
	evaluatedGeneration := dashboard.Generation
	dashboard.Status.DashboardID = existing.ID
	dashboard.Status.URLPath = path
	dashboard.Status.SourceHash = hash
	dashboard.Status.LastError = ""
	dashboard.Status.ObservedGeneration = evaluatedGeneration
	setReadyTransition(&dashboard.Status.Conditions, metav1.ConditionTrue,
		"DashboardConfigured", "Dashboard is configured", evaluatedGeneration)
	setReconcilingTransition(&dashboard.Status.Conditions, false,
		"Dashboard is configured", evaluatedGeneration)
	desired := dashboard.Status.DeepCopy()
	return ctrl.Result{}, updateStatusWithConflictRetry(ctx, r.Client, dashboard, evaluatedGeneration, func() bool {
		dashboard.Status = *desired
		return true
	})
}

// initializeDefaultDashboard handles a default dashboard that Home Assistant does
// not list because nobody ever saved it. Home Assistant refuses to create it; it
// only lists the saved config after a restart, so save it and restart once.
func (r *HomeAssistantDashboardReconciler) initializeDefaultDashboard(
	ctx context.Context, dashboard *hav1alpha1.HomeAssistantDashboard,
	haClient *haclient.Client, token string, config json.RawMessage,
) (ctrl.Result, error) {
	haName := dashboard.Spec.HomeAssistantRef.Name
	sts := &appsv1.StatefulSet{}
	if err := r.Get(ctx, types.NamespacedName{Name: haName, Namespace: dashboard.Namespace}, sts); err != nil {
		return ctrl.Result{}, fmt.Errorf("failed to get StatefulSet: %w", err)
	}
	pod := &corev1.Pod{}
	err := r.Get(ctx, types.NamespacedName{Name: haName + "-0", Namespace: dashboard.Namespace}, pod)
	if client.IgnoreNotFound(err) != nil {
		return ctrl.Result{}, fmt.Errorf("failed to get Home Assistant pod: %w", err)
	}

	restartKey := defaultDashboardRestartAnnotationPrefix + string(dashboard.UID)
	_, requested := sts.Spec.Template.Annotations[restartKey]
	pending := defaultDashboardRestartPending(sts, pod)
	if requested || pending {
		if reason, err := syncDashboardConfig(ctx, haClient, token, "", config); err != nil {
			return r.failed(ctx, dashboard, reason, err.Error())
		}
		if requested && !pending && podIsReady(pod) {
			return r.failed(ctx, dashboard, "DashboardNotListed",
				"Home Assistant was restarted but does not list the default dashboard; this needs Home Assistant 2026.2 or newer")
		}
	} else {
		// Save first: the restart is only useful once Home Assistant has the config.
		if err := haClient.SaveDashboardConfig(ctx, token, "", config); err != nil {
			return r.failed(ctx, dashboard, "DashboardWriteFailed", fmt.Sprintf("failed to save dashboard: %v", err))
		}
		if sts.Spec.Template.Annotations == nil {
			sts.Spec.Template.Annotations = make(map[string]string)
		}
		sts.Spec.Template.Annotations[restartKey] = time.Now().UTC().Format(time.RFC3339)
		if err := r.Update(ctx, sts); err != nil {
			return ctrl.Result{}, fmt.Errorf("failed to update StatefulSet: %w", err)
		}
		logf.FromContext(ctx).Info("Default dashboard saved for the first time, restarting Home Assistant once",
			"event", "default_dashboard_restart_requested")
	}
	return r.failed(ctx, dashboard, "WaitingForHomeAssistant",
		"default dashboard is saved; waiting for Home Assistant to restart")
}

// defaultDashboardRestartPending reports whether the pod still has to be replaced
// for a restart requested by any resource. That restart also covers a config that
// is saved before it happens.
func defaultDashboardRestartPending(sts *appsv1.StatefulSet, pod *corev1.Pod) bool {
	for key := range sts.Spec.Template.Annotations {
		if _, restarted := pod.Annotations[key]; !restarted &&
			strings.HasPrefix(key, defaultDashboardRestartAnnotationPrefix) {
			return true
		}
	}
	return false
}

func podIsReady(pod *corev1.Pod) bool {
	return slices.ContainsFunc(pod.Status.Conditions, func(condition corev1.PodCondition) bool {
		return condition.Type == corev1.PodReady && condition.Status == corev1.ConditionTrue
	})
}

// syncDashboardConfig saves config when Home Assistant holds something else. On
// error it also returns the Ready reason to report.
func syncDashboardConfig(
	ctx context.Context, haClient *haclient.Client, token, path string, config json.RawMessage,
) (string, error) {
	actualConfig, err := haClient.GetDashboardConfig(ctx, token, path)
	if err != nil {
		return "HomeAssistantUnavailable", fmt.Errorf("failed to get dashboard config: %w", err)
	}
	configMatches, err := dashboardConfigsEqual(config, actualConfig)
	if err != nil {
		return "HomeAssistantUnavailable", fmt.Errorf("failed to compare dashboard config: %w", err)
	}
	if configMatches {
		return "", nil
	}
	if err := haClient.SaveDashboardConfig(ctx, token, path, config); err != nil {
		return "DashboardWriteFailed", fmt.Errorf("failed to save dashboard: %w", err)
	}
	return "", nil
}

func (r *HomeAssistantDashboardReconciler) haClientFor(ha *hav1.HomeAssistant) *haclient.Client {
	return newHAClientForHA(ha, r.NewHAClient)
}

func findDashboard(
	dashboards []haclient.Dashboard, dashboardID, path string, defaultDashboard bool,
) (*haclient.Dashboard, bool) {
	for i := range dashboards {
		if dashboardID != "" {
			if dashboards[i].ID == dashboardID {
				return &dashboards[i], false
			}
			continue
		}
		if dashboards[i].URLPath == path {
			return &dashboards[i], !defaultDashboard
		}
	}
	return nil, false
}

func (r *HomeAssistantDashboardReconciler) resolveConfig(
	ctx context.Context, dashboard *hav1alpha1.HomeAssistantDashboard,
) (json.RawMessage, error) {
	content := dashboard.Spec.Inline
	if dashboard.Spec.ConfigMapKeyRef != nil {
		cm := &corev1.ConfigMap{}
		ref := types.NamespacedName{Name: dashboard.Spec.ConfigMapKeyRef.Name, Namespace: dashboard.Namespace}
		if err := r.Get(ctx, ref, cm); err != nil {
			return nil, fmt.Errorf("failed to get ConfigMap %s: %w", ref.Name, err)
		}
		var ok bool
		content, ok = cm.Data[dashboard.Spec.ConfigMapKeyRef.Key]
		if !ok {
			return nil, fmt.Errorf("key %q not found in ConfigMap %s", dashboard.Spec.ConfigMapKeyRef.Key, cm.Name)
		}
	}
	config, err := yaml.YAMLToJSON([]byte(content))
	if err != nil {
		return nil, fmt.Errorf("invalid dashboard YAML: %w", err)
	}
	return config, nil
}

func dashboardHash(config json.RawMessage, metadata haclient.Dashboard) string {
	b, _ := json.Marshal(struct {
		Config    json.RawMessage
		Dashboard haclient.Dashboard
	}{config, metadata})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func dashboardConfigsEqual(desired, actual json.RawMessage) (bool, error) {
	var desiredValue, actualValue interface{}
	if err := json.Unmarshal(desired, &desiredValue); err != nil {
		return false, fmt.Errorf("decode desired config: %w", err)
	}
	if err := json.Unmarshal(actual, &actualValue); err != nil {
		return false, fmt.Errorf("decode actual config: %w", err)
	}
	return reflect.DeepEqual(desiredValue, actualValue), nil
}

func (r *HomeAssistantDashboardReconciler) failed(
	ctx context.Context, dashboard *hav1alpha1.HomeAssistantDashboard, reason, message string,
) (ctrl.Result, error) {
	evaluatedGeneration := dashboard.Generation
	dashboard.Status.LastError = message
	dashboard.Status.ObservedGeneration = evaluatedGeneration
	setReadyTransition(&dashboard.Status.Conditions,
		metav1.ConditionFalse, reason, message, evaluatedGeneration)
	setReconcilingTransition(&dashboard.Status.Conditions, isWaitingReason(reason),
		message, evaluatedGeneration)
	desired := dashboard.Status.DeepCopy()
	if err := updateStatusWithConflictRetry(ctx, r.Client, dashboard, evaluatedGeneration, func() bool {
		dashboard.Status = *desired
		return true
	}); err != nil {
		return ctrl.Result{}, err
	}
	return ctrl.Result{RequeueAfter: dashboardRetry}, nil
}

func (r *HomeAssistantDashboardReconciler) reconcileDeletion(
	ctx context.Context, dashboard *hav1alpha1.HomeAssistantDashboard,
) (ctrl.Result, error) {
	if !controllerutil.ContainsFinalizer(dashboard, dashboardFinalizer) || dashboard.Status.DashboardID == "" {
		controllerutil.RemoveFinalizer(dashboard, dashboardFinalizer)
		return ctrl.Result{}, r.Update(ctx, dashboard)
	}
	haRef := types.NamespacedName{Name: dashboard.Spec.HomeAssistantRef.Name, Namespace: dashboard.Namespace}
	ha, err := getHomeAssistant(ctx, r.Client, haRef)
	if err != nil {
		if apierrors.IsNotFound(err) {
			return r.failed(ctx, dashboard, "HomeAssistantNotFound", "referenced HomeAssistant was not found")
		}
		return r.failed(
			ctx,
			dashboard,
			"HomeAssistantLookupFailed",
			fmt.Sprintf("failed to get HomeAssistant: %v", err),
		)
	}
	token, err := getAPIToken(ctx, r.Client, ha)
	if err != nil {
		return r.failed(ctx, dashboard, "TokenNotAvailable", "Home Assistant API token is not available")
	}
	if err := r.haClientFor(ha).DeleteDashboard(ctx, token, dashboard.Status.DashboardID); err != nil {
		return r.failed(ctx, dashboard, "DashboardDeleteFailed", fmt.Sprintf("failed to delete dashboard: %v", err))
	}
	controllerutil.RemoveFinalizer(dashboard, dashboardFinalizer)
	return ctrl.Result{}, r.Update(ctx, dashboard)
}

func (r *HomeAssistantDashboardReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&hav1alpha1.HomeAssistantDashboard{}).
		Watches(&corev1.ConfigMap{}, handler.Funcs{
			CreateFunc: func(
				ctx context.Context,
				e event.TypedCreateEvent[client.Object],
				q workqueue.TypedRateLimitingInterface[reconcile.Request],
			) {
				for _, request := range r.findDashboardsForConfigMap(ctx, e.Object) {
					q.Add(request)
				}
			},
			UpdateFunc: func(
				ctx context.Context,
				e event.TypedUpdateEvent[client.Object],
				q workqueue.TypedRateLimitingInterface[reconcile.Request],
			) {
				for _, request := range r.findDashboardsForChangedConfigMap(ctx, e.ObjectOld, e.ObjectNew) {
					q.Add(request)
				}
			},
			DeleteFunc: func(
				ctx context.Context,
				e event.TypedDeleteEvent[client.Object],
				q workqueue.TypedRateLimitingInterface[reconcile.Request],
			) {
				for _, request := range r.findDashboardsForConfigMap(ctx, e.Object) {
					q.Add(request)
				}
			},
			GenericFunc: func(
				ctx context.Context,
				e event.TypedGenericEvent[client.Object],
				q workqueue.TypedRateLimitingInterface[reconcile.Request],
			) {
				for _, request := range r.findDashboardsForConfigMap(ctx, e.Object) {
					q.Add(request)
				}
			},
		}).
		Named("homeassistantdashboard").
		Complete(r)
}

func (r *HomeAssistantDashboardReconciler) findDashboardsForConfigMap(
	ctx context.Context, obj client.Object,
) []reconcile.Request {
	cm := obj.(*corev1.ConfigMap)
	list := &hav1alpha1.HomeAssistantDashboardList{}
	if err := r.List(ctx, list, client.InNamespace(cm.Namespace)); err != nil {
		return nil
	}
	requests := make([]reconcile.Request, 0)
	for _, dashboard := range list.Items {
		if ref := dashboard.Spec.ConfigMapKeyRef; ref != nil && ref.Name == cm.Name {
			requests = append(requests, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(&dashboard)})
		}
	}
	return requests
}

func (r *HomeAssistantDashboardReconciler) findDashboardsForChangedConfigMap(
	ctx context.Context, oldObj, newObj client.Object,
) []reconcile.Request {
	oldCM, ok := oldObj.(*corev1.ConfigMap)
	if !ok {
		return r.findDashboardsForConfigMap(ctx, newObj)
	}
	newCM, ok := newObj.(*corev1.ConfigMap)
	if !ok {
		return r.findDashboardsForConfigMap(ctx, oldObj)
	}
	list := &hav1alpha1.HomeAssistantDashboardList{}
	if err := r.List(ctx, list, client.InNamespace(newCM.Namespace)); err != nil {
		return nil
	}
	requests := make([]reconcile.Request, 0)
	for _, dashboard := range list.Items {
		ref := dashboard.Spec.ConfigMapKeyRef
		if ref == nil || ref.Name != newCM.Name {
			continue
		}
		oldValue, oldOK := oldCM.Data[ref.Key]
		newValue, newOK := newCM.Data[ref.Key]
		if oldOK != newOK || oldValue != newValue {
			requests = append(requests, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(&dashboard)})
		}
	}
	return requests
}
