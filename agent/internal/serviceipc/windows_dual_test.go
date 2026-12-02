//go:build windows

package serviceipc

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Microsoft/go-winio"
	"github.com/xzcode/battle-ex/agent/internal/roomnet"
	"golang.org/x/sys/windows"
)

// Separate native Windows stacks, not the single-VM packet-queue peer.
func TestWindowsDualNativePeer(t *testing.T) {
	if os.Getenv("BATTLE_WINDOWS_DUAL_TEST") != "true" {
		t.Skip("requires the two-runner CI fixture")
	}
	if os.Getenv("GITHUB_ACTIONS") != "true" || os.Getenv("RUNNER_OS") != "Windows" {
		t.Fatal("disposable Windows runner required")
	}
	get := func(name string) string {
		s := os.Getenv("BATTLE_DUAL_" + name)
		if s == "" {
			t.Fatalf("missing fixture field %s", name)
		}
		return s
	}
	mode := get("MODE")
	if mode != "relay" && mode != "ice" && mode != "game" && mode != "game-ice" && mode != "hlds" && mode != "ra1" {
		t.Fatal("invalid transport mode")
	}
	gameMode := mode == "game" || mode == "game-ice"
	hldsMode := mode == "hlds"
	ra1Mode := mode == "ra1"
	unicastMode := gameMode || hldsMode || ra1Mode
	iceMode := mode == "ice" || mode == "game-ice"
	origin, issuer, token := get("ORIGIN"), get("ISSUER"), get("TOKEN")
	user, peer, room, role, nonce := get("USER"), get("PEER"), get("ROOM"), get("ROLE"), get("NONCE")
	other := "b"
	if role == "b" {
		other = "a"
	} else if role != "a" {
		t.Fatal("invalid role")
	}
	client, err := roomnet.HTTPClient("", 8*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer client.CloseIdleConnections()
	control := func(path string, data map[string]any, out any) bool {
		data["role"] = role
		raw, err := json.Marshal(data)
		if err != nil {
			return false
		}
		req, err := http.NewRequest(http.MethodPost, origin+"/ci/"+path, strings.NewReader(string(raw)))
		if err != nil {
			return false
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		res, err := client.Do(req)
		if err != nil {
			return false
		}
		defer res.Body.Close()
		return res.StatusCode == 200 && json.NewDecoder(io.LimitReader(res.Body, 65536)).Decode(out) == nil
	}
	// Report a failed peer immediately; otherwise the coordinator spends
	// its entire deadline waiting for a result that cannot arrive.
	t.Cleanup(func() {
		if t.Failed() {
			var out struct{ Recorded bool }
			_ = control("result", map[string]any{"ok": false}, &out)
		}
	})
	type barrierReply struct {
		Ready, Failed, RelayPaused, SignalStopped bool
	}
	barrier := func(phase string, evidence ...map[string]any) barrierReply {
		t.Helper()
		data := map[string]any{"phase": phase}
		for _, fields := range evidence {
			for k, v := range fields {
				data[k] = v
			}
		}
		var out barrierReply
		waitFor(t, "both peers at "+phase, 120*time.Second, func() bool {
			out = barrierReply{}
			if !control("barrier", data, &out) {
				return false
			}
			if out.Failed {
				t.Fatal("other native peer reported a failure")
			}
			return out.Ready
		})
		return out
	}
	poll := func(timeout time.Duration, ready func() bool) bool {
		deadline := time.Now().Add(timeout)
		for time.Now().Before(deadline) {
			if ready() {
				return true
			}
			time.Sleep(250 * time.Millisecond)
		}
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	conn, err := winio.DialPipeAccess(ctx, PipeName, windows.FILE_READ_DATA|windows.FILE_WRITE_DATA|windows.FILE_READ_ATTRIBUTES|windows.FILE_WRITE_ATTRIBUTES|windows.READ_CONTROL|windows.SYNCHRONIZE)
	cancel()
	if err != nil {
		t.Fatal("installed SCM service pipe unavailable", err)
	}
	defer conn.Close()
	if err = verifyServer(conn); err != nil {
		t.Fatal("SCM identity verification", err)
	}
	if err = json.NewEncoder(conn).Encode(Request{Origin: origin, Issuer: issuer, UserID: user, Token: token}); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var latest roomnet.Status
	var transitions []string
	var previousTransition string
	started := time.Now()
	// Never log the raw Status.Error, which can include a temporary
	// authority URL. Retain bounded, redacted state transitions so an
	// authorization expiry can be distinguished from a transport drop.
	classify := func(err string) string {
		switch {
		case err == "":
			return "none"
		case strings.Contains(err, "room authorization expired"):
			return "authorization-expired"
		case strings.Contains(err, "network authorization revoked"):
			return "authorization-revoked"
		case strings.Contains(err, "invalid signed room snapshot"):
			return "invalid-snapshot"
		case strings.Contains(err, "network API HTTP "):
			return "authority-http-error"
		case strings.Contains(err, "timeout") || strings.Contains(err, "deadline exceeded"):
			return "timeout"
		case strings.Contains(err, "transport refresh failed"):
			return "path-refresh-failed"
		case strings.Contains(err, "network engine stopped") || strings.Contains(err, "wireguard device stopped"):
			return "engine-stopped"
		default:
			return "other"
		}
	}
	go func() {
		reader := bufio.NewScanner(conn)
		reader.Buffer(make([]byte, 8192), 1024*1024)
		for reader.Scan() {
			var s roomnet.Status
			if json.Unmarshal(reader.Bytes(), &s) == nil {
				mu.Lock()
				latest = s
				mode := "-"
				if len(s.Peers) == 1 {
					mode = s.Peers[0].Mode
				}
				key := fmt.Sprintf("state=%s peerMode=%s peers=%d revision=%d reason=%s", s.State, mode, len(s.Peers), s.Revision, classify(s.Error))
				if key != previousTransition {
					previousTransition = key
					transitions = append(transitions, fmt.Sprintf("+%.1fs %s", time.Since(started).Seconds(), key))
					if len(transitions) > 32 {
						transitions = transitions[len(transitions)-32:]
					}
				}
				mu.Unlock()
			}
		}
	}()
	status := func() roomnet.Status { mu.Lock(); defer mu.Unlock(); return latest }
	var localIP, remoteIP string
	var tcpError, udpError error
	// Preserve useful diagnostics on failure before closing the SCM pipe.
	// Only fixture overlay routes and non-secret peer counters are reported.
	defer func() {
		if !t.Failed() {
			return
		}
		current := status()
		mu.Lock()
		history := append([]string(nil), transitions...)
		mu.Unlock()
		t.Logf("bounded network transition history: %s", strings.Join(history, "; "))
		t.Logf("network failure: state=%s revision=%d game=%s discovery=%q peers=%d pathUpdates=%d tcp=%v udp=%v",
			current.State, current.Revision, current.GameID, current.DiscoveryProfile, len(current.Peers), current.PathUpdates, tcpError, udpError)
		for _, p := range current.Peers {
			t.Logf("peer mode=%s relay=%t handshake=%s tx=%s rx=%s probeSamples=%d loss=%v",
				p.Mode, p.RelayConnected, p.HandshakeUnix, p.TxBytes, p.RxBytes, p.ProbeSamples, p.ProbeLossPct)
		}
		script := "Get-NetIPAddress -InterfaceAlias battle0 -AddressFamily IPv4 -ErrorAction SilentlyContinue | Select-Object IPAddress,AddressState,PrefixLength,InterfaceIndex | Format-Table -AutoSize | Out-String; " +
			"Get-NetRoute -InterfaceAlias battle0 -AddressFamily IPv4 -ErrorAction SilentlyContinue | Select-Object DestinationPrefix,NextHop,RouteMetric,InterfaceIndex | Format-Table -AutoSize | Out-String"
		if net.ParseIP(remoteIP).To4() != nil && net.ParseIP(localIP).To4() != nil {
			script += "; Find-NetRoute -LocalIPAddress '" + localIP + "' -RemoteIPAddress '" + remoteIP + "' -ErrorAction SilentlyContinue | Select-Object InterfaceIndex,DestinationPrefix,RouteMetric | Format-Table -AutoSize | Out-String"
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		out, _ := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", script).CombinedOutput()
		if len(out) > 4096 {
			out = out[:4096]
		}
		t.Logf("fixture adapter and routes: %s", out)
	}()
	discoveryProfile := "warcraft3-directed-v1"
	expectedGame := "warcraft3"
	if unicastMode {
		discoveryProfile = ""
		expectedGame = "custom"
		if hldsMode {
			expectedGame = "cs16"
		}
	}
	waitFor(t, "native adapter with authorized remote Windows peer", 120*time.Second, func() bool {
		s := status()
		if s.State != "running" || s.RoomID != room || s.GameID != expectedGame || s.DiscoveryProfile != discoveryProfile || len(s.Peers) != 1 || s.Peers[0].UserID != peer || !adapterHasIP(s.IP) {
			return false
		}
		localIP, remoteIP = s.IP, s.Peers[0].IP
		return net.ParseIP(localIP).To4() != nil && net.ParseIP(remoteIP).To4() != nil && localIP != remoteIP
	})
	t.Log("PASS: real SCM pipe and Wintun overlay address")
	if unicastMode {
		// Explicitly verify the candidate's connected room prefix and that
		// no discovery codec has been activated for this custom room.
		waitFor(t, "unicast game connected room /24 without discovery", 20*time.Second, func() bool {
			iface, err := net.InterfaceByName("battle0")
			if err != nil {
				return false
			}
			addrs, err := iface.Addrs()
			if err != nil {
				return false
			}
			for _, a := range addrs {
				ip, prefix, err := net.ParseCIDR(a.String())
				if err == nil && ip.Equal(net.ParseIP(localIP)) {
					bits, total := prefix.Mask.Size()
					return bits == 24 && total == 32 && status().Discovery == nil
				}
			}
			return false
		})
		t.Log("PASS: unicast room connected /24; discovery remains disabled")
	}
	broadcast := net.ParseIP(localIP).To4()
	broadcast[3] = 255
	// Disposable VM only; narrow inbound rules, never disable the firewall.
	rules := []struct{ proto, port, local string }{
		{"TCP", "39120", localIP}, {"UDP", "39121", localIP},
	}
	if !unicastMode {
		rules = append(rules, struct{ proto, port, local string }{"UDP", "6112", broadcast.String()})
	}
	for i, spec := range rules {
		name := "EX Battle dual CI " + role + " " + string(rune('0'+i))
		args := []string{"advfirewall", "firewall", "add", "rule", "name=" + name, "dir=in", "action=allow", "protocol=" + spec.proto,
			"localport=" + spec.port, "localip=" + spec.local, "remoteip=" + remoteIP, "profile=any"}
		if out, e := exec.Command("netsh", args...).CombinedOutput(); e != nil {
			t.Fatalf("scoped fixture firewall rule: %v (%s)", e, out)
		}
		defer exec.Command("netsh", "advfirewall", "firewall", "delete", "rule", "name="+name).Run()
	}
	// Windows may enumerate a newly configured IPv4 address before it is
	// usable by Winsock (e.g. duplicate address detection). An adapter
	// listing alone is not application readiness. Require both real
	// listeners on the authorized IP, without falling back to wildcard
	// binds or disabling the system's address validation.
	var tcp *net.TCPListener
	var udp *net.UDPConn
	var lastBindErr error
	bindStart := time.Now()
	bindDeadline := bindStart.Add(45 * time.Second)
	for time.Now().Before(bindDeadline) {
		current := status()
		if current.State == "running" && current.IP == localIP &&
			current.RoomID == room && len(current.Peers) == 1 &&
			current.Peers[0].IP == remoteIP && adapterHasIP(localIP) {
			tcp, lastBindErr = net.ListenTCP("tcp4", &net.TCPAddr{IP: net.ParseIP(localIP), Port: 39120})
			if lastBindErr == nil {
				udp, lastBindErr = net.ListenUDP("udp4", &net.UDPAddr{IP: net.ParseIP(localIP), Port: 39121})
				if lastBindErr == nil {
					break
				}
				_ = tcp.Close()
				tcp = nil
			}
		}
		time.Sleep(250 * time.Millisecond)
	}
	if tcp == nil || udp == nil {
		current := status()
		// Read-only diagnostics: no interface, route, firewall or DAD
		// changes. Output only the dedicated test adapter and address state.
		out, _ := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command",
			"Get-NetIPAddress -InterfaceAlias battle0 -AddressFamily IPv4 -ErrorAction SilentlyContinue | Select-Object IPAddress,AddressState,PrefixLength,InterfaceIndex | Format-Table -AutoSize | Out-String").CombinedOutput()
		t.Fatalf("native IP not bindable after 45s: state=%s revision=%d peerCount=%d lastBind=%v; address diagnostics: %s",
			current.State, current.Revision, len(current.Peers), lastBindErr, out)
	}
	defer tcp.Close()
	defer udp.Close()
	t.Logf("PASS: Winsock bound TCP and UDP listeners to the authorized overlay IP (%s)", time.Since(bindStart).Round(time.Millisecond))
	var discovery *net.UDPConn
	if !unicastMode {
		discovery, err = net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero, Port: 6112})
		if err != nil {
			t.Fatal(err)
		}
		defer discovery.Close()
	}
	marker := []byte("battle-ex-ci:" + nonce + ":" + role)
	peerMarker := []byte("battle-ex-ci:" + nonce + ":" + other)
	var gotDiscovery atomic.Bool
	go func() {
		for {
			c, e := tcp.AcceptTCP()
			if e != nil {
				return
			}
			go func(c *net.TCPConn) {
				defer c.Close()
				_ = c.SetDeadline(time.Now().Add(4 * time.Second))
				if c.RemoteAddr().(*net.TCPAddr).IP.String() != remoteIP {
					return
				}
				b := make([]byte, len(peerMarker))
				if _, e := io.ReadFull(c, b); e == nil && string(b) == string(peerMarker) {
					_, _ = c.Write(b)
				}
			}(c)
		}
	}()
	go func() {
		b := make([]byte, 256)
		for {
			n, from, e := udp.ReadFromUDP(b)
			if e != nil {
				return
			}
			if from.IP.String() == remoteIP && string(b[:n]) == string(peerMarker) {
				_, _ = udp.WriteToUDP(b[:n], from)
			}
		}
	}()
	if discovery != nil {
		go func() {
			b := make([]byte, 256)
			for {
				n, from, e := discovery.ReadFromUDP(b)
				if e != nil {
					return
				}
				if from.IP.String() == remoteIP && string(b[:n]) == string(peerMarker) {
					gotDiscovery.Store(true)
				}
			}
		}()
	}
	barrier("ready")
	tcpEcho := func() bool {
		d := net.Dialer{LocalAddr: &net.TCPAddr{IP: net.ParseIP(localIP)}, Timeout: 3 * time.Second}
		c, e := d.Dial("tcp4", net.JoinHostPort(remoteIP, "39120"))
		tcpError = e
		if e != nil {
			return false
		}
		defer c.Close()
		_ = c.SetDeadline(time.Now().Add(3 * time.Second))
		if _, e = c.Write(marker); e != nil {
			tcpError = e
			return false
		}
		b := make([]byte, len(marker))
		_, e = io.ReadFull(c, b)
		tcpError = e
		return e == nil && string(b) == string(marker)
	}
	udpEcho := func() bool {
		c, e := net.DialUDP("udp4", &net.UDPAddr{IP: net.ParseIP(localIP)}, &net.UDPAddr{IP: net.ParseIP(remoteIP), Port: 39121})
		udpError = e
		if e != nil {
			return false
		}
		defer c.Close()
		_ = c.SetDeadline(time.Now().Add(2 * time.Second))
		if _, e = c.Write(marker); e != nil {
			udpError = e
			return false
		}
		b := make([]byte, 256)
		n, e := c.Read(b)
		udpError = e
		return e == nil && string(b[:n]) == string(marker)
	}
	for i := 0; i < 5; i++ {
		tcpOK := poll(45*time.Second, tcpEcho)
		udpOK := poll(45*time.Second, udpEcho)
		if !tcpOK || !udpOK {
			t.Fatalf("native application echo round %d failed: TCP=%t UDP=%t", i+1, tcpOK, udpOK)
		}
		time.Sleep(500 * time.Millisecond)
	}
	waitFor(t, "authorized WSS relay connected", 30*time.Second, func() bool {
		s := status()
		return len(s.Peers) == 1 && s.Peers[0].RelayConnected
	})
	if !iceMode {
		t.Log("PASS: five native TCP and UDP round trips through forced WSS relay")
	} else {
		t.Log("PASS: five native TCP and UDP round trips with ICE enabled and relay available")
	}
	barrier("traffic")

	directTraffic, fallbackTraffic := false, false
	icePeer := func() (roomnet.PeerStatus, bool) {
		current := status()
		if current.State != "running" || current.RoomID != room || len(current.Peers) != 1 {
			return roomnet.PeerStatus{}, false
		}
		p := current.Peers[0]
		return p, p.UserID == peer && p.IP == remoteIP && p.ICE != nil
	}
	if mode == "ice" {
		selected := poll(70*time.Second, func() bool {
			p, ok := icePeer()
			return ok && p.Mode == "ice-selected" && p.ICE.Selected
		})
		if p, ok := icePeer(); ok {
			// Engine diagnostics contain only candidate types/counts, phase
			// and byte counters, never addresses or signaling credentials.
			t.Logf("ICE selection observed=%t state=%s attempts=%d localHost=%d localReflexive=%d remoteHost=%d remoteReflexive=%d lastFailure=%s",
				selected, p.ICE.State, p.ICE.Attempts, p.ICE.LocalHostCandidates, p.ICE.LocalReflexiveCandidates,
				p.ICE.RemoteHostCandidates, p.ICE.RemoteReflexiveCandidates, p.ICE.LastFailure)
		} else {
			t.Log("ICE diagnostics not available")
		}
		reply := barrier("ice-ready", map[string]any{"selected": selected})
		if reply.RelayPaused {
			// Coordinator has terminated the real data relay process.
			// The independent authenticated signaling backend stays alive.
			// Require actual ICE selection and disconnected WSS on this
			// peer, not just a previously sampled direct-mode string.
			directPeer := func() (roomnet.PeerStatus, bool) {
				p, ok := icePeer()
				return p, ok && p.Mode == "ice-selected" && p.ICE.Selected && !p.RelayConnected
			}
			if poll(25*time.Second, func() bool { _, ok := directPeer(); return ok }) {
				before, ok := directPeer()
				if !ok {
					t.Log("ICE changed state before direct-only traffic could begin")
				}
				var startTx, startRx uint64
				if before.ICE != nil {
					startTx, startRx = before.ICE.DirectTx, before.ICE.DirectRx
				}
				rounds := 0
				deadline := time.Now().Add(55 * time.Second)
				for rounds < 5 && time.Now().Before(deadline) {
					_, wasDirect := directPeer()
					if wasDirect && tcpEcho() && udpEcho() {
						if _, stillDirect := directPeer(); stillDirect {
							rounds++
						}
					}
					time.Sleep(250 * time.Millisecond)
				}
				if rounds == 5 && ok {
					directTraffic = poll(10*time.Second, func() bool {
						after, ok := directPeer()
						return ok && after.ICE.DirectTx > startTx && after.ICE.DirectRx > startRx
					})
				}
				t.Logf("Direct-only application round trips=%d/5, actual ICE byte counter verification=%t", rounds, directTraffic)
			}
		}
		if directTraffic {
			t.Log("PASS: direct TCP and UDP traffic with actual WSS data relay stopped")
		} else {
			t.Log("OPEN: direct path was not proven on this runner; relay fallback is tested separately")
		}
		// Always report the direct-phase outcome, even if the provider's
		// NAT prevented direct ICE. Coordinator restores data relay before
		// either peer proceeds to the fallback and cleanup gates.
		barrier("ice-proven", map[string]any{"direct": directTraffic})
		waitFor(t, "restored WSS data relay connected", 45*time.Second, func() bool {
			p, ok := icePeer()
			return ok && p.RelayConnected
		})
		if !barrier("relay-restored").SignalStopped {
			t.Fatal("coordinator did not stop the independent signaling backend")
		}
		waitFor(t, "ICE disconnected after real signaling loss", 45*time.Second, func() bool {
			p, ok := icePeer()
			return ok && p.Mode == "relay-fallback" && p.RelayConnected && !p.ICE.Selected
		})
		// The signaling backend stays stopped throughout these fresh
		// application round trips, so direct ICE cannot be reselected.
		for i := 0; i < 5; i++ {
			waitFor(t, "fallback native TCP echo", 20*time.Second, tcpEcho)
			waitFor(t, "fallback native UDP echo", 20*time.Second, udpEcho)
		}
		fallbackTraffic = true
		t.Log("PASS: native TCP and UDP traffic via restored WSS after actual ICE signaling loss")
	}

	var hldsResult hldsFixtureResult
	var ra1Result ra1Result
	if ra1Mode {
		// Shut down synthetic traffic before recording game evidence.
		_ = tcp.Close()
		_ = udp.Close()
		ra1Result = runRA1Fixture(t, role, localIP, remoteIP, nonce, func(phase string) { barrier(phase) }, func() (roomnet.PeerStatus, bool) {
			s := status()
			if s.State != "running" || s.RoomID != room || len(s.Peers) != 1 {
				return roomnet.PeerStatus{}, false
			}
			p := s.Peers[0]
			return p, p.UserID == peer && p.IP == remoteIP && p.RelayConnected && p.Mode == "relay-configured"
		})
	} else if hldsMode {
		hldsResult = runHLDSFixture(t, role, localIP, remoteIP, nonce, func(phase string) { barrier(phase) })
	} else if gameMode {
		var pathChecks *gameTransportChecks
		if mode == "game-ice" {
			directPeer := func() (roomnet.PeerStatus, bool) {
				p, ok := icePeer()
				return p, ok && p.Mode == "ice-selected" && p.ICE.Selected && !p.RelayConnected
			}
			fallbackPeer := func() bool {
				p, ok := icePeer()
				return ok && p.Mode == "relay-fallback" && p.RelayConnected && !p.ICE.Selected
			}
			var beforeTx, beforeRx uint64
			pathChecks = &gameTransportChecks{
				beginDirect: func() {
					selected := poll(70*time.Second, func() bool {
						p, ok := icePeer()
						return ok && p.Mode == "ice-selected" && p.ICE.Selected
					})
					if p, ok := icePeer(); ok {
						t.Logf("live game ICE selected=%t attempts=%d localReflexive=%d remoteReflexive=%d", selected,
							p.ICE.Attempts, p.ICE.LocalReflexiveCandidates, p.ICE.RemoteReflexiveCandidates)
					}
					reply := barrier("ice-ready", map[string]any{"selected": selected})
					if !reply.RelayPaused {
						t.Fatal("live game direct path not proven: both peers must select ICE before stopping WSS data relay")
					}
					waitFor(t, "live game direct-only path", 25*time.Second, func() bool {
						p, ok := directPeer()
						if ok {
							beforeTx, beforeRx = p.ICE.DirectTx, p.ICE.DirectRx
						}
						return ok
					})
					barrier("game-direct-ready")
					t.Log("PASS: live game established direct path with actual WSS data relay stopped")
				},
				confirmDirect: func() {
					waitFor(t, "live game direct packet counters advance", 10*time.Second, func() bool {
						p, ok := directPeer()
						return ok && p.ICE.DirectTx > beforeTx && p.ICE.DirectRx > beforeRx
					})
					directTraffic = true
					t.Log("PASS: fresh real game message and increasing ICE counters while WSS data relay stopped")
					barrier("ice-proven", map[string]any{"direct": true})
				},
				beginFallback: func() {
					waitFor(t, "restored live game WSS data relay", 45*time.Second, func() bool {
						p, ok := icePeer()
						return ok && p.RelayConnected
					})
					if !barrier("relay-restored").SignalStopped {
						t.Fatal("coordinator did not stop game ICE signaling")
					}
					waitFor(t, "live game relay fallback after signaling loss", 45*time.Second, fallbackPeer)
					barrier("game-fallback-ready")
					t.Log("PASS: live game switched to restored WSS fallback with ICE signaling stopped")
				},
				confirmFallback: func() {
					if !fallbackPeer() {
						t.Fatal("live game did not remain on authenticated WSS fallback")
					}
					fallbackTraffic = true
				},
			}
		}
		runNativeGameFixture(t, role, localIP, remoteIP, nonce, func(phase string) { barrier(phase) }, pathChecks)
	} else {
		sender, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.ParseIP(localIP)})
		if err != nil {
			t.Fatal(err)
		}
		raw, err := sender.SyscallConn()
		if err != nil {
			sender.Close()
			t.Fatal(err)
		}
		var socketErr error
		if err = raw.Control(func(fd uintptr) {
			socketErr = windows.SetsockoptInt(windows.Handle(fd), windows.SOL_SOCKET, windows.SO_BROADCAST, 1)
		}); err != nil || socketErr != nil {
			sender.Close()
			t.Fatal("enable directed broadcast", err, socketErr)
		}
		for end := time.Now().Add(12 * time.Second); time.Now().Before(end); {
			_, _ = sender.WriteToUDP(marker, &net.UDPAddr{IP: broadcast, Port: 6112})
			time.Sleep(500 * time.Millisecond)
		}
		sender.Close()
		if gotDiscovery.Load() {
			t.Log("PASS: native directed broadcast received")
		} else {
			t.Log("OPEN: directed broadcast receive not observed; game discovery gate remains open")
		}
	}
	// G3 uses a real custom unicast game, not the Warcraft-specific
	// discovery profile. G1/G2 retain their separate broadcast checks.
	barrier("discovery")
	api := testAPI{origin, client}
	if role == "b" {
		waitFor(t, "other peer removed", 45*time.Second, func() bool {
			s := status()
			return s.RoomID == room && len(s.Peers) == 0
		})
	}
	api.call(t, "POST", "/rooms/"+room+"/leave", token, nil, 204, nil)
	waitFor(t, "leave removes virtual address", 45*time.Second, func() bool { return !adapterHasIP(localIP) })
	conn.Close()
	barrier("left")
	evidence := map[string]any{"tcp": true, "udp": true, "nativeAdapter": true, "relay": true, "cleanup": true, "discoveryReceived": gotDiscovery.Load()}
	if iceMode {
		evidence["directTraffic"] = directTraffic
		evidence["fallbackTraffic"] = fallbackTraffic
	}
	if gameMode {
		evidence["gameCommit"] = teeworldsCommit
		evidence["gameJoined"] = true
		evidence["gameSynced"] = true
	}
	if hldsMode {
		evidence["hldsMap"] = hldsResult.Info.Map
		evidence["hldsFolder"] = hldsResult.Info.Folder
		evidence["hldsProtocol"] = hldsResult.Info.Protocol
		evidence["hldsQueries"] = hldsResult.Queries
		evidence["hldsServer"] = role == "a"
		evidence["hldsListener"] = hldsResult.Listener
		evidence["hldsLocalUDP"] = hldsResult.LocalUDP
		evidence["hldsPortEcho"] = hldsResult.PortEcho
		evidence["hldsLoopbackA2S"] = hldsResult.LoopbackA2S
		evidence["hldsPostMap"] = hldsResult.PostMap
		evidence["hldsPlayerList"] = hldsResult.Queries > 0
		evidence["hldsClientGameplay"] = false
	}
	if ra1Mode {
		evidence["ra1Engine"] = ra1ExecutableSHA
		evidence["ra1Map"] = ra1MapSHA
		evidence["ra1Rounds"] = ra1Result.Rounds
		evidence["ra1ReplayGrowth"] = ra1Result.ReplayGrowth
		evidence["ra1Tx"] = ra1Result.Tx
		evidence["ra1Rx"] = ra1Result.Rx
		evidence["ra1Seconds"] = ra1Result.Seconds
		evidence["ra1Stopped"] = true
	}
	if mode == "game-ice" {
		evidence["gameContinuous"] = true
		evidence["gameMessages"] = gameFailoverMessageCount
	}
	var result struct{ Recorded bool }
	if !control("result", map[string]any{"ok": true, "evidence": evidence}, &result) || !result.Recorded {
		t.Fatal("coordinator did not record acceptance")
	}
	t.Log("PASS: network membership revoked and native address removed")
}
