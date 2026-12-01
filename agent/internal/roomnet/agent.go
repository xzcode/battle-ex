package roomnet

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/xzcode/network-core-ex/pkg/protocol"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"time"

	"github.com/xzcode/network-core-ex/pkg/engine"
)

type Options struct {
	StateDir, Issuer, APICA, RelayCA, Interface string
	Port                                        uint16
	ICEInterfaces                               []string
	ProtectHosts                                []string
}
type PeerStatus struct {
	UserID         string               `json:"userId"`
	IP             string               `json:"ip"`
	Mode           string               `json:"mode"`
	HandshakeUnix  string               `json:"handshakeUnix"`
	RxBytes        string               `json:"rxBytes"`
	TxBytes        string               `json:"txBytes"`
	RTTMillis      *float64             `json:"rttMillis"`
	RelayConnected bool                 `json:"relayConnected"`
	ICE            *engine.PathSnapshot `json:"ice,omitempty"`
	JitterMillis   *float64             `json:"jitterMillis"`
	ProbeLossPct   *float64             `json:"probeLossPct"`
	ProbeSamples   int                  `json:"probeSamples"`
}
type CandidateStatus struct {
	ID          string `json:"id"`
	Region      string `json:"region"`
	ProbeMillis *int   `json:"probeMillis"`
}
type Status struct {
	GameID           string            `json:"gameId,omitempty"`
	State            string            `json:"state"`
	RoomID           string            `json:"roomId,omitempty"`
	NetworkID        string            `json:"networkId,omitempty"`
	Revision         int64             `json:"revision,omitempty"`
	IP               string            `json:"ip,omitempty"`
	RelayNode        string            `json:"relayNode,omitempty"`
	RelayRegion      string            `json:"relayRegion,omitempty"`
	PathUpdates      int               `json:"pathUpdates"`
	DiscoveryProfile string            `json:"discoveryProfile,omitempty"`
	Discovery        *DiscoveryStatus  `json:"discovery,omitempty"`
	ExpiresAt        int64             `json:"expiresAt,omitempty"`
	Peers            []PeerStatus      `json:"peers"`
	RelayCandidates  []CandidateStatus `json:"relayCandidates,omitempty"`
	Error            string            `json:"error,omitempty"`
}
type DiscoveryStatus struct {
	Sent     uint64 `json:"sent"`
	Received uint64 `json:"received"`
	Dropped  uint64 `json:"dropped"`
}
type active struct {
	s           Snapshot
	dir         string
	cancel      context.CancelFunc
	done        chan error
	probes      *probes
	updates     chan engine.PathUpdate
	paths       []engine.Peer
	pathUpdates int
}
type pollResult struct {
	s *Snapshot
	e error
}

