package serviceipc

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"testing"
	"time"
)

const hldsQueryRounds = 3
const hldsPostMapConfig = "bexpostmap.cfg"

// GoldSrc parses '-' and '+' as command-line command separators. Keep
// startup values plain alphanumerics and use the normal LAN-only mode.
// -nomaster is intentionally omitted: it may also suppress server queries.
// sv_lan 1 is set before map activation and again in server.cfg.
func hldsLaunchArgs(exe, ip, name string) []string {
	return []string{exe, "-console", "-condebug", "-game", "cstrike",
		"-ip", ip, "-port", "27015",
		"+ip", ip, "+port", "27015", "+sv_lan", "1",
		"+maxplayers", "4", "+hostname", name, "+map", "de_dust2",
		"+exec", hldsPostMapConfig}
}

func TestHLDSLANStartupArguments(t *testing.T) {
	args := hldsLaunchArgs("hlds.exe", "10.160.0.1", "BattleEXCS16fixture")
	find := func(k string) int {
		for i, a := range args {
			if a == k {
				return i
			}
		}
		return -1
	}
	for _, k := range []string{"-nomaster", "-insecure", "-master"} {
		if find(k) >= 0 {
			t.Fatalf("unexpected startup switch %s", k)
		}
	}
	lan, load, diagnostic := find("+sv_lan"), find("+map"), find("+exec")
	if lan < 0 || load < 0 || diagnostic < 0 || lan >= load || diagnostic <= load || args[lan+1] != "1" ||
		args[load+1] != "de_dust2" || args[diagnostic+1] != hldsPostMapConfig ||
		args[find("-ip")+1] != "10.160.0.1" || args[find("+ip")+1] != "10.160.0.1" {
		t.Fatalf("invalid LAN-only startup argument order: %v", args)
	}
}

// Keep the role-specific measurements separate. Zero local successes
// must never be rewritten into remote success (or vice versa).
type hldsFixtureResult struct {
	Info        hldsInfo
	Queries     int
	Listener    bool
	LocalUDP    *bool
	PortEcho    bool
	LoopbackA2S *bool
	PostMap     *bool
}

// Before HLDS owns the game port, verify the Windows IP stack's
// same-address UDP delivery using a temporary socket on exactly that
// overlay address and port. This is diagnostic, not game evidence.
func hldsSelfUDP(localIP string, port int, marker []byte) error {
	ip := net.ParseIP(localIP).To4()
	if ip == nil || port < 0 || port > 65535 || len(marker) == 0 || len(marker) > 128 {
		return errors.New("invalid local UDP diagnostic")
	}
	server, err := net.ListenUDP("udp4", &net.UDPAddr{IP: ip, Port: port})
	if err != nil {
		return err
	}
	defer server.Close()
	client, err := net.DialUDP("udp4", &net.UDPAddr{IP: ip}, server.LocalAddr().(*net.UDPAddr))
	if err != nil {
		return err
	}
	defer client.Close()
	deadline := time.Now().Add(3 * time.Second)
	if err = server.SetDeadline(deadline); err != nil {
		return err
	}
	if err = client.SetDeadline(deadline); err != nil {
		return err
	}
	if _, err = client.Write(marker); err != nil {
		return err
	}
	buf := make([]byte, 256)
	n, from, err := server.ReadFromUDP(buf)
	if err != nil {
		return err
	}
	if !from.IP.Equal(ip) || !bytes.Equal(buf[:n], marker) {
		return errors.New("unexpected local UDP diagnostic payload or source")
	}
	if _, err = server.WriteToUDP(buf[:n], from); err != nil {
		return err
	}
	n, err = client.Read(buf)
	if err != nil {
		return err
	}
	if !bytes.Equal(buf[:n], marker) {
		return errors.New("local UDP echo mismatch")
	}
	return nil
}

func TestHLDSSelfUDP(t *testing.T) {
	if err := hldsSelfUDP("127.0.0.1", 0, []byte("fixture-local-udp")); err != nil {
		t.Fatal(err)
	}
	if err := hldsSelfUDP("invalid", 0, []byte("fixture")); err == nil {
		t.Fatal("invalid address accepted")
	}
}

var a2sHeader = []byte{255, 255, 255, 255}

type hldsInfo struct {
	Format     string `json:"format"`
	Name       string `json:"name"`
	Map        string `json:"map"`
	Folder     string `json:"folder"`
	Game       string `json:"game"`
	Protocol   int    `json:"protocol"`
	AppID      int    `json:"appId,omitempty"`
	Players    int    `json:"players"`
	MaxPlayers int    `json:"maxPlayers"`
	Dedicated  bool   `json:"dedicated"`
	Windows    bool   `json:"windows"`
}

