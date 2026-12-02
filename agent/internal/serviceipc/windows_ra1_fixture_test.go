//go:build windows

package serviceipc

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
	"unsafe"

	"github.com/xzcode/battle-ex/agent/internal/roomnet"
	"golang.org/x/sys/windows"
)

type ra1Result struct {
	Rounds       int
	ReplayGrowth int64
	Tx, Rx       uint64
	Seconds      float64
}

func ra1PS(t *testing.T, script string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "powershell.exe", "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", "$ErrorActionPreference='Stop'; $ProgressPreference='SilentlyContinue'; "+script).CombinedOutput()
	if err != nil {
		t.Fatalf("RA1 scoped Windows operation failed: %v (%s)", err, out)
	}
	return strings.TrimSpace(string(out))
}
func ra1SHA(t *testing.T, path, expected string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != expected {
		t.Fatalf("unexpected pinned RA1 component: %s", filepath.Base(path))
	}
	return data
}

// ra1StartupSnapshot is diagnostic only. It never satisfies the game-port
// gate. Output is restricted to the launched PID, normalized local
// endpoint classes, and non-sensitive window/session metadata.
func ra1StartupSnapshot(t *testing.T, pid int, localIP, root, initialSpawn string) {
	t.Helper()
	ra1NativeStartupSnapshot(t, pid, root, initialSpawn)
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	script := fmt.Sprintf(`$ErrorActionPreference='Stop'
$gamePid=%d
$localIP='%s'
$p=Get-Process -Id $gamePid -ErrorAction Stop
$window='none'
$title=$p.MainWindowTitle
if($p.MainWindowHandle -ne 0){
  $window='present'
  if($title -match 'error|fatal|failed|missing|exception|cannot'){ $window='error-like' }
  elseif($title -match 'Red Alert'){ $window='game-title' }
}
$udp=@(Get-CimInstance -Namespace root/StandardCimv2 -ClassName MSFT_NetUDPEndpoint -Filter "OwningProcess = $gamePid" | ForEach-Object {
  $kind=if($_.LocalAddress -eq $localIP){'overlay'}elseif($_.LocalAddress -in @('0.0.0.0','::')){'wildcard'}else{'other'}
  @{port=[int]$_.LocalPort;addressClass=$kind}
})
$tcp=@(Get-CimInstance -Namespace root/StandardCimv2 -ClassName MSFT_NetTCPConnection -Filter "OwningProcess = $gamePid" | ForEach-Object { @{port=[int]$_.LocalPort;state=[string]$_.State} })
@{gameSession=$p.SessionId;runnerSession=(Get-Process -Id $PID).SessionId;interactive=[Environment]::UserInteractive;window=$window;responding=$p.Responding;udp=$udp;tcp=$tcp} | ConvertTo-Json -Compress -Depth 5
`, pid, localIP)
	out, err := exec.CommandContext(ctx, "powershell.exe", "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", script).Output()
	if err != nil || len(out) > 8192 || !json.Valid(out) {
		t.Logf("RA1 startup snapshot unavailable (process exited, query failed or invalid result)")
		return
	}
	t.Logf("RA1 startup snapshot: %s", strings.TrimSpace(string(out)))
}

