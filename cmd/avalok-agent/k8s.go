//go:build !nok8s

package main

// Cluster mode serves k8s-workload sources through the Kubernetes connector. Build with
// -tags nok8s for a smaller VM-only binary.
import _ "github.com/avalokhq/avalok/internal/connector/kubernetes"
