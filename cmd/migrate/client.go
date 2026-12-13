package main

import (
	"fmt"

	appsv1 "k8s.io/api/apps/v1"
	authorizationv1 "k8s.io/api/authorization/v1"
	corev1 "k8s.io/api/core/v1"
	storagev1 "k8s.io/api/storage/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	"sigs.k8s.io/controller-runtime/pkg/client"
	ctrlconfig "sigs.k8s.io/controller-runtime/pkg/client/config"

	hav1 "github.com/przemekhys/homeassistant-operator/api/v1"
	hav1alpha1 "github.com/przemekhys/homeassistant-operator/api/v1alpha1"
)

func migrationKubeClientWithOptions(kubeconfig, contextName string) (client.Client, *runtime.Scheme, error) {
	scheme := runtime.NewScheme()
	if err := appsv1.AddToScheme(scheme); err != nil {
		return nil, nil, err
	}
	if err := authorizationv1.AddToScheme(scheme); err != nil {
		return nil, nil, err
	}
	if err := storagev1.AddToScheme(scheme); err != nil {
		return nil, nil, err
	}
	if err := corev1.AddToScheme(scheme); err != nil {
		return nil, nil, err
	}
	if err := hav1.AddToScheme(scheme); err != nil {
		return nil, nil, err
	}
	if err := hav1alpha1.AddToScheme(scheme); err != nil {
		return nil, nil, err
	}
	config, err := migrationRESTConfig(kubeconfig, contextName)
	if err != nil {
		return nil, nil, fmt.Errorf("load kubeconfig: %w", err)
	}
	kube, err := client.New(config, client.Options{Scheme: scheme})
	if err != nil {
		return nil, nil, fmt.Errorf("create Kubernetes client: %w", err)
	}
	return kube, scheme, nil
}

// migrationRESTConfig resolves credentials with the standard kubectl rules.
// Explicit flags win over the active context; an explicit path or context that
// cannot be resolved is an error and never falls back to another cluster.
func migrationRESTConfig(kubeconfig, contextName string) (*rest.Config, error) {
	if kubeconfig == "" && contextName == "" {
		// controller-runtime covers KUBECONFIG, in-cluster, and ~/.kube/config,
		// including exec/auth-provider credential refresh.
		return ctrlconfig.GetConfig()
	}
	loadingRules := clientcmd.NewDefaultClientConfigLoadingRules()
	if kubeconfig != "" {
		loadingRules.ExplicitPath = kubeconfig
	}
	overrides := &clientcmd.ConfigOverrides{CurrentContext: contextName}
	return clientcmd.NewNonInteractiveDeferredLoadingClientConfig(loadingRules, overrides).ClientConfig()
}