func runRA1Fixture(t *testing.T, role, localIP, remoteIP, nonce string, barrier func(string), peerStatus func() (roomnet.PeerStatus, bool)) ra1Result {
	t.Helper()
	root := os.Getenv("BATTLE_CI_RA1_DIR")
	expected := filepath.Join(os.Getenv("RUNNER_TEMP"), "battle-ex-ra1-ci", "unpacked", "app")
	if root == "" || !strings.EqualFold(filepath.Clean(root), filepath.Clean(expected)) {
		t.Fatal("missing isolated RA1 game installation")
	}
	exe := filepath.Join(root, "ra95-spawn.exe")
	ra1SHA(t, exe, ra1ExecutableSHA)
	data := ra1SHA(t, filepath.Join(root, "Maps", "Standards", "scm02ea.mpr"), ra1MapSHA)
	settings, err := ra1SpawnConfig(role, localIP, remoteIP, nonce, data)
	if err != nil {
		t.Fatal(err)
	}
	stockDDraw, err := os.ReadFile(filepath.Join(root, "ddraw.ini"))
	if err != nil {
		t.Fatal(err)
	}
	ddraw, err := ra1DDrawConfig(stockDDraw)
	if err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string][]byte{
		"spawnmap.ini": data,
		"spawn.ini":    []byte(settings),
		// Use the package's original renderer defaults, with windowed GDI.
		"ddraw.ini": ddraw,
	} {
		if err = os.WriteFile(filepath.Join(root, name), content, 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"ratest.rarec", "stats.dmp", "MapSnap.MPR", "dolist.txt", "SYNC.TXT"} {
		if _, err = os.Stat(filepath.Join(root, name)); !os.IsNotExist(err) {
			t.Fatalf("stale or inaccessible RA1 evidence: %s", name)
		}
	}
	outside, err := ra1OutsidePeer(remoteIP)
	if err != nil {
		t.Fatal(err)
	}
	// Program-scoped deny rules keep the legacy engine off public
	// networks. Create and read back each address range independently.
	// The earlier mixed IPv4/IPv6 prefix list was rejected by NetSecurity.
	group := "BattleEX RA1 " + role
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }
	defer func() {
		// Missing rules are normal if setup failed partway. Never use a
		// wildcard or remove another program's firewall configuration.
		ra1PS(t, "$rules=@(Get-NetFirewallRule -PolicyStore PersistentStore | Where-Object {$_.Group -eq "+quote(group)+"}); if($rules.Count -gt 0){$rules | Remove-NetFirewallRule -ErrorAction Stop}")
	}()
	ra1PS(t, "if(@(Get-NetFirewallProfile -PolicyStore ActiveStore | Where-Object {$_.Enabled -ne 'True'}).Count -ne 0){throw 'RA1 requires enabled Windows firewall profiles'}")
	addRule := func(name, direction, action, remote, extra string) {
		t.Helper()
		id := "BattleEXRA1-" + role + "-" + name
		base := "New-NetFirewallRule -Name " + quote(id) + " -DisplayName " + quote(id) + " -Group " + quote(group) + " -PolicyStore PersistentStore -Enabled True -Direction " + direction + " -Action " + action + " -Program " + quote(exe) + " -RemoteAddress " + quote(remote) + " -Profile Any"
		// Check the effective rule, rather than just a successful write.
		// Limit diagnostic output to the fixture's own rule/address.
		check := "$r=Get-NetFirewallRule -Name " + quote(id) + " -PolicyStore ActiveStore -ErrorAction Stop; if($r.Enabled -ne 'True' -or $r.Direction -ne " + quote(direction) + " -or $r.Action -ne " + quote(action) + "){throw 'unexpected effective firewall rule'}; $app=Get-NetFirewallApplicationFilter -AssociatedNetFirewallRule $r; if($app.Program -ne " + quote(exe) + "){throw 'unexpected firewall program scope'}; $addresses=@((Get-NetFirewallAddressFilter -AssociatedNetFirewallRule $r).RemoteAddress); if($addresses.Count -ne 1){throw 'unexpected firewall address count'}; $addresses[0]"
		t.Logf("RA1 firewall preflight: %s %s range=%s", direction, action, remote)
		actual := ra1PS(t, base+extra+" | Out-Null; "+check)
		if !ra1EquivalentAddressFilter(actual, remote) {
			t.Fatalf("effective RA1 firewall address mismatch: %s wanted=%s actual=%q", id, remote, actual)
		}
	}
	for _, direction := range []string{"Inbound", "Outbound"} {
		for i, remote := range outside {
			addRule(fmt.Sprintf("%s-block-%d", strings.ToLower(direction), i), direction, "Block", remote, "")
		}
	}
	addRule("game-udp-in", "Inbound", "Allow", remoteIP, " -Protocol UDP -LocalPort 1234 -RemotePort 1234 -LocalAddress "+quote(localIP)+" -InterfaceAlias 'battle0'")
	addRule("game-udp-out", "Outbound", "Allow", remoteIP, " -Protocol UDP -LocalPort 1234 -RemotePort 1234 -LocalAddress "+quote(localIP)+" -InterfaceAlias 'battle0'")
	ipv6Guard, err := ra1BlockIPv6(exe)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := ipv6Guard.Close(); err != nil {
			t.Errorf("close RA1 dynamic WFP session: %v", err)
		}
	}()
	t.Log("PASS: effective IPv4 game firewall rules and native dynamic IPv6 application deny filters installed")

	barrier("ra1-ready")
	output, err := os.Create(filepath.Join(t.TempDir(), "ra1-process.log"))
	if err != nil {
		t.Fatal(err)
	}
	// The reviewed freeware distribution already sets its own CD mode.
	// Use the upstream spawner's documented argument without overriding it.
	cmd := exec.Command(exe, "-SPAWN")
	cmd.Dir = root
	cmd.Stdout, cmd.Stderr = output, output
	for _, item := range os.Environ() {
		key, _, _ := strings.Cut(item, "=")
		key = strings.ToUpper(key)
		if strings.HasPrefix(key, "BATTLE_") || strings.HasPrefix(key, "GITHUB_") || strings.HasPrefix(key, "ACTIONS_") || key == "GH_TOKEN" || key == "GITHUB_TOKEN" {
			continue
		}
		cmd.Env = append(cmd.Env, item)
	}
	if err = cmd.Start(); err != nil {
		output.Close()
		t.Fatal("start actual Red Alert 1", err)
	}
	done := make(chan error, 1)
	go func() { e := cmd.Wait(); output.Close(); done <- e; close(done) }()
	alive := func() {
		t.Helper()
		select {
		case e := <-done:
			t.Fatalf("original RA1 process exited early: %v", e)
		default:
		}
		for _, name := range []string{"stats.dmp", "MapSnap.MPR", "dolist.txt", "SYNC.TXT"} {
			if _, e := os.Stat(filepath.Join(root, name)); e == nil {
				t.Fatalf("unexpected RA1 end-of-game/desync evidence: %s", name)
			}
		}
	}
	defer func() {
		if t.Failed() {
			ra1StartupSnapshot(t, cmd.Process.Pid, localIP, root, settings)
		}
		_ = cmd.Process.Kill()
		select {
		case <-done:
		case <-time.After(8 * time.Second):
			t.Error("RA1 process did not exit")
		}
		if t.Failed() {
			// Diagnostics are file names, sizes and process state only, not
			// proprietary game data, replay contents or private fixture config.
			for _, name := range []string{"ratest.rarec", "stats.dmp", "MapSnap.MPR", "dolist.txt", "SYNC.TXT"} {
				if st, e := os.Stat(filepath.Join(root, name)); e == nil {
					t.Logf("RA1 diagnostic %s size=%d", name, st.Size())
				}
			}
		}
	}()
	read := func() (ra1Window, bool) {
		alive()
		p, ok := peerStatus()
		if !ok {
			return ra1Window{}, false
		}
		tx, e := strconv.ParseUint(p.TxBytes, 10, 64)
		if e != nil {
			return ra1Window{}, false
		}
		rx, e := strconv.ParseUint(p.RxBytes, 10, 64)
		if e != nil {
			return ra1Window{}, false
		}
		st, e := os.Stat(filepath.Join(root, "ratest.rarec"))
		if e != nil || !st.Mode().IsRegular() {
			return ra1Window{}, false
		}
		return ra1Window{st.Size(), tx, rx}, true
	}
	waitFor(t, "actual Red Alert 1 game owns configured UDP port", 45*time.Second, func() bool {
		alive()
		state := ra1PS(t, fmt.Sprintf("$a=@(Get-NetUDPEndpoint -ErrorAction Stop | Where-Object {$_.OwningProcess -eq %d -and $_.LocalPort -eq 1234}); if($a.Count -eq 1 -and ($a[0].LocalAddress -eq '0.0.0.0' -or $a[0].LocalAddress -eq %s)){'ready'} else {'pending'}", cmd.Process.Pid, quote(localIP)))
		return state == "ready"
	})
	t.Log("PASS: original RA1 executable owns the private match UDP listener")
	// The original engine records its event queue after multiplayer frame
	// synchronization. A file's initial header alone is not evidence.
	var initial ra1Window
	waitFor(t, "native RA1 replay recording and authorized relay peer", 50*time.Second, func() bool {
		p, ok := read()
		if ok && p.Replay > 0 {
			initial = p
			return true
		}
		return false
	})
	var ready ra1Window
	waitFor(t, "native game recording and actual bidirectional encrypted traffic progress", 40*time.Second, func() bool {
		p, ok := read()
		if ok && ra1Growth(initial, p) {
			ready = p
			return true
		}
		return false
	})
	t.Log("PASS: native RA1 recording advanced after startup and both peer byte counters increased")
	barrier("ra1-playing")
	baseline := ready
	// Start each timed sample only after both peers have acknowledged the
	// first phase. No synthetic TCP/UDP echo listeners remain open.
	before, ok := read()
	if !ok {
		t.Fatal("RA1 path lost before timed sample")
	}
	baseline = before
	started := time.Now()
	for i := 1; i <= ra1Rounds; i++ {
		deadline := time.Now().Add(time.Duration(ra1Interval) * time.Second)
		for time.Now().Before(deadline) {
			if _, ok := read(); !ok {
				t.Fatal("lost running RA1 game/authorized WSS path during timed match")
			}
			time.Sleep(500 * time.Millisecond)
		}
		after, ok := read()
		if !ok || !ra1Growth(before, after) {
			t.Fatalf("RA1 native match progress round %d not proven: replay=%d->%d tx=%d->%d rx=%d->%d", i, before.Replay, after.Replay, before.Tx, after.Tx, before.Rx, after.Rx)
		}
		t.Logf("PASS: RA1 live game round %d/%d replay growth=%d tx delta=%d rx delta=%d", i, ra1Rounds, after.Replay-before.Replay, after.Tx-before.Tx, after.Rx-before.Rx)
		barrier(fmt.Sprintf("ra1-round-%d", i))
		before = after
	}
	last, ok := read()
	if !ok {
		t.Fatal("RA1 path lost before finish")
	}
	result := ra1Result{ra1Rounds, last.Replay - baseline.Replay, last.Tx - baseline.Tx, last.Rx - baseline.Rx, time.Since(started).Seconds()}
	barrier("ra1-finished")
	// Stop both actual game processes before room withdrawal. This first
	// gate is automated match progress, not interactive player input,
	// native LAN-browser discovery or graceful match completion.
	if e := cmd.Process.Kill(); e != nil {
		t.Fatal("stop RA1 game", e)
	}
	select {
	case <-done:
	case <-time.After(8 * time.Second):
		t.Fatal("RA1 process did not stop")
	}
	out := os.Getenv("BATTLE_DUAL_GAME_EVIDENCE")
	if out == "" {
		t.Fatal("missing evidence directory")
	}
	if err = os.MkdirAll(out, 0700); err != nil {
		t.Fatal(err)
	}
	report := map[string]any{"game": "Red Alert 1", "role": role, "distributionSHA256": ra1PackageSHA,
		"engineSHA256": ra1ExecutableSHA, "mapSHA256": ra1MapSHA, "map": "Middle Mayhem (2)",
		"nativeProcess": true, "rounds": result.Rounds, "replayGrowth": result.ReplayGrowth,
		"txDelta": result.Tx, "rxDelta": result.Rx, "seconds": result.Seconds, "forcedRelay": true,
		"lanBrowserTested": false, "interactiveInputTested": false, "gameStopped": true}
	raw, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(out, "ra1-match.json"), append(raw, '\n'), 0600); err != nil {
		t.Fatal(err)
	}
	return result
}

