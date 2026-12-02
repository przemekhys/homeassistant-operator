/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package controller

import (
	"time"

	ctrl "sigs.k8s.io/controller-runtime"
)

// observeReconcile records one completed reconcile pass. result and err are the
// values the reconciler returns to controller-runtime, so the domain metric uses
// exactly the same classification as the standard reconcile metric.
func observeReconcile(controller string, start time.Time, result ctrl.Result, err error) {
	reconcileTotal.WithLabelValues(controller, classifyReconcileResult(result, err)).Inc()
	reconcileDuration.WithLabelValues(controller).Observe(time.Since(start).Seconds())
}

// classifyReconcileResult mirrors controller-runtime's ordering: an error wins
// over a requeue, and RequeueAfter wins over Requeue.
//
//nolint:staticcheck // Requeue is deprecated but still part of the result contract.
func classifyReconcileResult(result ctrl.Result, err error) string {
	switch {
	case err != nil:
		return reconcileResultError
	case result.RequeueAfter > 0:
		return reconcileResultRequeueAfter
	case result.Requeue:
		return reconcileResultRequeue
	default:
		return reconcileResultSuccess
	}
}
