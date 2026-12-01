package service

import (
	"runtime"
	"testing"

	"github.com/Dark-Sky07/phoenix/internal/singbox"
)

func TestNativeSidecarRuntimeStatusIsConservativeAndAggregateOnly(t *testing.T) {
	nativeSidecarRuntime.Lock()
	previousManager := nativeSidecarRuntime.manager
	previousInbounds := nativeSidecarRuntime.inboundCount
	previousClients := nativeSidecarRuntime.clientCount
	previousError := nativeSidecarRuntime.lastError
	previousReconciled := nativeSidecarRuntime.lastReconciledAt
	// Before the first job run, a dashboard must not infer that an empty
	// aggregate means there are no native listeners or that a sidecar is safe.
	nativeSidecarRuntime.manager = nil
	nativeSidecarRuntime.inboundCount = 0
	nativeSidecarRuntime.clientCount = 0
	nativeSidecarRuntime.lastError = ""
	nativeSidecarRuntime.lastReconciledAt = 0
	nativeSidecarRuntime.Unlock()
	t.Cleanup(func() {
		nativeSidecarRuntime.Lock()
		nativeSidecarRuntime.manager = previousManager
		nativeSidecarRuntime.inboundCount = previousInbounds
		nativeSidecarRuntime.clientCount = previousClients
		nativeSidecarRuntime.lastError = previousError
		nativeSidecarRuntime.lastReconciledAt = previousReconciled
		nativeSidecarRuntime.Unlock()
	})

	status := NativeSidecarRuntimeStatus()
	if runtime.GOOS != "linux" {
		if status.Supported || status.State != Stop {
			t.Fatalf("non-Linux sidecar status = %+v", status)
		}
		return
	}
	if !status.Supported || status.State != Unknown {
		t.Fatalf("uninitialized sidecar status = %+v", status)
	}

	// A manager object alone is also not evidence of health. The status reader
	// probes its local API and exposes only the bounded administrator message.
	nativeSidecarRuntime.Lock()
	nativeSidecarRuntime.manager = &singbox.Manager{}
	nativeSidecarRuntime.inboundCount = 2
	nativeSidecarRuntime.clientCount = 5
	nativeSidecarRuntime.lastReconciledAt = 1731800000000
	nativeSidecarRuntime.Unlock()
	status = NativeSidecarRuntimeStatus()
	if status.State != Error || status.InboundCount != 2 || status.ClientCount != 5 || status.LastReconciledAt != 1731800000000 {
		t.Fatalf("conservative sidecar status = %+v", status)
	}
	if status.ErrorMsg != nativeSidecarStatusError {
		t.Fatalf("sidecar status exposed an unexpected error: %+v", status)
	}
}