// Use TH32CS_SNAPMODULE32 as well as TH32CS_SNAPMODULE: a 64-bit Go
// test runner must inspect the WOW64 game's actual 32-bit module list.
// A query failure is distinct from a successful snapshot with no match.
func ra1ModuleOrigin(pid uint32, module, expected string) (string, error) {
	var snap windows.Handle
	var err error
	for i := 0; i < 3; i++ {
		snap, err = windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPMODULE|windows.TH32CS_SNAPMODULE32, pid)
		if err != windows.ERROR_BAD_LENGTH {
			break
		}
	}
	if err != nil {
		return "unknown", err
	}
	defer windows.CloseHandle(snap)
	entry := windows.ModuleEntry32{Size: uint32(windows.SizeofModuleEntry32)}
	if err = windows.Module32First(snap, &entry); err != nil {
		return "unknown", err
	}
	for i := 0; i < 2048; i++ {
		if entry.ProcessID != pid {
			return "unknown", fmt.Errorf("unexpected module owner")
		}
		if strings.EqualFold(windows.UTF16ToString(entry.Module[:]), module) {
			if expected == "" {
				return "observed", nil
			}
			if strings.EqualFold(filepath.Clean(windows.UTF16ToString(entry.ExePath[:])), filepath.Clean(expected)) {
				return "fixture-local", nil
			}
			return "other-location", nil
		}
		if err = windows.Module32Next(snap, &entry); err == windows.ERROR_NO_MORE_FILES {
			return "not-loaded", nil
		} else if err != nil {
			return "unknown", err
		}
	}
	return "unknown", fmt.Errorf("module enumeration bound reached")
}

