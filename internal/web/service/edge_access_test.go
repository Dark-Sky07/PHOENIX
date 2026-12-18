package service

import (
	"testing"

	"github.com/Dark-Sky07/phoenix/internal/database/model"
)

func TestEdgeAccessEligibility(t *testing.T) {
	base := model.Inbound{Enable: true, Protocol: model.VLESS, Port: 443}
	if ok, reason := edgeAccessEligibility(base, "ws", "tls"); !ok || reason != "" {
		t.Fatalf("WS TLS VLESS should be eligible: ok=%v reason=%q", ok, reason)
	}
	if ok, _ := edgeAccessEligibility(base, "tcp", "tls"); ok {
		t.Fatal("raw TCP must stay direct")
	}
	if ok, _ := edgeAccessEligibility(base, "ws", "reality"); ok {
		t.Fatal("Reality must stay direct")
	}
	remote := base
	remoteNodeID := 12
	remote.NodeID = &remoteNodeID
	if ok, _ := edgeAccessEligibility(remote, "grpc", "tls"); ok {
		t.Fatal("remote-node inbound must not be staged locally")
	}
}

func TestEdgeAccessInboundViewRequiresOriginCertificate(t *testing.T) {
	inbound := model.Inbound{
		Id:             1,
		Enable:         true,
		Protocol:       model.VLESS,
		Port:           443,
		StreamSettings: `{"network":"ws","security":"tls"}`,
	}
	view, err := edgeAccessInboundView(inbound)
	if err != nil {
		t.Fatal(err)
	}
	if view.Eligible || view.OriginCertificateConfigured {
		t.Fatalf("certificate-less inbound must not be stageable: %#v", view)
	}

	inbound.StreamSettings = `{"network":"grpc","security":"tls","tlsSettings":{"certificates":[{}]}}`
	view, err = edgeAccessInboundView(inbound)
	if err != nil || !view.Eligible || !view.OriginCertificateConfigured {
		t.Fatalf("TLS gRPC inbound with certificate should be stageable: view=%#v err=%v", view, err)
	}
}

func TestNormalizeEdgeAccessHostname(t *testing.T) {
	host, err := normalizeEdgeAccessHostname(" Edge.Example.COM. ")
	if err != nil || host != "edge.example.com" {
		t.Fatalf("hostname = %q, err = %v", host, err)
	}
	for _, raw := range []string{"127.0.0.1", "https://edge.example.com", "localhost", "edge example.com"} {
		if _, err := normalizeEdgeAccessHostname(raw); err == nil {
			t.Fatalf("expected %q to be rejected", raw)
		}
	}
}
