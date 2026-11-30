package service

import (
	"context"
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"runtime"
	"sync"

	"github.com/Dark-Sky07/phoenix/internal/config"
	"github.com/Dark-Sky07/phoenix/internal/database"
	"github.com/Dark-Sky07/phoenix/internal/database/model"
	"github.com/Dark-Sky07/phoenix/internal/singbox"
	"github.com/Dark-Sky07/phoenix/internal/xray"
)

// NativeSidecarTraffic is a closed adapter around the sidecar process. Keeping
// it in service avoids a dependency from the native runtime onto GORM or panel
// credential/certificate services.
type NativeSidecarTraffic struct {
	Inbounds []*xray.Traffic
	Clients  []*xray.ClientTraffic
}

var nativeSidecarRuntime struct {
	sync.Mutex
	manager *singbox.Manager
}

func isNativeProtocol(protocol model.Protocol) bool { return singbox.IsNative(protocol) }

// normalizeNativeInboundSettings is the only mutation-time bridge from the
// panel's generic client model into a sidecar inbound. It removes generic
// bookkeeping from settings.clients and rejects every unrecognized server
// setting before the row is saved.
func normalizeNativeInboundSettings(inbound *model.Inbound) error {
	if inbound == nil || !isNativeProtocol(inbound.Protocol) {
		return nil
	}
	if inbound.NodeID != nil {
		return fmt.Errorf("%s inbounds are supported only on the local Linux host", inbound.Protocol)
	}
	if inbound.Port < 1 || inbound.Port > 65535 || inbound.Port == singbox.APIPort || inbound.Port == singbox.ShadowTLSCoverPort {
		return fmt.Errorf("invalid %s inbound port", inbound.Protocol)
	}
	if inbound.Listen == "" {
		inbound.Listen = "0.0.0.0"
	}
	if net.ParseIP(inbound.Listen) == nil {
		return fmt.Errorf("%s inbound listen address must be an IP", inbound.Protocol)
	}
	canonical, _, err := singbox.NormalizeSettings(inbound.Protocol, inbound.Settings)
	if err != nil {
		return err
	}
	inbound.Settings = canonical
	inbound.StreamSettings = ""
	inbound.Sniffing = ""
	return nil
}

func nativeSidecarPaths() (binary, configDir, stateDir string) {
	root := config.GetDBFolderPath()
	return filepath.Join(config.GetBinFolderPath(), "sing-box"), filepath.Join(root, "sing-box"), filepath.Join(root, "sing-box-state")
}

// DesiredNativeInstances loads only local, enabled native inbounds. Disabled
// client traffic rows win over persisted settings so quota enforcement removes
// that client's credentials on the next sidecar reconciliation.
func (s *InboundService) DesiredNativeInstances() ([]singbox.Instance, error) {
	if runtime.GOOS != "linux" {
		return nil, nil
	}
	var inbounds []model.Inbound
	if err := database.GetDB().Where("enable = ? AND node_id IS NULL AND protocol IN ?", true, []model.Protocol{model.AnyTLS, model.Naive, model.ShadowTLS}).Order("id ASC").Find(&inbounds).Error; err != nil {
		return nil, err
	}
	instances := make([]singbox.Instance, 0, len(inbounds))
	for i := range inbounds {
		settings, err := singbox.ParseSettings(inbounds[i].Protocol, inbounds[i].Settings)
		if err != nil {
			return nil, fmt.Errorf("native inbound %d settings: %w", inbounds[i].Id, err)
		}
		var ref = settings.Certificate
		if inbounds[i].Protocol == model.ShadowTLS {
			ref = settings.CoverCertificate
		}
		material, err := ResolveManagedCertificate(ref)
		if err != nil {
			return nil, fmt.Errorf("native inbound %d certificate: %w", inbounds[i].Id, err)
		}
		instance, err := singbox.NewInstance(&inbounds[i], material.CertFile, material.KeyFile, material.ServerName)
		if err != nil {
			return nil, fmt.Errorf("native inbound %d: %w", inbounds[i].Id, err)
		}

		// A single canonical traffic row is shared by all attachments for an
		// email. Missing rows retain the persisted enable flag for backwards
		// compatibility with pre-existing inbounds; normal create/update paths
		// always add one before this method can run.
		emails := make([]string, 0, len(instance.Settings.Clients))
		for _, client := range instance.Settings.Clients {
			emails = append(emails, client.Email)
		}
		var stats []xray.ClientTraffic
		if len(emails) > 0 {
			if err := database.GetDB().Select("email", "enable").Where("LOWER(TRIM(email)) IN ?", emails).Find(&stats).Error; err != nil {
				return nil, err
			}
		}
		enabled := make(map[string]bool, len(stats))
		for _, stat := range stats {
			enabled[transferEmailKey(stat.Email)] = stat.Enable
		}
		active := false
		for j := range instance.Settings.Clients {
			if value, exists := enabled[transferEmailKey(instance.Settings.Clients[j].Email)]; exists && !value {
				instance.Settings.Clients[j].Enable = false
			}
			active = active || instance.Settings.Clients[j].Enable
		}
		// sing-box rejects an empty user list. More importantly, retaining a
		// listener whose every credential is quota-disabled leaves needless
		// public attack surface, so omit the inbound entirely.
		if active {
			instances = append(instances, instance)
		}
	}
	return instances, nil
}