// Snapshot only the fixture PID's visible windows and their own static
// text controls. Read-only, bounded WM_GETTEXT on system controls; no
// clicks, key events, hooks, injection or raw dialog content in logs.
func ra1WindowCategories(pid uint32) (int, int, []string) {
	user32 := windows.NewLazySystemDLL("user32.dll")
	enumWindows := user32.NewProc("EnumWindows")
	enumChildren := user32.NewProc("EnumChildWindows")
	getPID := user32.NewProc("GetWindowThreadProcessId")
	isVisible := user32.NewProc("IsWindowVisible")
	getClass := user32.NewProc("GetClassNameW")
	getTitle := user32.NewProc("GetWindowTextW")
	sendTimeout := user32.NewProc("SendMessageTimeoutW")
	deadline := time.Now().Add(3 * time.Second)
	owned := func(hwnd uintptr) bool {
		var actual uint32
		getPID.Call(hwnd, uintptr(unsafe.Pointer(&actual)))
		visible, _, _ := isVisible.Call(hwnd)
		return actual == pid && visible != 0
	}
	class := func(hwnd uintptr) string {
		var buf [64]uint16
		getClass.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
		return windows.UTF16ToString(buf[:])
	}
	kinds := make([]string, 0, 8)
	record := func(message string) {
		kind := ra1WindowMessageKind(message)
		for _, x := range kinds {
			if x == kind {
				return
			}
		}
		if len(kinds) < 16 {
			kinds = append(kinds, kind)
		}
	}
	var windowsSeen, dialogsSeen, controlsSeen int
	child := windows.NewCallback(func(hwnd, _ uintptr) uintptr {
		if time.Now().After(deadline) || controlsSeen >= 32 {
			return 0
		}
		if !owned(hwnd) || !strings.EqualFold(class(hwnd), "Static") {
			return 1
		}
		controlsSeen++
		var buf [512]uint16
		var received uintptr
		ok, _, _ := sendTimeout.Call(hwnd, 0x000d, uintptr(len(buf)),
			uintptr(unsafe.Pointer(&buf[0])), 0x0002, 100, uintptr(unsafe.Pointer(&received)))
		if ok != 0 {
			record(windows.UTF16ToString(buf[:]))
		}
		return 1
	})
	top := windows.NewCallback(func(hwnd, _ uintptr) uintptr {
		if time.Now().After(deadline) || windowsSeen >= 16 {
			return 0
		}
		if !owned(hwnd) {
			return 1
		}
		windowsSeen++
		var title [512]uint16
		getTitle.Call(hwnd, uintptr(unsafe.Pointer(&title[0])), uintptr(len(title)))
		record(windows.UTF16ToString(title[:]))
		if class(hwnd) == "#32770" {
			dialogsSeen++
			enumChildren.Call(hwnd, child, 0)
		}
		return 1
	})
	enumWindows.Call(top, 0)
	return windowsSeen, dialogsSeen, kinds
}

