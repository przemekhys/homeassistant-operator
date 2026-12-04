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
	"github.com/prometheus/client_golang/prometheus"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/metrics"
)

var (
	// reconcileTotal counts completed reconciles by controller and result.
	// result label: "success", "error", "requeue", "requeue_after"
	reconcileTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: reconcileTotalMetricName,
			Help: "Total number of completed reconciles by controller and result.",
		},
		[]string{"controller", "result"},
	)

	// reconcileDuration measures the whole Reconcile pass.
	reconcileDuration = prometheus.NewHistogramVec(
		prometheus.HistogramOpts{
			Name:    reconcileDurationMetricName,
			Help:    "Duration of the whole reconcile pass in seconds.",
			Buckets: prometheus.DefBuckets,
		},
		[]string{"controller"},
	)

	// reloadTotal counts hot-reload operations by component and result.
	// result label: "success", "failed", "skipped"
	reloadTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: reloadTotalMetricName,
			Help: "Total number of Home Assistant component reload operations.",
		},
		[]string{"component", "result"},
	)

	// reloadDuration measures how long each reload operation takes.
	reloadDuration = prometheus.NewHistogramVec(
		prometheus.HistogramOpts{
			Name:    reloadDurationMetricName,
			Help:    "Duration of Home Assistant component reload operations in seconds.",
			Buckets: []float64{0.5, 1, 2, 5, 10, 15, 30},
		},
		[]string{"component"},
	)

	// reloadRetriesTotal counts extra retry attempts (attempts - 1) per component.
	reloadRetriesTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: reloadRetriesMetricName,
			Help: "Total number of retry attempts during Home Assistant component reload operations.",
		},
		[]string{"component"},
	)

	// resourceConditions publishes status conditions from the synchronized cache.
	// It is registered once and wired to the manager cache in SetupResourceConditionMetrics.
	resourceConditions = newResourceConditionObserver()
)

// SetupResourceConditionMetrics wires the condition observer to the manager cache
// and starts it on every replica. It never reads the API server during a scrape.
func SetupResourceConditionMetrics(mgr ctrl.Manager) error {
	resourceConditions.setReader(mgr.GetCache())
	return mgr.Add(resourceConditions)
}

func init() {
	metrics.Registry.MustRegister(
		reconcileTotal, reconcileDuration,
		reloadTotal, reloadDuration, reloadRetriesTotal, resourceConditions,
	)
}