// Parse the two real Valve server-info formats. This intentionally accepts
// neither arbitrary UDP echoes nor fragmented/multi-packet info responses.
func parseHLDSInfo(data []byte) (hldsInfo, error) {
	var info hldsInfo
	bad := errors.New("invalid A2S_INFO response")
	if len(data) < 6 || !bytes.Equal(data[:4], a2sHeader) {
		return info, bad
	}
	typ := data[4]
	data = data[5:]
	readString := func() (string, bool) {
		n := bytes.IndexByte(data, 0)
		if n < 0 || n > 512 {
			return "", false
		}
		s := string(data[:n])
		data = data[n+1:]
		return s, true
	}
	switch typ {
	case 'I':
		info.Format = "source"
		info.Protocol = int(data[0])
		data = data[1:]
	case 'm':
		info.Format = "goldsrc"
		if _, ok := readString(); !ok {
			return info, bad
		}
	default:
		return info, bad
	}
	for _, field := range []*string{&info.Name, &info.Map, &info.Folder, &info.Game} {
		s, ok := readString()
		if !ok {
			return info, bad
		}
		*field = s
	}
	if typ == 'I' {
		// App ID, players, maximum, bots, type, OS, password, VAC.
		if len(data) < 10 {
			return info, bad
		}
		info.AppID = int(binary.LittleEndian.Uint16(data[:2]))
		info.Players, info.MaxPlayers = int(data[2]), int(data[3])
		info.Dedicated, info.Windows = data[5] == 'd', data[6] == 'w'
		data = data[9:]
		if _, ok := readString(); !ok { // required server version string
			return info, bad
		}
	} else {
		// Players, maximum, protocol, type, OS, password, mod indicator.
		if len(data) < 7 {
			return info, bad
		}
		info.Players, info.MaxPlayers, info.Protocol = int(data[0]), int(data[1]), int(data[2])
		info.Dedicated, info.Windows = data[3] == 'd', data[4] == 'w'
	}
	return info, nil
}

func validateHLDSInfo(info hldsInfo, expectedName string) error {
	if info.Name != expectedName || info.Map != "de_dust2" || info.Folder != "cstrike" ||
		info.Game == "" || info.Protocol < 1 || info.Protocol > 255 || !info.Dedicated ||
		!info.Windows || info.Players != 0 || info.MaxPlayers < 2 {
		return errors.New("unexpected CS 1.6 dedicated server identity or state")
	}
	return nil
}

// Only queried by the CI fixture against its own authorized room host.
// Challenge responses are handled on the same socket and never reused
// for other hosts. Bound the number of datagrams, challenges, and time.
func queryA2S(conn *net.UDPConn, request []byte, player bool) ([]byte, error) {
	if err := conn.SetDeadline(time.Now().Add(4 * time.Second)); err != nil {
		return nil, err
	}
	if _, err := conn.Write(request); err != nil {
		return nil, err
	}
	challenges := 0
	received := 0
	var lastType byte
	buf := make([]byte, 4096)
	for i := 0; i < 12; i++ {
		n, err := conn.Read(buf)
		if err != nil {
			return nil, fmt.Errorf("received=%d challenges=%d lastType=0x%02x: %w", received, challenges, lastType, err)
		}
		received++
		b := buf[:n]
		if n < 5 || !bytes.Equal(b[:4], a2sHeader) {
			continue
		}
		lastType = b[4]
		if b[4] == 'A' {
			if n != 9 || challenges >= 2 {
				return nil, errors.New("invalid/repeated A2S challenge")
			}
			challenges++
			next := append([]byte(nil), request...)
			if player {
				if len(next) != 9 {
					return nil, errors.New("invalid A2S_PLAYER request")
				}
				copy(next[5:], b[5:9])
			} else {
				next = append(next, b[5:9]...)
			}
			if _, err := conn.Write(next); err != nil {
				return nil, err
			}
			continue
		}
		if (!player && (b[4] == 'I' || b[4] == 'm')) || (player && b[4] == 'D') {
			return append([]byte(nil), b...), nil
		}
	}
	return nil, errors.New("expected A2S response not received")
}

