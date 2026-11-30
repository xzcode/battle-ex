//go:build windows

package serviceipc

import (
	"bufio"
	"context"
	"encoding/json"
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
	barrier := func(phase string) {
		t.Helper()
		waitFor(t, "both peers at "+phase, 120*time.Second, func() bool {
			var out struct{ Ready bool }
			return control("barrier", map[string]any{"phase": phase}, &out) && out.Ready
		})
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
	go func() {
		reader := bufio.NewScanner(conn)
		reader.Buffer(make([]byte, 8192), 1024*1024)
		for reader.Scan() {
			var s roomnet.Status
			if json.Unmarshal(reader.Bytes(), &s) == nil {
				mu.Lock()
				latest = s
				mu.Unlock()
			}
		}
	}()
	status := func() roomnet.Status { mu.Lock(); defer mu.Unlock(); return latest }
	var localIP, remoteIP string
	waitFor(t, "native adapter with authorized remote Windows peer", 120*time.Second, func() bool {
		s := status()
		if s.State != "running" || s.RoomID != room || s.DiscoveryProfile != "warcraft3-directed-v1" || len(s.Peers) != 1 || s.Peers[0].UserID != peer || !adapterHasIP(s.IP) {
			return false
		}
		localIP, remoteIP = s.IP, s.Peers[0].IP
		return net.ParseIP(localIP).To4() != nil && net.ParseIP(remoteIP).To4() != nil && localIP != remoteIP
	})
	t.Log("PASS: real SCM pipe and Wintun overlay address")
	broadcast := net.ParseIP(localIP).To4()
	broadcast[3] = 255
	// Disposable VM only; narrow inbound rules, never disable the firewall.
	for i, spec := range []struct{ proto, port, local string }{
		{"TCP", "39120", localIP}, {"UDP", "39121", localIP}, {"UDP", "6112", broadcast.String()},
	} {
		name := "Battle EX dual CI " + role + " " + string(rune('0'+i))
		args := []string{"advfirewall", "firewall", "add", "rule", "name=" + name, "dir=in", "action=allow", "protocol=" + spec.proto,
			"localport=" + spec.port, "localip=" + spec.local, "remoteip=" + remoteIP, "profile=any"}
		if out, e := exec.Command("netsh", args...).CombinedOutput(); e != nil {
			t.Fatalf("scoped fixture firewall rule: %v (%s)", e, out)
		}
		defer exec.Command("netsh", "advfirewall", "firewall", "delete", "rule", "name="+name).Run()
	}
	tcp, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.ParseIP(localIP), Port: 39120})
	if err != nil {
		t.Fatal(err)
	}
	defer tcp.Close()
	udp, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.ParseIP(localIP), Port: 39121})
	if err != nil {
		t.Fatal(err)
	}
	defer udp.Close()
	discovery, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero, Port: 6112})
	if err != nil {
		t.Fatal(err)
	}
	defer discovery.Close()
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
	barrier("ready")
	tcpEcho := func() bool {
		d := net.Dialer{LocalAddr: &net.TCPAddr{IP: net.ParseIP(localIP)}, Timeout: 3 * time.Second}
		c, e := d.Dial("tcp4", net.JoinHostPort(remoteIP, "39120"))
		if e != nil {
			return false
		}
		defer c.Close()
		_ = c.SetDeadline(time.Now().Add(3 * time.Second))
		if _, e = c.Write(marker); e != nil {
			return false
		}
		b := make([]byte, len(marker))
		_, e = io.ReadFull(c, b)
		return e == nil && string(b) == string(marker)
	}
	udpEcho := func() bool {
		c, e := net.DialUDP("udp4", &net.UDPAddr{IP: net.ParseIP(localIP)}, &net.UDPAddr{IP: net.ParseIP(remoteIP), Port: 39121})
		if e != nil {
			return false
		}
		defer c.Close()
		_ = c.SetDeadline(time.Now().Add(2 * time.Second))
		if _, e = c.Write(marker); e != nil {
			return false
		}
		b := make([]byte, 256)
		n, e := c.Read(b)
		return e == nil && string(b[:n]) == string(marker)
	}
	for i := 0; i < 5; i++ {
		waitFor(t, "native TCP echo", 45*time.Second, tcpEcho)
		waitFor(t, "native UDP echo", 45*time.Second, udpEcho)
		time.Sleep(500 * time.Millisecond)
	}
	waitFor(t, "authorized WSS relay connected", 30*time.Second, func() bool {
		s := status()
		return len(s.Peers) == 1 && s.Peers[0].RelayConnected
	})
	t.Log("PASS: five native TCP and UDP round trips through forced WSS relay")
	barrier("traffic")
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
	var result struct{ Recorded bool }
	if !control("result", map[string]any{"ok": true, "evidence": evidence}, &result) || !result.Recorded {
		t.Fatal("coordinator did not record acceptance")
	}
	t.Log("PASS: network membership revoked and native address removed")
}
