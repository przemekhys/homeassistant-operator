package cli

import (
	"context"
	"testing"

	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

type authFunc func(ctx context.Context, verb, group, resource, namespace, name string) (bool, error)

func (f authFunc) Can(ctx context.Context, verb, group, resource, namespace, name string) (bool, error) {
	return f(ctx, verb, group, resource, namespace, name)
}

var allowAllAuth = authFunc(func(context.Context, string, string, string, string, string) (bool, error) {
	return true, nil
})

func newTestReader(t *testing.T, objects ...client.Object) client.Reader {
	t.Helper()
	scheme, err := NewScheme()
	if err != nil {
		t.Fatal(err)
	}
	return fake.NewClientBuilder().WithScheme(scheme).WithObjects(objects...).Build()
}
