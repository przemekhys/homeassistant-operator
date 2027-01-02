package telemetry

import (
	"context"

	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"
)

// TracedValidator wraps a custom admission validator so accept/deny outcomes
// are recorded without object data, names, UIDs, or error text.
type TracedValidator[T runtime.Object] struct {
	name string
	next admission.Validator[T]
}

// NewTracedValidator wraps next with a webhook span.
func NewTracedValidator[T runtime.Object](name string, next admission.Validator[T]) admission.Validator[T] {
	return &TracedValidator[T]{name: name, next: next}
}

func (v *TracedValidator[T]) ValidateCreate(ctx context.Context, obj T) (admission.Warnings, error) {
	ctx, span := StartWebhook(ctx, v.name, "create")
	warnings, err := v.next.ValidateCreate(ctx, obj)
	EndWebhook(span, err == nil)
	return warnings, err
}

func (v *TracedValidator[T]) ValidateUpdate(ctx context.Context, oldObj, newObj T) (admission.Warnings, error) {
	ctx, span := StartWebhook(ctx, v.name, "update")
	warnings, err := v.next.ValidateUpdate(ctx, oldObj, newObj)
	EndWebhook(span, err == nil)
	return warnings, err
}

func (v *TracedValidator[T]) ValidateDelete(ctx context.Context, obj T) (admission.Warnings, error) {
	ctx, span := StartWebhook(ctx, v.name, "delete")
	warnings, err := v.next.ValidateDelete(ctx, obj)
	EndWebhook(span, err == nil)
	return warnings, err
}

// TracedAdmissionHandler wraps a raw admission.Handler such as custom migration
// admission endpoints.
type TracedAdmissionHandler struct {
	name string
	next admission.Handler
}

// NewTracedAdmissionHandler wraps next with a webhook span.
func NewTracedAdmissionHandler(name string, next admission.Handler) admission.Handler {
	return &TracedAdmissionHandler{name: name, next: next}
}

func (h *TracedAdmissionHandler) Handle(ctx context.Context, req admission.Request) admission.Response {
	ctx, span := StartWebhook(ctx, h.name, string(req.Operation))
	resp := h.next.Handle(ctx, req)
	EndWebhook(span, resp.Allowed)
	return resp
}