func hldsQuery(localIP, remoteIP, expectedName string, port int) (hldsInfo, time.Duration, error) {
	var info hldsInfo
	local, remote := net.ParseIP(localIP).To4(), net.ParseIP(remoteIP).To4()
	if local == nil || remote == nil || port < 1 || port > 65535 {
		return info, 0, errors.New("invalid fixture UDP address")
	}
	open := func() (*net.UDPConn, error) {
		return net.DialUDP("udp4", &net.UDPAddr{IP: local}, &net.UDPAddr{IP: remote, Port: port})
	}
	start := time.Now()
	conn, err := open()
	if err != nil {
		return info, 0, err
	}
	defer conn.Close()
	req := append(append([]byte(nil), a2sHeader...), 'T')
	req = append(req, []byte("Source Engine Query\x00")...)
	reply, err := queryA2S(conn, req, false)
	if err != nil {
		return info, 0, fmt.Errorf("A2S_INFO: %w", err)
	}
	info, err = parseHLDSInfo(reply)
	if err != nil {
		return info, 0, err
	}
	if err = validateHLDSInfo(info, expectedName); err != nil {
		return info, 0, err
	}
	// The empty fixture server's player list must be a real valid response.
	// A separate socket avoids mistaking an unsolicited extra INFO reply
	// for a player-list response.
	players, err := open()
	if err != nil {
		return info, 0, err
	}
	defer players.Close()
	reply, err = queryA2S(players, []byte{255, 255, 255, 255, 'U', 255, 255, 255, 255}, true)
	if err != nil {
		return info, 0, fmt.Errorf("A2S_PLAYER: %w", err)
	}
	if len(reply) != 6 || reply[5] != 0 {
		return info, 0, errors.New("unexpected non-empty or malformed player list")
	}
	return info, time.Since(start), nil
}

func hldsInfoPacket(name string, legacy bool) []byte {
	p := append([]byte(nil), a2sHeader...)
	if legacy {
		p = append(p, 'm')
		p = append(p, []byte("127.0.0.1:27015\x00")...)
	} else {
		p = append(p, 'I', 48)
	}
	for _, s := range []string{name, "de_dust2", "cstrike", "Counter-Strike"} {
		p = append(p, []byte(s)...)
		p = append(p, 0)
	}
	if legacy {
		return append(p, 0, 4, 48, 'd', 'w', 0, 0, 0, 0)
	}
	return append(p, 10, 0, 0, 4, 0, 'd', 'w', 0, 0, '1', '.', '0', 0)
}

func TestHLDSInfoParser(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		p := hldsInfoPacket("BattleEX-CI-test", legacy)
		info, err := parseHLDSInfo(p)
		if err != nil || validateHLDSInfo(info, "BattleEX-CI-test") != nil {
			t.Fatalf("valid format rejected: %+v %v", info, err)
		}
		if validateHLDSInfo(info, "wrong-name") == nil {
			t.Fatal("unrelated server accepted")
		}
		info.Folder = "valve"
		if validateHLDSInfo(info, "BattleEX-CI-test") == nil {
			t.Fatal("wrong mod accepted")
		}
		for n := 0; n < 6; n++ {
			if _, err := parseHLDSInfo(p[:n]); err == nil {
				t.Fatal("short header accepted")
			}
		}
	}
	if _, err := parseHLDSInfo([]byte("fake UDP echo")); err == nil {
		t.Fatal("echo accepted")
	}
}

func TestHLDSA2SChallengeLoopback(t *testing.T) {
	server, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	_ = server.SetDeadline(time.Now().Add(5 * time.Second))
	done := make(chan error, 1)
	go func() {
		b := make([]byte, 512)
		challenge := []byte{17, 23, 41, 59}
		for _, typ := range []byte{'T', 'U'} {
			n, from, e := server.ReadFromUDP(b)
			if e != nil {
				done <- e
				return
			}
			if n < 5 || b[4] != typ {
				done <- errors.New("unexpected request")
				return
			}
			reply := append(append(append([]byte(nil), a2sHeader...), 'A'), challenge...)
			if _, e = server.WriteToUDP(reply, from); e != nil {
				done <- e
				return
			}
			n, from, e = server.ReadFromUDP(b)
			if e != nil {
				done <- e
				return
			}
			if n < 9 || b[4] != typ || !bytes.Equal(b[n-4:n], challenge) {
				done <- errors.New("challenge missing")
				return
			}
			if typ == 'T' {
				reply = hldsInfoPacket("BattleEX-CI-test", false)
			} else {
				reply = []byte{255, 255, 255, 255, 'D', 0}
			}
			if _, e = server.WriteToUDP(reply, from); e != nil {
				done <- e
				return
			}
		}
		done <- nil
	}()
	info, _, err := hldsQuery("127.0.0.1", "127.0.0.1", "BattleEX-CI-test", server.LocalAddr().(*net.UDPAddr).Port)
	if err != nil {
		t.Fatal(err)
	}
	if info.Protocol != 48 {
		t.Fatal("unexpected protocol")
	}
	if err = <-done; err != nil {
		t.Fatal(err)
	}
}
