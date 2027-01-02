package cli

import (
	"context"
	"fmt"

	authorizationv1 "k8s.io/api/authorization/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes"
	authorizationv1client "k8s.io/client-go/kubernetes/typed/authorization/v1"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	"sigs.k8s.io/controller-runtime/pkg/client"
	ctrlconfig "sigs.k8s.io/controller-runtime/pkg/client/config"

	hav1 "github.com/przemekhys/homeassistant-operator/api/v1"
	hav1alpha1 "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
)

// Authorizer performs the non-mutating SelfSubjectAccessReview query used by
// doctor. It is an interface so tests cannot accidentally need write clients.
type Authorizer interface {
	Can(ctx context.Context, verb, group, resource, namespace, name string) (bool, error)
}

// APIClient exposes only read operations plus the authorization review. It has
// no create, update, patch or delete methods for cluster resources.
type APIClient struct {
	Reader client.Reader
	Auth   Authorizer
}

type kubeAuthorizer struct {
	reviews authorizationv1client.SelfSubjectAccessReviewsGetter
}

func (a kubeAuthorizer) Can(ctx context.Context, verb, group, resource, namespace, name string) (bool, error) {
	review, err := a.reviews.SelfSubjectAccessReviews().Create(ctx, &authorizationv1.SelfSubjectAccessReview{
		Spec: authorizationv1.SelfSubjectAccessReviewSpec{
			ResourceAttributes: &authorizationv1.ResourceAttributes{
				Namespace: namespace,
				Verb:      verb,
				Group:     group,
				Resource:  resource,
				Name:      name,
			},
		},
	}, metav1.CreateOptions{})
	if err != nil {
		return false, err
	}
	return review.Status.Allowed, nil
}

// Session is a connected read-only view of the cluster.
type Session struct {
	Client    *APIClient
	Namespace string
	Context   string
}

// ClientFactory creates a session. Tests inject a fake factory to exercise the
// commands without touching a cluster.
type ClientFactory func(context.Context, Options) (*Session, error)

func NewScheme() (*runtime.Scheme, error) {
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		return nil, err
	}
	if err := hav1.AddToScheme(scheme); err != nil {
		return nil, err
	}
	if err := hav1alpha1.AddToScheme(scheme); err != nil {
		return nil, err
	}
	return scheme, nil
}

// LoadRESTConfig resolves credentials with standard kubectl rules. An explicit
// kubeconfig path or context that cannot be resolved is an error and never
// falls back to another cluster.
func LoadRESTConfig(kubeconfig, contextName string) (*rest.Config, error) {
	if kubeconfig == "" && contextName == "" {
		return ctrlconfig.GetConfig()
	}
	loadingRules := clientcmd.NewDefaultClientConfigLoadingRules()
	if kubeconfig != "" {
		loadingRules.ExplicitPath = kubeconfig
	}
	overrides := &clientcmd.ConfigOverrides{CurrentContext: contextName}
	return clientcmd.NewNonInteractiveDeferredLoadingClientConfig(loadingRules, overrides).ClientConfig()
}

// ResolveNamespace uses an explicit namespace first, then the kubeconfig
// namespace, falling back to "default" only when no kubeconfig context is
// available (for example an in-cluster service account).
func ResolveNamespace(kubeconfig, contextName, explicit string) (string, error) {
	if explicit != "" {
		return explicit, nil
	}
	loadingRules := clientcmd.NewDefaultClientConfigLoadingRules()
	if kubeconfig != "" {
		loadingRules.ExplicitPath = kubeconfig
	}
	overrides := &clientcmd.ConfigOverrides{CurrentContext: contextName}
	namespace, _, err := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(loadingRules, overrides).Namespace()
	if err != nil {
		if kubeconfig == "" && contextName == "" {
			return "default", nil
		}
		return "", err
	}
	if namespace == "" {
		return "default", nil
	}
	return namespace, nil
}

func ResolveContext(kubeconfig, contextName string) string {
	if contextName != "" {
		return contextName
	}
	loadingRules := clientcmd.NewDefaultClientConfigLoadingRules()
	if kubeconfig != "" {
		loadingRules.ExplicitPath = kubeconfig
	}
	raw, err := loadingRules.Load()
	if err == nil && raw != nil && raw.CurrentContext != "" {
		return raw.CurrentContext
	}
	return "current"
}

func NewSession(ctx context.Context, opts Options) (*Session, error) {
	config, err := LoadRESTConfig(opts.Kubeconfig, opts.Context)
	if err != nil {
		return nil, fmt.Errorf("load kubeconfig: %w", err)
	}
	config.Timeout = opts.RequestTimeout
	namespace, err := ResolveNamespace(opts.Kubeconfig, opts.Context, opts.Namespace)
	if err != nil {
		return nil, fmt.Errorf("resolve namespace: %w", err)
	}
	scheme, err := NewScheme()
	if err != nil {
		return nil, err
	}
	reader, err := client.New(config, client.Options{Scheme: scheme})
	if err != nil {
		return nil, fmt.Errorf("create Kubernetes client: %w", err)
	}
	clientset, err := kubernetes.NewForConfig(config)
	if err != nil {
		return nil, fmt.Errorf("create authorization client: %w", err)
	}
	return &Session{
		Client: &APIClient{
			Reader: reader,
			Auth:   kubeAuthorizer{reviews: clientset.AuthorizationV1()},
		},
		Namespace: namespace,
		Context:   ResolveContext(opts.Kubeconfig, opts.Context),
	}, nil
}

// ReadOnlyReader is embedded by recording test readers to make the intended
// operation surface explicit.
type ReadOnlyReader interface {
	Get(ctx context.Context, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error
	List(ctx context.Context, list client.ObjectList, opts ...client.ListOption) error
}
