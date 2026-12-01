//go:build windows

package serviceipc

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Run only the legitimate anonymous HLDS server. The other Windows
// peer is a query-protocol test client, not a licensed CS 1.6 player.
func runHLDSFixture(t *testing.T, role, localIP, remoteIP, nonce string, barrier func(string)) hldsInfo {
	t.Helper()
	if net.ParseIP(localIP).To4() == nil || net.ParseIP(remoteIP).To4() == nil || len(nonce) != 32 {
		t.Fatal("invalid signed room addresses or fixture nonce")
	}
	name := "BattleEX-CS16-" + nonce[:16]
	target := remoteIP
	var cmd *exec.Cmd
	var done chan error
	if role == "a" {
		root := os.Getenv("BATTLE_CI_HLDS_DIR")
		if root == "" {
			t.Fatal("official HLDS install not available")
		}
		for _, path := range []string{"hlds.exe", "cstrike/dlls/mp.dll", "cstrike/maps/de_dust2.bsp"} {
			st, err := os.Stat(filepath.Join(root, path))
			if err != nil || st.Size() == 0 {
				t.Fatalf("official install missing %s", path)
			}
		}
		rule := "Battle EX G4 private CS16 HLDS"
		args := []string{"advfirewall", "firewall", "add", "rule", "name=" + rule, "dir=in", "action=allow",
			"protocol=UDP", "localport=27015", "localip=" + localIP, "remoteip=" + remoteIP, "profile=any"}
		if out, err := exec.Command("netsh", args...).CombinedOutput(); err != nil {
			t.Fatalf("scoped HLDS firewall rule: %v (%s)", err, out)
		}
		t.Cleanup(func() { _ = exec.Command("netsh", "advfirewall", "firewall", "delete", "rule", "name="+rule).Run() })
		logPath := filepath.Join(t.TempDir(), "hlds-console.log")
		output, err := os.Create(logPath)
		if err != nil {
			t.Fatal(err)
		}
		// The exact overlay bind and sv_lan/nomaster keep the fixture
		// private. Do not modify VAC, use patches, or emulate login.
		cmd = exec.Command(filepath.Join(root, "hlds.exe"), "-console", "-game", "cstrike", "-ip", localIP,
			"-port", "27015", "-nomaster", "+sv_lan", "1", "+maxplayers", "4", "+map", "de_dust2", "+hostname", name)
		cmd.Dir = root
		for _, item := range os.Environ() {
			key, _, _ := strings.Cut(item, "=")
			key = strings.ToUpper(key)
			if strings.HasPrefix(key, "BATTLE_") || strings.HasPrefix(key, "GITHUB_") || strings.HasPrefix(key, "ACTIONS_") ||
				key == "GH_TOKEN" || key == "GITHUB_TOKEN" {
				continue
			}
			cmd.Env = append(cmd.Env, item)
		}
		cmd.Stdout, cmd.Stderr = output, output
		if err = cmd.Start(); err != nil {
			output.Close()
			t.Fatal("start official HLDS", err)
		}
		done = make(chan error, 1)
		go func() { e := cmd.Wait(); output.Close(); done <- e; close(done) }()
		t.Cleanup(func() {
			_ = cmd.Process.Kill()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Error("HLDS did not exit")
			}
			if t.Failed() {
				raw, _ := os.ReadFile(logPath)
				log := strings.ReplaceAll(string(raw), nonce, "[fixture]")
				if len(log) > 5000 {
					log = log[len(log)-5000:]
				}
				t.Logf("official HLDS console tail: %s", log)
			}
		})
		target = localIP
		var lastErr error
		ready := false
		for deadline := time.Now().Add(90 * time.Second); time.Now().Before(deadline); {
			select {
			case e := <-done:
				t.Fatalf("official HLDS exited before query ready: %v", e)
			default:
			}
			_, _, lastErr = hldsQuery(localIP, target, name, 27015)
			if lastErr == nil {
				ready = true
				break
			}
			time.Sleep(500 * time.Millisecond)
		}
		if !ready {
			t.Fatalf("official HLDS not query-ready: %v", lastErr)
		}
		// Confirm the listening endpoint belongs to the actual process,
		// bound to the authorized IPv4, not a wildcard or public address.
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		script := fmt.Sprintf("$rows=@(Get-NetUDPEndpoint -OwningProcess %d -LocalPort 27015 -ErrorAction Stop | Select-Object -ExpandProperty LocalAddress); if($rows.Count -ne 1 -or $rows[0] -ne '%s'){throw 'HLDS not exclusively bound to expected overlay IPv4'}", cmd.Process.Pid, localIP)
		if out, err := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", script).CombinedOutput(); err != nil {
			t.Fatalf("verify private HLDS UDP endpoint: %v (%s)", err, out)
		}
		t.Log("PASS: official Valve HLDS running de_dust2 on authorized overlay address")
	} else if role != "b" {
		t.Fatal("invalid HLDS fixture role")
	}
	barrier("hlds-ready")
	var result hldsInfo
	var timings []float64
	for i := 1; i <= hldsQueryRounds; i++ {
		if i > 1 {
			time.Sleep(5 * time.Second)
		}
		var err error
		var elapsed time.Duration
		success := false
		for deadline := time.Now().Add(25 * time.Second); time.Now().Before(deadline); {
			if done != nil {
				select {
				case e := <-done:
					t.Fatalf("official HLDS stopped: %v", e)
				default:
				}
			}
			result, elapsed, err = hldsQuery(localIP, target, name, 27015)
			if err == nil {
				success = true
				break
			}
			time.Sleep(500 * time.Millisecond)
		}
		if !success {
			t.Fatalf("official HLDS A2S_INFO/A2S_PLAYER round %d failed: %v", i, err)
		}
		timings = append(timings, float64(elapsed.Microseconds())/1000)
		t.Logf("PASS: actual HLDS %s query %d/%d, protocol=%d map=%s folder=%s format=%s",
			map[bool]string{true: "local", false: "remote overlay"}[role == "a"], i, hldsQueryRounds, result.Protocol, result.Map, result.Folder, result.Format)
		barrier(fmt.Sprintf("hlds-query-%d", i))
	}
	// No raw server settings, game files or credentials in artifacts.
	result.Name = "verified-fixture-name"
	evidence := map[string]any{"game": "Counter-Strike 1.6", "role": role, "queryCount": hldsQueryRounds,
		"serverStarted": role == "a", "info": result, "playerListVerified": true,
		"clientGameplay": false, "queryMilliseconds": timings, "transport": "forced-wss"}
	raw, err := json.MarshalIndent(evidence, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	dir := os.Getenv("BATTLE_DUAL_GAME_EVIDENCE")
	if dir == "" {
		t.Fatal("missing HLDS evidence directory")
	}
	if err = os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "hlds-query.json"), append(raw, '\n'), 0600); err != nil {
		t.Fatal(err)
	}
	return result
}