func Run(ctx context.Context, creds Credentials, o Options, report func(Status)) error {
	if e := StateDir(o.StateDir); e != nil {
		return e
	}
	unlock, e := lockState(filepath.Join(o.StateDir, "agent.lock"))
	if e != nil {
		return e
	}
	defer unlock()
	device, e := LoadDevice(o.StateDir)
	if e != nil {
		return e
	}
	c, e := NewClient(creds, o.Issuer, o.APICA, device)
	if e != nil {
		return e
	}
	report(Status{State: "enrolling"})
	originURL, e := url.Parse(c.origin)
	if e != nil {
		return e
	}
	o.ProtectHosts = []string{originURL.Hostname()}
	if e = c.Enroll(ctx); e != nil {
		return e
	}
	defer c.Disconnect()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	relayHTTP, e := HTTPClient(o.RelayCA, 2*time.Second)
	if e != nil {
		return e
	}
	c.relayProbes = &relayProbes{http: relayHTTP}
	go c.relayProbes.run(ctx)
	results := make(chan pollResult, 1)
	go func() {
		for ctx.Err() == nil {
			s, e := c.Snapshot(ctx)
			select {
			case results <- pollResult{s, e}:
			case <-ctx.Done():
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(2 * time.Second):
			}
		}
	}()
	var a *active
	var last *Snapshot
	var transient string
	stop := func() {
		if a == nil {
			return
		}
		a.cancel()
		<-a.done
		_ = os.RemoveAll(a.dir)
		a = nil
	}
	defer stop()
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	var lastStatus time.Time
	report(Status{State: "waiting"})
	for {
		var done <-chan error
		if a != nil {
			done = a.done
		}
		select {
		case <-ctx.Done():
			return nil
		case e := <-done:
			a.cancel()
			_ = os.RemoveAll(a.dir)
			a = nil
			if e != nil {
				transient = e.Error()
			} else {
				transient = "network engine stopped"
			}
			report(Status{State: "error", Error: transient})
		case result := <-results:
			if result.e != nil {
				if errors.Is(result.e, ErrUnauthorized) || errors.Is(result.e, ErrInvalidSnapshot) {
					stop()
					report(Status{State: "revoked", Error: result.e.Error()})
					return result.e
				}
				transient = result.e.Error()
				if a == nil {
					report(Status{State: "retrying", Error: transient})
				}
				continue
			}
			s := result.s
			transient = ""
			if s == nil {
				stop()
				last = nil
				report(Status{State: "waiting"})
				continue
			}
			if s.ValidUntil <= time.Now().Unix() {
				continue
			}
			if last != nil && last.NetworkID == s.NetworkID {
				if s.Revision < last.Revision || (s.Revision == last.Revision && !sameTopology(*s, *last)) {
					stop()
					return ErrInvalidSnapshot
				}
			}
			last = s
			if a != nil && sameTopology(a.s, *s) {
				a.s = *s
				continue
			}
			if a != nil && s.Revision > a.s.Revision && sameMembership(a.s, *s) {
				if err := refreshPaths(ctx, a, *s, o); err == nil {
					report(status(a, "connecting", "", c.relayProbes.measurements()))
					continue
				} else {
					report(Status{State: "connecting", Error: "transport refresh failed; rebuilding authorized tunnel"})
				}
			}
			stop()
			if ctx.Err() != nil {
				return nil
			}
			if s.ValidUntil <= time.Now().Unix() {
				continue
			}
			a, e = start(ctx, *s, o)
			if e != nil {
				report(Status{State: "error", Error: e.Error()})
				a = nil
				continue
			}
			report(status(a, "connecting", "", c.relayProbes.measurements()))
		case <-tick.C:
			if a != nil && time.Now().Unix() >= a.s.ValidUntil {
				stop()
				report(Status{State: "expired", Error: "room authorization expired"})
				continue
			}
			if a != nil && time.Since(lastStatus) >= time.Second {
				lastStatus = time.Now()
				report(status(a, "connecting", transient, c.relayProbes.measurements()))
			}
		}
	}
}
func sameTopology(a, b Snapshot) bool {
	return a.RoomID == b.RoomID && a.NetworkID == b.NetworkID && a.Revision == b.Revision && a.LocalIP == b.LocalIP && a.IdentityKey == b.IdentityKey && a.WireguardKey == b.WireguardKey && a.RelayNode == b.RelayNode && a.RelayURL == b.RelayURL && a.StunURL == b.StunURL && a.ICE == b.ICE && a.GameID == b.GameID && a.DiscoveryProfile == b.DiscoveryProfile && reflect.DeepEqual(a.Peers, b.Peers)
}

// A signed revision may update relay leases or node selection without
// changing the room membership, keys or routes. Any peer change is handled by
// the original fail-closed teardown path.
func sameMembership(a, b Snapshot) bool {
	if a.RoomID != b.RoomID || a.NetworkID != b.NetworkID || a.LocalIP != b.LocalIP ||
		a.IdentityKey != b.IdentityKey || a.WireguardKey != b.WireguardKey || a.GameID != b.GameID || a.DiscoveryProfile != b.DiscoveryProfile || len(a.Peers) != len(b.Peers) {
		return false
	}
	for i, x := range a.Peers {
		y := b.Peers[i]
		x.Lease = ""
		y.Lease = ""
		if !reflect.DeepEqual(x, y) {
			return false
		}
	}
	return true
}

func makePaths(dir string, s Snapshot, o Options) ([]engine.Peer, error) {
	var result []engine.Peer
	for i, p := range s.Peers {
		f := filepath.Join(dir, fmt.Sprintf("lease-%d-%d", s.Revision, i))
		if e := os.WriteFile(f, []byte(p.Lease+"\n"), 0600); e != nil {
			return nil, e
		}
		result = append(result, engine.Peer{IP: p.IP, Discovery: s.DiscoveryProfile != "" && (runtime.GOOS == "windows" || runtime.GOOS == "linux"), PublicKey: p.WireguardKey, RelayURL: s.RelayURL, RelayTokenFile: f, RelayCA: o.RelayCA, ICE: s.ICE, STUNURL: s.StunURL, ICEInterfaces: o.ICEInterfaces})
	}
	return result, nil
}

func refreshPaths(ctx context.Context, a *active, s Snapshot, o Options) error {
	deadline := time.Unix(min(a.s.ValidUntil, s.ValidUntil), 0)
	if !deadline.After(time.Now()) {
		return errors.New("authorization expired before refresh")
	}
	paths, e := makePaths(a.dir, s, o)
	if e != nil {
		return e
	}
	updateCtx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	result := make(chan error, 1)
	change := engine.PathUpdate{Peers: paths, Deadline: deadline, Result: result}
	select {
	case a.updates <- change:
	case <-updateCtx.Done():
		return updateCtx.Err()
	}
	select {
	case e = <-result:
		if e != nil {
			return e
		}
	case <-updateCtx.Done():
		return updateCtx.Err()
	}
	for _, p := range a.paths {
		_ = os.Remove(p.RelayTokenFile)
	}
	a.paths = paths
	a.s = s
	a.pathUpdates++
	return nil
}

