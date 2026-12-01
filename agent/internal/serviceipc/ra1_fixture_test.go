package serviceipc

import (
	"crypto/sha1"
	"encoding/binary"
	"encoding/hex"
	"fmt"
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

// CIDR complement of the authorized remote IPv4. Scope firewall blocks
// to the reviewed executable, never to the whole runner.
func ra1OutsidePeer(peer string) ([]string, error) {
	a, err := netip.ParseAddr(peer)
	if err != nil || !a.Is4() {
		return nil, fmt.Errorf("invalid IPv4 peer")
	}
	bits := binary.BigEndian.Uint32(a.AsSlice())
	out := make([]string, 0, 33)
	for n := 1; n <= 32; n++ {
		flip := uint32(1) << uint(32-n)
		v := (bits ^ flip) & (^uint32(0) << uint(32-n))
		var b [4]byte
		binary.BigEndian.PutUint32(b[:], v)
		out = append(out, netip.PrefixFrom(netip.AddrFrom4(b), n).String())
	}
	return append(out, "::/0"), nil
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
	for _, ip := range []string{"10.160.1.1", "10.160.1.2", "10.160.1.3", "127.0.0.1", "8.8.8.8", "::1", "2001:db8::1"} {
		hit := false
		for _, p := range outside {
			if netip.MustParsePrefix(p).Contains(netip.MustParseAddr(ip)) {
				hit = true
			}
		}
		if hit == (ip == "10.160.1.2") {
			t.Fatalf("bad peer guard for %s", ip)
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
