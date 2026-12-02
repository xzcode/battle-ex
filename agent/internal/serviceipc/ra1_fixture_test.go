package serviceipc

import (
	"crypto/sha1"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"net"
	"net/netip"
	"strings"
	"testing"
)

const ra1ExecutableSHA = "28babe3f366d1919a5394804b4100f8ac67d0b6028a1112401c348e7f018c8a4"
const ra1MapSHA = "905b9fd1b4a114df887204dbe5a473a8ef472d8e7a4519ba34c246360769b9ff"
const ra1PackageSHA = "9fa4dc2a3c2daaceef010832bf1b3d7fbb9f7e3a8e7b72c7642bbb2dde299a16"
const ra1Port = 1234
const ra1Rounds = 3
const ra1Interval = 20
const ra1MinReplayGrowth = 256
const ra1MinTrafficGrowth = 2048

// Use the published original-engine spawner's settings. No CnCNet
// tunnel, public lobby, public server, AI substitute or injected DLL.
func ra1SpawnConfig(role, localIP, remoteIP, nonce string, mapBytes []byte) (string, error) {
	local, err := netip.ParseAddr(localIP)
	if err != nil || !local.Is4() || !local.IsPrivate() {
		return "", fmt.Errorf("invalid local IPv4")
	}
	remote, err := netip.ParseAddr(remoteIP)
	if err != nil || !remote.Is4() || !remote.IsPrivate() || remote == local || netip.PrefixFrom(local, 24).Masked() != netip.PrefixFrom(remote, 24).Masked() {
		return "", fmt.Errorf("invalid remote IPv4")
	}
	n, err := hex.DecodeString(nonce)
	if err != nil || len(n) != 16 {
		return "", fmt.Errorf("invalid fixture nonce")
	}
	if role != "a" && role != "b" {
		return "", fmt.Errorf("invalid RA1 role")
	}
	gameID := binary.LittleEndian.Uint32(n[:4]) & 0x7fffffff
	if gameID == 0 {
		gameID = 1
	}
	seed := binary.LittleEndian.Uint32(n[4:8]) & 0x7fffffff
	if seed == 0 {
		seed = 1
	}
	name, other, side, otherSide, color, otherColor, host := "BEXA", "BEXB", 0, 2, 0, 1, "Yes"
	if role == "b" {
		name, other, side, otherSide, color, otherColor, host = other, name, otherSide, side, otherColor, color, "No"
	}
	mapHash := sha1.Sum(mapBytes) // upstream spawner metadata uses SHA-1; integrity uses pinned SHA-256.
	return fmt.Sprintf("[Settings]\r\nName=%s\r\nColor=%d\r\nSide=%d\r\nPort=%d\r\nScenario=spawnmap.ini\r\nMapHash=%x\r\nGameID=%d\r\nSeed=%d\r\nHost=%s\r\nIsHost=%s\r\nIsSinglePlayer=No\r\nAIPlayers=0\r\nAIDifficulty=2\r\nBases=Yes\r\nCredits=10000\r\nUnitCount=1\r\nTechLevel=10\r\nCrates=No\r\nOreRegenerates=Yes\r\nShroudRegrows=No\r\nCaptureTheFlag=No\r\nAftermath=No\r\nGameSpeed=1\r\nNetworkVersionProtocol=0\r\nFrameSendRate=4\r\nQuickMatch=No\r\nrecording_mode=1\r\n\r\n[Other1]\r\nName=%s\r\nColor=%d\r\nSide=%d\r\nIp=%s\r\nPort=%d\r\n\r\n[Tunnel]\r\nPort=0\r\n",
		name, color, side, ra1Port, mapHash, gameID, seed, host, host, other, otherColor, otherSide, remote, ra1Port), nil
}