// configureRoomNetwork uses only the verified snapshot's fixed room /24.
// A connected Windows unicast subnet is not a discovery profile: the core
// keeps peer AllowedIPs and its guard at exact /32s, rejects conflicts across
// the whole subnet, and does not encode broadcasts without explicit policy.
func configureRoomNetwork(cfg *engine.Config, s Snapshot, platform string) error {
	discovery := s.DiscoveryProfile != "" && (platform == "windows" || platform == "linux")
	if !discovery && platform != "windows" {
		return nil
	}
	local, e := netip.ParseAddr(s.LocalIP)
	if e != nil || !local.Is4() || local.As4()[3] == 0 || local.As4()[3] == 255 ||
		!netip.MustParsePrefix("10.128.0.0/10").Contains(local) {
		return ErrInvalidSnapshot
	}
	network := netip.PrefixFrom(local, 24).Masked()
	if !discovery {
		cfg.WindowsRoomCIDR = network.String()
		return nil
	}
	if s.GameID != "warcraft3" || s.DiscoveryProfile != "warcraft3-directed-v1" {
		return ErrInvalidSnapshot
	}
	b := local.As4()
	b[3] = 255
	cfg.NetworkCIDR = network.String()
	// Only a fixed reviewed profile, never arbitrary server-supplied routes or ports.
	cfg.Discovery = protocol.DiscoveryPolicy{Rules: []protocol.DiscoveryRule{{Destination: netip.AddrFrom4(b).String(), Port: 6112}}}
	return nil
}

func start(ctx context.Context, s Snapshot, o Options) (*active, error) {
	dir, e := os.MkdirTemp(o.StateDir, "run-")
	if e != nil {
		return nil, e
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.RemoveAll(dir)
		}
	}()
	if e = checkPrivate(dir, true); e != nil {
		return nil, e
	}
	iface := o.Interface
	if iface == "" {
		iface = "battle0"
		if runtime.GOOS == "darwin" {
			iface = "utun"
		}
	}
	port := o.Port
	if port == 0 {
		port = 51821
	}
	cfg := engine.Config{Interface: iface, IP: s.LocalIP, ListenPort: port, WGKeyFile: filepath.Join(o.StateDir, "wireguard.key"), IdentityKeyFile: filepath.Join(o.StateDir, "identity.key"), StatusFile: filepath.Join(dir, "status.json")}
	cfg.ProtectHosts = o.ProtectHosts
	if e = configureRoomNetwork(&cfg, s, runtime.GOOS); e != nil {
		return nil, e
	}
	cfg.Peers, e = makePaths(dir, s, o)
	if e != nil {
		return nil, e
	}

	if e = engine.Check(cfg); e != nil {
		return nil, e
	}
	runCtx, cancel := context.WithCancel(ctx)
	a := &active{s: s, dir: dir, cancel: cancel, done: make(chan error, 1), probes: &probes{}, updates: make(chan engine.PathUpdate), paths: cfg.Peers}
	go func() { a.done <- engine.RunWithUpdates(runCtx, cfg, a.updates) }()
	go a.probes.run(runCtx, s)
	cleanup = false
	return a, nil
}
func status(a *active, fallback, errText string, measurements map[string]int) Status {
	result := Status{State: fallback, RoomID: a.s.RoomID, GameID: a.s.GameID, NetworkID: a.s.NetworkID, Revision: a.s.Revision, IP: a.s.LocalIP, RelayNode: a.s.RelayNode, RelayRegion: a.s.RelayRegion, PathUpdates: a.pathUpdates, DiscoveryProfile: a.s.DiscoveryProfile, ExpiresAt: a.s.ValidUntil, Peers: []PeerStatus{}, Error: errText}
	for _, candidate := range a.s.RelayCandidates {
		var probe *int
		if v, ok := measurements[candidate.ID]; ok {
			probe = &v
		}
		result.RelayCandidates = append(result.RelayCandidates, CandidateStatus{ID: candidate.ID, Region: candidate.Region, ProbeMillis: probe})
	}
	b, e := os.ReadFile(filepath.Join(a.dir, "status.json"))
	if e != nil {
		return result
	}
	var s engine.Status
	if json.Unmarshal(b, &s) != nil || s.State != "running" {
		return result
	}
	result.State = "running"
	if s.Discovery != nil {
		result.Discovery = &DiscoveryStatus{Sent: s.Discovery.Sent, Received: s.Discovery.Received, Dropped: s.Discovery.Dropped}
	}
	for _, p := range s.Peers {
		user := ""
		for _, peer := range a.s.Peers {
			if peer.IP == p.IP {
				user = peer.UserID
				break
			}
		}
		q := a.probes.get(p.IP)
		result.Peers = append(result.Peers, PeerStatus{UserID: user, IP: p.IP, Mode: p.Mode, HandshakeUnix: p.HandshakeUnix, RxBytes: p.RxBytes, TxBytes: p.TxBytes, RTTMillis: q.RTT, RelayConnected: p.RelayConnected, ICE: p.ICE, JitterMillis: q.Jitter, ProbeLossPct: q.Loss, ProbeSamples: q.Samples})
	}
	return result
}
