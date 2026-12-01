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
	"sort"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// HLDS uses Windows console APIs, not necessarily stdout/stderr byte
// streams. CreateProcess with a fresh console and without
// STARTF_USESTDHANDLES gives the unmodified executable real console
// handles. Go exec.Cmd's redirected handles are unsuitable here.
type hldsProcess struct {
	handle windows.Handle
	pid    uint32
}

func startHLDSConsole(root, localIP, name string) (*hldsProcess, error) {
	exe := filepath.Join(root, "hlds.exe")
	args := []string{exe, "-console", "-condebug", "-game", "cstrike",
		"-ip", localIP, "-port", "27015", "-nomaster",
		"+ip", localIP, "+port", "27015", "+sv_lan", "1",
		"+maxplayers", "4", "+hostname", name, "+map", "de_dust2"}
	for i, arg := range args {
		args[i] = syscall.EscapeArg(arg)
	}
	app, err := windows.UTF16PtrFromString(exe)
	if err != nil {
		return nil, err
	}
	line, err := windows.UTF16PtrFromString(strings.Join(args, " "))
	if err != nil {
		return nil, err
	}
	dir, err := windows.UTF16PtrFromString(root)
	if err != nil {
		return nil, err
	}
	// Do not expose Battle EX bearer tokens or workflow credentials.
	var env []string
	for _, item := range os.Environ() {
		key, _, _ := strings.Cut(item, "=")
		key = strings.ToUpper(key)
		if strings.HasPrefix(key, "BATTLE_") || strings.HasPrefix(key, "GITHUB_") ||
			strings.HasPrefix(key, "ACTIONS_") || key == "GH_TOKEN" || key == "GITHUB_TOKEN" {
			continue
		}
		env = append(env, item)
	}
	sort.Slice(env, func(i, j int) bool { return strings.ToUpper(env[i]) < strings.ToUpper(env[j]) })
	var block []uint16
	for _, item := range env {
		value, err := windows.UTF16FromString(item)
		if err != nil {
			return nil, err
		}
		block = append(block, value...)
	}
	block = append(block, 0)
	if len(block) == 1 {
		block = append(block, 0)
	}
	var startup windows.StartupInfo
	startup.Cb = uint32(unsafe.Sizeof(startup))
	var proc windows.ProcessInformation
	err = windows.CreateProcess(app, line, nil, nil, false,
		windows.CREATE_NEW_CONSOLE|windows.CREATE_UNICODE_ENVIRONMENT,
		&block[0], dir, &startup, &proc)
	if err != nil {
		return nil, err
	}
	_ = windows.CloseHandle(proc.Thread)
	return &hldsProcess{handle: proc.Process, pid: proc.ProcessId}, nil
}

func (p *hldsProcess) alive() error {
	wait, err := windows.WaitForSingleObject(p.handle, 0)
	if err != nil {
		return err
	}
	if wait == uint32(windows.WAIT_TIMEOUT) {
		return nil
	}
	if wait != windows.WAIT_OBJECT_0 {
		return fmt.Errorf("unexpected HLDS wait result %d", wait)
	}
	var exit uint32
	if err = windows.GetExitCodeProcess(p.handle, &exit); err != nil {
		return err
	}
	return fmt.Errorf("official HLDS exited (code=%d)", exit)
}

func (p *hldsProcess) close() error {
	defer windows.CloseHandle(p.handle)
	if wait, err := windows.WaitForSingleObject(p.handle, 0); err != nil {
		return err
	} else if wait == uint32(windows.WAIT_TIMEOUT) {
		if err = windows.TerminateProcess(p.handle, 1); err != nil {
			return err
		}
	}
	wait, err := windows.WaitForSingleObject(p.handle, 5000)
	if err != nil {
		return err
	}
	if wait != windows.WAIT_OBJECT_0 {
		return fmt.Errorf("official HLDS did not stop: wait=%d", wait)
	}
	return nil
}

// Inspect only this process's intended game port, never disclose
// other runner interfaces. Distinguish no listener from wrong binding.
func hldsEndpoint(pid uint32, localIP string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	script := fmt.Sprintf("$ErrorActionPreference='Stop'; $ProgressPreference='SilentlyContinue'; $rows=@(Get-NetUDPEndpoint -ErrorAction Stop | Where-Object { $_.OwningProcess -eq %d -and $_.LocalPort -eq 27015 } | Select-Object -ExpandProperty LocalAddress); if($rows.Count -eq 0){'missing'} elseif($rows.Count -eq 1 -and $rows[0] -eq '%s'){'exact'} else {'wrong-binding'}", pid, localIP)
	out, err := exec.CommandContext(ctx, "powershell.exe", "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", script).Output()
	if err != nil {
		return "", fmt.Errorf("HLDS endpoint inspection: %w", err)
	}
	state := strings.TrimSpace(string(out))
	if state != "missing" && state != "exact" && state != "wrong-binding" {
		return "", fmt.Errorf("unexpected HLDS endpoint inspection result")
	}
	return state, nil
}