// ReconcileNativeSidecar serializes every direct process/config mutation. It
// is called only by NativeSidecarJob and during final shutdown; web mutation
// handlers merely persist desired state and let the job reconcile it.
func ReconcileNativeSidecar(ctx context.Context, instances []singbox.Instance) error {
	if runtime.GOOS != "linux" {
		if len(instances) == 0 {
			return nil
		}
		return errors.New("managed native protocols are supported only on Linux")
	}
	nativeSidecarRuntime.Lock()
	defer nativeSidecarRuntime.Unlock()
	if len(instances) == 0 {
		if nativeSidecarRuntime.manager == nil {
			return nil
		}
		return nativeSidecarRuntime.manager.Reconcile(ctx, nil)
	}
	if nativeSidecarRuntime.manager == nil {
		binary, configDir, stateDir := nativeSidecarPaths()
		manager, err := singbox.NewManager(binary, configDir, stateDir)
		if err != nil {
			return err
		}
		nativeSidecarRuntime.manager = manager
	}
	return nativeSidecarRuntime.manager.Reconcile(ctx, instances)
}

func CaptureNativeSidecarTraffic() (NativeSidecarTraffic, error) {
	nativeSidecarRuntime.Lock()
	defer nativeSidecarRuntime.Unlock()
	if nativeSidecarRuntime.manager == nil {
		return NativeSidecarTraffic{}, nil
	}
	inbounds, clients, err := nativeSidecarRuntime.manager.CaptureTraffic()
	if err != nil {
		return NativeSidecarTraffic{}, err
	}
	out := NativeSidecarTraffic{
		Inbounds: make([]*xray.Traffic, 0, len(inbounds)),
		Clients:  make([]*xray.ClientTraffic, 0, len(clients)),
	}
	for _, item := range inbounds {
		if item != nil {
			out.Inbounds = append(out.Inbounds, &xray.Traffic{Tag: item.Tag, IsInbound: true, Up: item.Up, Down: item.Down})
		}
	}
	for _, item := range clients {
		if item != nil {
			out.Clients = append(out.Clients, &xray.ClientTraffic{Email: item.Email, Up: item.Up, Down: item.Down})
		}
	}
	return out, nil
}

func StopNativeSidecar() error {
	nativeSidecarRuntime.Lock()
	defer nativeSidecarRuntime.Unlock()
	if nativeSidecarRuntime.manager == nil {
		return nil
	}
	err := nativeSidecarRuntime.manager.Close()
	nativeSidecarRuntime.manager = nil
	return err
}
