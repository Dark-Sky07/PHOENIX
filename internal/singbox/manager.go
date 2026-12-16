package singbox

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/Dark-Sky07/phoenix/internal/xray"
)

type Manager struct {
	binary, configDir, stateDir string
	mu                          sync.Mutex
	fingerprint                 string
	command                     *exec.Cmd
	stats                       *statsClient
	cover                       *shadowCover
}

func NewManager(binary, configDir, stateDir string) (*Manager, error) {
	if binary == "" || configDir == "" || stateDir == "" {
		return nil, errors.New("sing-box manager paths are required")
	}
	info, e := os.Stat(binary)
	if e != nil {
		return nil, fmt.Errorf("sing-box binary: %w", e)
	}
	if info.IsDir() || info.Mode()&0111 == 0 {
		return nil, fmt.Errorf("sing-box binary is not executable")
	}
	if e = os.MkdirAll(configDir, 0700); e != nil {
		return nil, e
	}
	if e = os.MkdirAll(stateDir, 0700); e != nil {
		return nil, e
	}
	return &Manager{binary: binary, configDir: configDir, stateDir: stateDir}, nil
}
func (m *Manager) Reconcile(ctx context.Context, instances []Instance) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if ctx == nil {
		ctx = context.Background()
	}
	if len(instances) == 0 {
		return m.stopLocked()
	}
	ordered := append([]Instance(nil), instances...)
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].ID < ordered[j].ID })
	for _, inst := range ordered {
		if e := inst.Validate(); e != nil {
			return e
		}
	}
	config, e := RenderConfig(ordered)
	if e != nil {
		return e
	}
	sum := sha256.Sum256(config)
	next := hex.EncodeToString(sum[:])
	if next == m.fingerprint && m.command != nil && m.command.Process != nil {
		if e := m.healthLocked(ctx); e == nil {
			return nil
		}
		if e := m.stopLocked(); e != nil {
			return e
		}
	}
	if e := m.stopLocked(); e != nil {
		return e
	}
	cover, e := newShadowCover(ordered)
	if e != nil {
		return e
	}
	if cover != nil {
		if e = cover.start(); e != nil {
			return e
		}
	}
	configPath := filepath.Join(m.configDir, "managed-native.json")
	if e = os.WriteFile(configPath, config, 0600); e != nil {
		_ = cover.stop()
		return e
	}
	check := exec.CommandContext(ctx, m.binary, "check", "-c", configPath)
	check.Dir = m.stateDir
	if output, err := check.CombinedOutput(); err != nil {
		_ = cover.stop()
		return fmt.Errorf("sing-box configuration validation failed: %w: %s", err, string(output))
	}
	cmd := exec.Command(m.binary, "run", "-c", configPath)
	cmd.Dir = m.stateDir
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	configureManagedProcess(cmd)
	if e = cmd.Start(); e != nil {
		_ = cover.stop()
		return fmt.Errorf("start sing-box: %w", e)
	}
	m.command = cmd
	m.cover = cover
	m.stats = nil
	m.fingerprint = next
	if e = m.awaitHealthLocked(ctx); e != nil {
		_ = m.stopLocked()
		return e
	}
	return nil
}
func (m *Manager) awaitHealthLocked(ctx context.Context) error {
	deadline := time.NewTimer(15 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(150 * time.Millisecond)
	defer tick.Stop()
	for {
		if m.command == nil || m.command.Process == nil {
			return errors.New("sing-box did not start")
		}
		if e := m.healthLocked(ctx); e == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline.C:
			return errors.New("sing-box stats API did not become healthy")
		case <-tick.C:
		}
	}
}
func (m *Manager) healthLocked(ctx context.Context) error {
	if m.stats == nil {
		s, e := newStatsClient(APIPort)
		if e != nil {
			return e
		}
		m.stats = s
	}
	return m.stats.Health(ctx)
}

// Healthy verifies that the managed process and its local statistics API are
// reachable. It is intentionally read-only: callers can report a conservative
// runtime state without triggering a reload or changing traffic baselines.
func (m *Manager) Healthy(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.command == nil || m.command.Process == nil {
		return errors.New("sing-box is not running")
	}
	return m.healthLocked(ctx)
}

func (m *Manager) CaptureTraffic() ([]*Traffic, []*ClientTraffic, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.command == nil {
		return nil, nil, nil
	}
	if e := m.healthLocked(context.Background()); e != nil {
		return nil, nil, e
	}
	ins, clients, e := m.stats.GetTraffic()
	if e != nil {
		return nil, nil, e
	}
	return translateTraffic(ins), translateClients(clients), nil
}
func (m *Manager) stopLocked() error {
	var ret error
	if m.stats != nil {
		m.stats.Close()
		m.stats = nil
	}
	if m.command != nil && m.command.Process != nil {
		_ = terminateManagedProcess(m.command.Process)
		done := make(chan error, 1)
		go func() { done <- m.command.Wait() }()
		select {
		case e := <-done:
			if !expectedManagedStopError(e) {
				ret = e
			}
		case <-time.After(8 * time.Second):
			_ = killManagedProcess(m.command.Process)
			if e := <-done; !expectedManagedStopError(e) {
				ret = e
			}
		}
		m.command = nil
	}
	if m.cover != nil {
		if e := m.cover.stop(); e != nil && ret == nil {
			ret = e
		}
		m.cover = nil
	}
	m.fingerprint = ""
	return ret
}
func (m *Manager) Close() error { m.mu.Lock(); defer m.mu.Unlock(); return m.stopLocked() }

type Traffic struct {
	Tag      string
	Up, Down int64
}
type ClientTraffic struct {
	Email    string
	Up, Down int64
}

func translateTraffic(in []*xray.Traffic) []*Traffic {
	out := make([]*Traffic, 0, len(in))
	for _, v := range in {
		if v == nil || !v.IsInbound {
			continue
		}
		out = append(out, &Traffic{Tag: v.Tag, Up: v.Up, Down: v.Down})
	}
	return out
}
func translateClients(in []*xray.ClientTraffic) []*ClientTraffic {
	out := make([]*ClientTraffic, 0, len(in))
	for _, v := range in {
		if v != nil {
			out = append(out, &ClientTraffic{Email: v.Email, Up: v.Up, Down: v.Down})
		}
	}
	return out
}