// The two IPv4 intervals were accepted and read back on both native
// runners. Keep them unchanged. IPv6 is denied in the native WFP
// address-family layers instead of an invalid NetSecurity range.
func ra1OutsidePeer(peer string) ([]string, error) {
	a, err := netip.ParseAddr(peer)
	if err != nil || !a.Is4() || !a.IsPrivate() {
		return nil, fmt.Errorf("invalid private IPv4 peer")
	}
	return []string{
		"0.0.0.1-" + a.Prev().String(),
		a.Next().String() + "-255.255.255.255",
	}, nil
}

// Compare address intervals rather than relying on Windows' textual
// representation. IPv4 /32 and /128 forms can be canonicalized by
// the underlying provider to a single address.
func ra1AddressInterval(value string) (first, last netip.Addr, err error) {
	if lo, hi, ok := strings.Cut(value, "-"); ok {
		first, err = netip.ParseAddr(strings.TrimSpace(lo))
		if err != nil {
			return
		}
		last, err = netip.ParseAddr(strings.TrimSpace(hi))
		if err != nil {
			return
		}
		if first.BitLen() != last.BitLen() || first.Compare(last) > 0 {
			err = fmt.Errorf("invalid address interval")
		}
		return
	}
	if addr, e := netip.ParseAddr(strings.TrimSpace(value)); e == nil {
		return addr, addr, nil
	}
	// Windows often serializes exact addresses as /32 or /128.
	// Also accept equivalent CIDRs (including IPv4 dotted masks).
	addr, mask, ok := strings.Cut(strings.TrimSpace(value), "/")
	if !ok {
		return first, last, fmt.Errorf("invalid firewall address")
	}
	if m, e := netip.ParseAddr(mask); e == nil && m.Is4() {
		ones, bits := net.IPMask(m.AsSlice()).Size()
		if bits != 32 {
			return first, last, fmt.Errorf("invalid firewall netmask")
		}
		value = fmt.Sprintf("%s/%d", addr, ones)
	}
	prefix, e := netip.ParsePrefix(value)
	if e != nil {
		return first, last, e
	}
	prefix = prefix.Masked()
	first = prefix.Addr()
	raw := first.AsSlice()
	for bit := prefix.Bits(); bit < first.BitLen(); bit++ {
		raw[bit/8] |= 1 << uint(7-bit%8)
	}
	last, ok = netip.AddrFromSlice(raw)
	if !ok {
		err = fmt.Errorf("invalid address range")
	}
	return
}

func ra1EquivalentAddressFilter(actual, expected string) bool {
	a, b, e := ra1AddressInterval(actual)
	c, d, f := ra1AddressInterval(expected)
	return e == nil && f == nil && a == c && b == d
}

type ra1Window struct {
	Replay int64
	Tx, Rx uint64
}

func ra1Growth(before, after ra1Window) bool {
	return after.Replay >= before.Replay+ra1MinReplayGrowth &&
		after.Tx >= before.Tx && after.Tx-before.Tx >= ra1MinTrafficGrowth &&
		after.Rx >= before.Rx && after.Rx-before.Rx >= ra1MinTrafficGrowth
}