func ra1SpawnFileState(root, original string) string {
	path := filepath.Join(root, "spawn.ini")
	st, err := os.Stat(path)
	if err != nil || !st.Mode().IsRegular() || st.Size() > 32768 {
		return "unavailable"
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "unavailable"
	}
	if string(raw) == original {
		return "unchanged"
	}
	return "changed"
}

func ra1NativeStartupSnapshot(t *testing.T, pid int, root, original string) {
	t.Helper()
	ddraw, drawErr := ra1ModuleOrigin(uint32(pid), "ddraw.dll", filepath.Join(root, "ddraw.dll"))
	if drawErr != nil {
		ddraw = "query-failed"
	}
	winsock, sockErr := ra1ModuleOrigin(uint32(pid), "wsock32.dll", "")
	if sockErr != nil {
		winsock = "query-failed"
	}
	count, dialogs, kinds := ra1WindowCategories(uint32(pid))
	t.Logf("RA1 native startup detail: ddraw=%s winsock=%s visibleWindows=%d dialogs=%d categories=%v spawnFile=%s",
		ddraw, winsock, count, dialogs, kinds, ra1SpawnFileState(root, original))
}

func TestRA1NativeStartupDiagnostics(t *testing.T) {
	got, err := ra1ModuleOrigin(uint32(os.Getpid()), "kernel32.dll", "")
	if err != nil || got != "observed" {
		t.Fatalf("native module observation failed: %s %v", got, err)
	}
	root := t.TempDir()
	if ra1SpawnFileState(root, "test") != "unavailable" {
		t.Fatal("absent config not detected")
	}
	if err := os.WriteFile(filepath.Join(root, "spawn.ini"), []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}
	if ra1SpawnFileState(root, "test") != "unchanged" {
		t.Fatal("unchanged config not detected")
	}
	if ra1SpawnFileState(root, "other") != "changed" {
		t.Fatal("changed config not detected")
	}
}