func hldsConsoleTail(t *testing.T, root, name, nonce string) {
	t.Helper()
	found := false
	for _, rel := range []string{"qconsole.log", "cstrike/qconsole.log", "valve/qconsole.log"} {
		path := filepath.Join(root, rel)
		f, err := os.Open(path)
		if err != nil {
			continue
		}
		st, err := f.Stat()
		if err != nil {
			f.Close()
			continue
		}
		size := min(st.Size(), int64(5000))
		raw := make([]byte, size)
		n, _ := f.ReadAt(raw, st.Size()-size)
		f.Close()
		log := strings.NewReplacer(name, "[fixture-name]", nonce, "[fixture]").Replace(string(raw[:n]))
		t.Logf("HLDS %s tail: %s", rel, log)
		found = true
	}
	if !found {
		t.Log("HLDS -condebug log not produced; startup failure may precede engine initialization")
	}
}

// Run only the legitimate anonymous HLDS server. The other Windows
// peer is a query-protocol test client, not a licensed CS 1.6 player.
func runHLDSFixture(t *testing.T, role, localIP, remoteIP, nonce string, barrier func(string)) hldsFixtureResult {
	t.Helper()
	if net.ParseIP(localIP).To4() == nil || net.ParseIP(remoteIP).To4() == nil || len(nonce) != 32 {
		t.Fatal("invalid signed room addresses or fixture nonce")
	}
	name := "BattleEX-CS16-" + nonce[:16]
	var process *hldsProcess
	var result hldsFixtureResult
	if role == "a" {
		root := os.Getenv("BATTLE_CI_HLDS_DIR")
		expectedRoot := filepath.Join(os.Getenv("RUNNER_TEMP"), "battle-ex-hlds-ci", "server")
		if root == "" || !strings.EqualFold(filepath.Clean(root), filepath.Clean(expectedRoot)) {
			t.Fatal("official HLDS disposable install not available")
		}
		for _, path := range []string{"hlds.exe", "cstrike/dlls/mp.dll", "cstrike/maps/de_dust2.bsp"} {
			st, err := os.Stat(filepath.Join(root, path))
			if err != nil || st.Size() == 0 {
				t.Fatalf("official install missing %s", path)
			}
		}
		rule := "Battle EX G4 private CS16 HLDS"
		args := []string{"advfirewall", "firewall", "add", "rule", "name=" + rule, "dir=in", "action=allow",
			"protocol=UDP", "localport=27015", "localip=" + localIP, "remoteip=" + localIP + "," + remoteIP, "profile=any"}
		if out, err := exec.Command("netsh", args...).CombinedOutput(); err != nil {
			t.Fatalf("scoped HLDS firewall rule: %v (%s)", err, out)
		}
		defer func() {
			if err := exec.Command("netsh", "advfirewall", "firewall", "delete", "rule", "name="+rule).Run(); err != nil {
				t.Errorf("remove scoped HLDS firewall rule: %v", err)
			}
		}()
		localUDP := hldsSelfUDP(localIP, 27015, []byte("bex-hlds-self:"+nonce)) == nil
		result.LocalUDP = &localUDP
		t.Logf("HLDS diagnostic: same-address UDP echo on game port before engine startup=%t", localUDP)
		// Replace only the disposable install's stock server config so
		// map startup cannot overwrite the fixture identity or LAN mode.
		config := strings.Join([]string{
			"hostname " + name, "sv_lan 1", `sv_password ""`, `rcon_password ""`,
			"mp_timelimit 0", "mp_winlimit 0", "mp_maxrounds 0", "log on",
		}, "\n") + "\n"
		if err := os.WriteFile(filepath.Join(root, "cstrike", "server.cfg"), []byte(config), 0600); err != nil {
			t.Fatal(err)
		}
		var err error
		process, err = startHLDSConsole(root, localIP, name)
		if err != nil {
			t.Fatalf("start official HLDS independent console: %v", err)
		}
		defer func() {
			if e := process.close(); e != nil {
				t.Error(e)
			}
			if t.Failed() {
				hldsConsoleTail(t, root, name, nonce)
			}
		}()
		// Gate A: prove the engine owns the intended listener BEFORE
		// sending any query. No wildcard or physical-address fallback.
		var lastErr error
		var state string
		ready := false
		for deadline := time.Now().Add(65 * time.Second); time.Now().Before(deadline); {
			if err := process.alive(); err != nil {
				t.Fatal(err)
			}
			state, lastErr = hldsEndpoint(process.pid, localIP)
			if lastErr == nil && state == "wrong-binding" {
				t.Fatal("official HLDS bound UDP 27015 outside the authorized overlay address")
			}
			if lastErr == nil && state == "exact" {
				ready = true
				break
			}
			time.Sleep(750 * time.Millisecond)
		}
		if !ready {
			t.Fatalf("official HLDS did not create its overlay UDP listener: state=%s error=%v", state, lastErr)
		}
		result.Listener = true
		t.Log("PASS: official HLDS process owns exact signed overlay UDP listener")
	} else if role != "b" {
		t.Fatal("invalid HLDS fixture role")
	}
	// A self-query is not a prerequisite for a remote query. The
	// previous two attempts never exercised the intended remote path.
	// First test the actual second Windows host, without any concurrent
	// local query traffic. The server must own the same endpoint before
	// and after every successful remote query phase.
	requireListener := func() {
		t.Helper()
		if process == nil {
			return
		}
		if err := process.alive(); err != nil {
			t.Fatal(err)
		}
		if state, err := hldsEndpoint(process.pid, localIP); err != nil || state != "exact" {
			t.Fatalf("HLDS listener changed during query phases: state=%s error=%v", state, err)
		}
	}
	barrier("hlds-ready")
	var timings []float64
	for i := 1; i <= hldsQueryRounds; i++ {
		if process != nil {
			requireListener()
		} else {
			if i > 1 {
				time.Sleep(5 * time.Second)
			}
			var err error
			var elapsed time.Duration
			success := false
			for deadline := time.Now().Add(40 * time.Second); time.Now().Before(deadline); {
				result.Info, elapsed, err = hldsQuery(localIP, remoteIP, name, 27015)
				if err == nil {
					success = true
					break
				}
				time.Sleep(500 * time.Millisecond)
			}
			if !success {
				t.Fatalf("remote official HLDS A2S_INFO/A2S_PLAYER round %d failed: %v", i, err)
			}
			result.Queries++
			timings = append(timings, float64(elapsed.Microseconds())/1000)
			t.Logf("PASS: actual remote HLDS query %d/%d, protocol=%d map=%s folder=%s format=%s",
				i, hldsQueryRounds, result.Info.Protocol, result.Info.Map, result.Info.Folder, result.Info.Format)
		}
		barrier(fmt.Sprintf("hlds-query-%d", i))
		requireListener()
	}
	// Separate diagnostic after the remote gate, with the original
	// server still running. Record only successful complete responses.
	// A failed self-query is OPEN, never a local-query pass.
	if process != nil {
		for i := 1; i <= hldsQueryRounds; i++ {
			requireListener()
			info, elapsed, err := hldsQuery(localIP, localIP, name, 27015)
			if err != nil {
				t.Logf("OPEN: HLDS local self-query %d/%d: %v", i, hldsQueryRounds, err)
			} else {
				result.Info = info
				result.Queries++
				timings = append(timings, float64(elapsed.Microseconds())/1000)
				t.Logf("PASS: HLDS local self-query %d/%d", i, hldsQueryRounds)
			}
			if i < hldsQueryRounds {
				time.Sleep(time.Second)
			}
		}
		t.Logf("HLDS local diagnostic: %d/%d complete A2S responses", result.Queries, hldsQueryRounds)
	}
	barrier("hlds-local-diagnostic")
	requireListener()

	// No raw server settings, game files or credentials in artifacts.
	if result.Queries > 0 {
		result.Info.Name = "verified-fixture-name"
	}
	evidence := map[string]any{"game": "Counter-Strike 1.6", "role": role, "queryCount": result.Queries,
		"serverStarted": role == "a", "listenerVerified": result.Listener, "localUDP": result.LocalUDP,
		"playerListVerified": result.Queries > 0, "clientGameplay": false,
		"queryMilliseconds": timings, "transport": "forced-wss"}
	if result.Queries > 0 {
		evidence["info"] = result.Info
	}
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
