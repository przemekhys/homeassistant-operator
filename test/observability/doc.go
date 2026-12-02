// Package observability contains the build-tagged observability integration
// test. It is intentionally excluded from `make test`: it drives a reconciler
// against a fake Home Assistant server, inspects the Prometheus registry and
// runs `promtool` on the observed labels. Run it with
// `make test-observability-integration`.
package observability