func TestRA1SpawnAndGuard(t *testing.T) {
	nonce := "0123456789abcdef0123456789abcdef"
	a, e := ra1SpawnConfig("a", "10.160.1.1", "10.160.1.2", nonce, []byte("map"))
	if e != nil {
		t.Fatal(e)
	}
	b, e := ra1SpawnConfig("b", "10.160.1.2", "10.160.1.1", nonce, []byte("map"))
	if e != nil {
		t.Fatal(e)
	}
	for _, x := range []string{"Name=BEXA\r\n", "[Other1]\r\nName=BEXB\r\n", "Ip=10.160.1.2\r\n", "AIPlayers=0\r\n", "recording_mode=1\r\n", "[Tunnel]\r\nPort=0\r\n"} {
		if !strings.Contains(a, x) {
			t.Fatalf("missing %q", x)
		}
	}
	if !strings.Contains(b, "[Other1]\r\nName=BEXA\r\n") || !strings.Contains(b, "Ip=10.160.1.1\r\n") {
		t.Fatal("not reciprocal")
	}
	for _, key := range []string{"Seed=", "GameID=", "MapHash="} {
		get := func(s string) string {
			for _, l := range strings.Split(s, "\r\n") {
				if strings.HasPrefix(l, key) {
					return l
				}
			}
			return ""
		}
		if get(a) == "" || get(a) != get(b) {
			t.Fatalf("mismatched shared %s", key)
		}
	}
	if _, e = ra1SpawnConfig("a", "10.160.1.1", "10.160.2.2", nonce, nil); e == nil {
		t.Fatal("foreign subnet accepted")
	}
	outside, e := ra1OutsidePeer("10.160.1.2")
	if e != nil {
		t.Fatal(e)
	}
	if len(outside) != 2 {
		t.Fatal("unexpected firewall interval count")
	}
	for _, ip := range []string{"0.0.0.1", "10.160.1.1", "10.160.1.2", "10.160.1.3", "127.0.0.1", "8.8.8.8", "224.0.0.1", "255.255.255.255"} {
		a := netip.MustParseAddr(ip)
		hit := false
		for _, p := range outside {
			first, last, err := ra1AddressInterval(p)
			if err != nil {
				t.Fatal(err)
			}
			if a.BitLen() == first.BitLen() && first.Compare(a) <= 0 && last.Compare(a) >= 0 {
				hit = true
			}
		}
		if hit == (ip == "10.160.1.2") {
			t.Fatalf("bad peer guard for %s", ip)
		}
	}
	for _, invalid := range []string{"0.0.0.0", "1.2.3.4", "::1", "255.255.255.255"} {
		if _, err := ra1OutsidePeer(invalid); err == nil {
			t.Fatalf("invalid peer accepted: %s", invalid)
		}
	}
}

func TestRA1FirewallAddressReadback(t *testing.T) {
	for _, pair := range [][2]string{
		{"10.160.1.2/32", "10.160.1.2"},
		{"10.160.1.2/255.255.255.255", "10.160.1.2"},
		{"10.160.1.0/255.255.255.0", "10.160.1.0-10.160.1.255"},
		{"2001:db8::/126", "2001:db8::-2001:db8::3"},
		{"0.0.0.1-10.160.1.1", "0.0.0.1-10.160.1.1"},
		{"::1-ffff:ffff:ffff:ffff:ffff:ffff:ffff:ffff", "::1-ffff:ffff:ffff:ffff:ffff:ffff:ffff:ffff"},
	} {
		if !ra1EquivalentAddressFilter(pair[0], pair[1]) {
			t.Fatalf("equivalent filter rejected: %v", pair)
		}
	}
	for _, pair := range [][2]string{{"Any", "10.160.1.2"}, {"10.160.1.0/24", "10.160.1.2"}, {"10.160.1.3-10.160.1.1", "10.160.1.2"}, {"::/0", "10.160.1.2"}} {
		if ra1EquivalentAddressFilter(pair[0], pair[1]) {
			t.Fatalf("invalid or broadened filter accepted: %v", pair)
		}
	}
}
func TestRA1GrowthRequiresRecordAndBidirectionalTraffic(t *testing.T) {
	base := ra1Window{100, 200, 300}
	if !ra1Growth(base, ra1Window{400, 2400, 2500}) {
		t.Fatal("valid growth rejected")
	}
	for _, bad := range []ra1Window{{100, 2400, 2500}, {400, 2400, 300}, {400, 100, 2500}, {400, 2400, 100}} {
		if ra1Growth(base, bad) {
			t.Fatal("non-growing/reset counters accepted")
		}
	}
}

