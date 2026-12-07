package singbox

import (
	"context"
	"fmt"
	"github.com/Dark-Sky07/phoenix/internal/xray"
	statsService "github.com/xtls/xray-core/app/stats/command"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"regexp"
	"sort"
	"time"
)

var (
	sidecarTrafficName = regexp.MustCompile(`^(inbound|outbound)>>>([^>]+)>>>traffic>>>(downlink|uplink)$`)
	sidecarUserName    = regexp.MustCompile(`^user>>>([^>]+)>>>traffic>>>(downlink|uplink)$`)
)

type statsClient struct {
	conn       *grpc.ClientConn
	service    statsService.StatsServiceClient
	lastValues map[string]int64
}

func newStatsClient(port int) (*statsClient, error) {
	if port < 1 || port > 65535 {
		return nil, fmt.Errorf("invalid sing-box stats port: %d", port)
	}
	conn, e := grpc.NewClient(fmt.Sprintf("127.0.0.1:%d", port), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if e != nil {
		return nil, e
	}
	return &statsClient{conn: conn, service: statsService.NewStatsServiceClient(conn), lastValues: map[string]int64{}}, nil
}
func (s *statsClient) Close() {
	if s != nil && s.conn != nil {
		_ = s.conn.Close()
	}
}
func (s *statsClient) Health(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	r, e := s.service.GetSysStats(ctx, &statsService.SysStatsRequest{})
	if e != nil {
		return e
	}
	if r == nil {
		return fmt.Errorf("empty sing-box stats health response")
	}
	return nil
}
func (s *statsClient) GetTraffic() ([]*xray.Traffic, []*xray.ClientTraffic, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	resp, e := s.service.QueryStats(ctx, &statsService.QueryStatsRequest{Reset_: false})
	if e != nil {
		return nil, nil, e
	}
	if resp == nil {
		return nil, nil, fmt.Errorf("empty sing-box stats response")
	}
	seen := map[string]struct{}{}
	for _, stat := range resp.GetStat() {
		if stat == nil {
			return nil, nil, fmt.Errorf("nil sing-box statistic")
		}
		if !sidecarTrafficName.MatchString(stat.Name) && !sidecarUserName.MatchString(stat.Name) {
			continue
		}
		if stat.Value < 0 {
			return nil, nil, fmt.Errorf("negative sing-box stat")
		}
		if _, ok := seen[stat.Name]; ok {
			return nil, nil, fmt.Errorf("duplicate sing-box stat")
		}
		seen[stat.Name] = struct{}{}
	}
	for name := range s.lastValues {
		if sidecarUserName.MatchString(name) {
			if _, ok := seen[name]; !ok {
				return nil, nil, fmt.Errorf("sing-box user counter disappeared; reconciliation required")
			}
		}
	}
	ins := map[string]*xray.Traffic{}
	clients := map[string]*xray.ClientTraffic{}
	for _, stat := range resp.GetStat() {
		if m := sidecarTrafficName.FindStringSubmatch(stat.Name); len(m) == 4 {
			v := s.delta(stat.Name, stat.Value)
			if v == 0 || m[2] == "api" {
				continue
			}
			t := ins[m[2]]
			if t == nil {
				t = &xray.Traffic{IsInbound: m[1] == "inbound", IsOutbound: m[1] == "outbound", Tag: m[2]}
				ins[m[2]] = t
			}
			if m[3] == "downlink" {
				t.Down += v
			} else {
				t.Up += v
			}
			continue
		}
		if m := sidecarUserName.FindStringSubmatch(stat.Name); len(m) == 3 {
			v := s.delta(stat.Name, stat.Value)
			if v == 0 {
				continue
			}
			c := clients[m[1]]
			if c == nil {
				c = &xray.ClientTraffic{Email: m[1]}
				clients[m[1]] = c
			}
			if m[2] == "downlink" {
				c.Down += v
			} else {
				c.Up += v
			}
		}
	}
	return sortedTraffic(ins), sortedClients(clients), nil
}
func (s *statsClient) delta(n string, v int64) int64 {
	prev, ok := s.lastValues[n]
	s.lastValues[n] = v
	if !ok || v < prev {
		return v
	}
	return v - prev
}
func sortedTraffic(m map[string]*xray.Traffic) []*xray.Traffic {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]*xray.Traffic, 0, len(keys))
	for _, k := range keys {
		out = append(out, m[k])
	}
	return out
}
func sortedClients(m map[string]*xray.ClientTraffic) []*xray.ClientTraffic {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]*xray.ClientTraffic, 0, len(keys))
	for _, k := range keys {
		out = append(out, m[k])
	}
	return out
}