// ra1DDrawConfig preserves the reviewed distribution's own compatibility
// defaults and game-specific sections. Only the three rendering options
// required for the disposable Windows fixture are changed.
func ra1DDrawConfig(stock []byte) ([]byte, error) {
	text := strings.ReplaceAll(string(stock), "\r\n", "\n")
	lines := strings.Split(text, "\n")
	want := map[string]string{"windowed": "true", "fullscreen": "false", "renderer": "gdi"}
	seen := map[string]bool{}
	section := ""
	for i, line := range lines {
		s := strings.TrimSpace(line)
		if strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]") {
			section = strings.ToLower(strings.TrimSpace(s[1 : len(s)-1]))
			continue
		}
		if section != "ddraw" || strings.HasPrefix(s, ";") || strings.HasPrefix(s, "#") {
			continue
		}
		key, _, ok := strings.Cut(s, "=")
		key = strings.ToLower(strings.TrimSpace(key))
		value, selected := want[key]
		if !ok || !selected {
			continue
		}
		if seen[key] {
			return nil, fmt.Errorf("duplicate stock ddraw setting %s", key)
		}
		seen[key] = true
		lines[i] = key + "=" + value
	}
	if len(seen) != len(want) {
		return nil, fmt.Errorf("incomplete stock ddraw configuration")
	}
	return []byte(strings.Join(lines, "\r\n")), nil
}

func TestRA1DDrawPreservesStockCompatibility(t *testing.T) {
	stock := "[ddraw]\r\nwindowed=false\r\nfullscreen=false\r\nrenderer=auto\r\nhandlemouse=true\r\nnoactivateapp=false\r\n; stock comment\r\n[ra95]\r\nmaxgameticks=120\r\n"
	got, err := ra1DDrawConfig([]byte(stock))
	want := strings.Replace(strings.Replace(stock, "windowed=false", "windowed=true", 1), "renderer=auto", "renderer=gdi", 1)
	if err != nil || string(got) != want {
		t.Fatalf("stock renderer settings not preserved: %v %q", err, got)
	}
	for _, invalid := range []string{"[ddraw]\nwindowed=false\n", stock + "[ddraw]\nrenderer=auto\n"} {
		if _, err := ra1DDrawConfig([]byte(invalid)); err == nil {
			t.Fatal("incomplete or ambiguous stock renderer configuration accepted")
		}
	}
}

// Classify only known startup error patterns; raw third-party window text,
// addresses, paths, and arbitrary messages are never put in CI logs.
func ra1WindowMessageKind(message string) string {
	s := strings.ToLower(strings.TrimSpace(message))
	switch {
	case s == "":
		return "empty"
	case strings.Contains(s, "primary video buffer"):
		return "video-buffer"
	case strings.Contains(s, "video mode"), strings.Contains(s, "display mode"):
		return "video-mode"
	case strings.Contains(s, "unable to read scenario"), strings.Contains(s, "scenario not found"):
		return "scenario"
	case strings.Contains(s, "please insert"), strings.Contains(s, "cd-rom"):
		return "disc-request"
	case strings.Contains(s, "version of windows"):
		return "windows-version"
	case strings.Contains(s, "missing"), strings.Contains(s, "file not found"):
		return "missing-content"
	case strings.Contains(s, "other system not responding"):
		return "peer-unresponsive"
	case strings.Contains(s, "winsock"), strings.Contains(s, "network error"):
		return "network-error"
	case strings.Contains(s, "error"), strings.Contains(s, "fatal"), strings.Contains(s, "exception"), strings.Contains(s, "failed"), strings.Contains(s, "cannot"):
		return "generic-error"
	case s == "red alert", s == "command & conquer red alert", s == "command & conquer: red alert":
		return "game-title"
	default:
		return "unclassified"
	}
}

func TestRA1WindowMessageClassification(t *testing.T) {
	for _, item := range []struct{ raw, want string }{
		{"Error - Unable to allocate primary video buffer", "video-buffer"},
		{"Unable to set video mode", "video-mode"},
		{"Unable to read scenario", "scenario"},
		{"Please insert the CD-ROM", "disc-request"},
		{"Other system not responding", "peer-unresponsive"},
		{"Red Alert", "game-title"},
		{"some private path or remote address", "unclassified"},
		{"", "empty"},
	} {
		if got := ra1WindowMessageKind(item.raw); got != item.want {
			t.Fatalf("unexpected startup category %q, wanted %q", got, item.want)
		}
	}
}
