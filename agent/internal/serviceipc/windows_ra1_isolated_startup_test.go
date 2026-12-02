//go:build windows

package serviceipc

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// This fixture never creates a EX Battle room or public tunnel. Both IP
// families are denied to the exact disposable game image before launch.
// The addresses in spawn.ini are inert test values; no remote peer exists.
func ra1StartupIPv4Block(t *testing.T, exe, variant string) {
	t.Helper()
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }
	group := "BattleEX RA1 Startup " + variant
	t.Cleanup(func() {
		ra1PS(t, "$rules=@(Get-NetFirewallRule -PolicyStore PersistentStore | Where-Object {$_.Group -eq "+quote(group)+"}); foreach($r in $rules){$app=Get-NetFirewallApplicationFilter -AssociatedNetFirewallRule $r; if($app.Program -ne "+quote(exe)+"){throw 'unexpected cleanup scope'}; $r | Remove-NetFirewallRule}; if(@(Get-NetFirewallRule -PolicyStore PersistentStore | Where-Object {$_.Group -eq "+quote(group)+"}).Count -ne 0){throw 'startup firewall cleanup incomplete'}")
	})
	ra1PS(t, "if(@(Get-NetFirewallProfile -PolicyStore ActiveStore | Where-Object {$_.Enabled -ne 'True'}).Count -ne 0){throw 'startup fixture requires enabled firewall profiles'}")
	const dummy = "10.250.10.2"
	ranges, err := ra1OutsidePeer(dummy)
	if err != nil {
		t.Fatal(err)
	}
	ranges = append(ranges, dummy)
	for _, direction := range []string{"Inbound", "Outbound"} {
		for i, addr := range ranges {
			name := "BattleEXRA1Startup-" + variant + "-" + direction + fmt.Sprint(i)
			ps := "New-NetFirewallRule -Name " + quote(name) + " -DisplayName " + quote(name) + " -Group " + quote(group) + " -PolicyStore PersistentStore -Enabled True -Direction " + direction + " -Action Block -Program " + quote(exe) + " -RemoteAddress " + quote(addr) + " -Profile Any | Out-Null; $r=Get-NetFirewallRule -Name " + quote(name) + " -PolicyStore ActiveStore; if($r.Enabled -ne 'True' -or $r.Direction -ne " + quote(direction) + " -or $r.Action -ne 'Block'){throw 'unexpected startup deny rule'}; $app=Get-NetFirewallApplicationFilter -AssociatedNetFirewallRule $r; if($app.Program -ne " + quote(exe) + "){throw 'unexpected startup image scope'}; $a=@((Get-NetFirewallAddressFilter -AssociatedNetFirewallRule $r).RemoteAddress); if($a.Count -ne 1){throw 'unexpected startup address count'}; $a[0]"
			got := ra1PS(t, ps)
			if !ra1EquivalentAddressFilter(got, addr) {
				t.Fatalf("startup deny range readback did not match")
			}
		}
	}
	t.Log("PASS: all IPv4 remote destinations denied for the exact startup fixture executable")
}

var ra1StartupIPv4Text = regexp.MustCompile(`\b(?:[0-9]{1,3}\.){3}[0-9]{1,3}\b`)
var ra1StartupTokenText = regexp.MustCompile(`[A-Za-z0-9_+=-]{24,}`)
var ra1StartupCaptionText = regexp.MustCompile(`^[A-Za-z0-9 .,!?'():&%+_\-]+$`)

// This is a disposable hosted fixture, never a user desktop. Only short
// printable game-owned captions are eligible. Paths, addresses, account
// names, unusual content and long tokens are not written to public logs.
func ra1StartupSafeCaption(value string) string {
	s := strings.Join(strings.Fields(value), " ")
	if s == "" {
		return "(empty)"
	}
	if len(s) > 128 || !ra1StartupCaptionText.MatchString(s) ||
		ra1StartupIPv4Text.MatchString(s) || ra1StartupTokenText.MatchString(s) ||
		strings.ContainsAny(s, "\\/@") {
		return "(redacted)"
	}
	for _, part := range strings.Fields(s) {
		if strings.Count(part, ":") > 1 {
			return "(redacted)"
		}
	}
	return s
}

// Read only windows owned by the exact fixture PID. Do not capture
// screenshots or click dialogs. Read standard child labels/buttons with
// a short timeout, including invisible controls on a visible dialog.
func ra1StartupDialogDetails(pid uint32) []string {
	u := windows.NewLazySystemDLL("user32.dll")
	enumTop := u.NewProc("EnumWindows")
	enumChild := u.NewProc("EnumChildWindows")
	getPID := u.NewProc("GetWindowThreadProcessId")
	getVisible := u.NewProc("IsWindowVisible")
	getClass := u.NewProc("GetClassNameW")
	getText := u.NewProc("GetWindowTextW")
	send := u.NewProc("SendMessageTimeoutW")
	deadline := time.Now().Add(3 * time.Second)
	var details []string
	owner := func(hwnd uintptr) bool {
		var p uint32
		getPID.Call(hwnd, uintptr(unsafe.Pointer(&p)))
		return p == pid
	}
	class := func(hwnd uintptr) string {
		var b [64]uint16
		getClass.Call(hwnd, uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)))
		return windows.UTF16ToString(b[:])
	}
	record := func(kind, value string) {
		if len(details) < 20 {
			details = append(details, kind+"="+ra1StartupSafeCaption(value))
		}
	}
	child := windows.NewCallback(func(hwnd, _ uintptr) uintptr {
		if time.Now().After(deadline) || len(details) >= 20 {
			return 0
		}
		if !owner(hwnd) {
			return 1
		}
		kind := strings.ToLower(class(hwnd))
		if kind != "static" && kind != "button" {
			return 1
		}
		var b [256]uint16
		var got uintptr
		ok, _, _ := send.Call(hwnd, 0x000d, uintptr(len(b)), uintptr(unsafe.Pointer(&b[0])), 0x0002, 100, uintptr(unsafe.Pointer(&got)))
		if ok != 0 {
			record(kind, windows.UTF16ToString(b[:]))
		} else {
			record(kind, "(unavailable)")
		}
		return 1
	})
	top := windows.NewCallback(func(hwnd, _ uintptr) uintptr {
		if time.Now().After(deadline) || len(details) >= 20 {
			return 0
		}
		if !owner(hwnd) {
			return 1
		}
		visible, _, _ := getVisible.Call(hwnd)
		if visible == 0 {
			return 1
		}
		var b [256]uint16
		getText.Call(hwnd, uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)))
		kind := "window"
		if class(hwnd) == "#32770" {
			kind = "dialog"
		}
		record(kind, windows.UTF16ToString(b[:]))
		if kind == "dialog" {
			enumChild.Call(hwnd, child, 0)
		}
		return 1
	})
	enumTop.Call(top, 0)
	return details
}

func TestRA1StartupCaptionSafety(t *testing.T) {
	for _, v := range []string{"Red Alert", "Unable to set video mode.", "OK"} {
		if ra1StartupSafeCaption(v) != v {
			t.Fatalf("safe fixture caption was not retained: %q", v)
		}
	}
	for _, v := range []string{"C:\\Users\\runneradmin\\secret", "peer 10.250.10.2", "a@b.com", "2001:db8::1", "abcdefghijklmnopqrstuvwxyz0123456789", "https://example.com", strings.Repeat("x", 129)} {
		if ra1StartupSafeCaption(v) != "(redacted)" {
			t.Fatal("unsafe fixture caption not redacted")
		}
	}
}

func ra1StartupVariant(t *testing.T, base, variant string) bool {
	t.Helper()
	root := filepath.Join(filepath.Dir(filepath.Dir(base)), "startup-"+variant)
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.CopyFS(root, os.DirFS(base)); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(root, "ra95-spawn.exe")
	ra1SHA(t, exe, ra1ExecutableSHA)
	ra1SHA(t, filepath.Join(root, "ddraw.dll"), "ddd8d0d42cbe0f652545f2e9acbfa73ec9c71d82ad0a71b0761b36aae8ce6cf1")
	mapData := ra1SHA(t, filepath.Join(root, "Maps", "Standards", "scm02ea.mpr"), ra1MapSHA)
	settings, err := ra1SpawnConfig("a", "10.250.10.1", "10.250.10.2", "0123456789abcdef0123456789abcdef", mapData)
	if err != nil {
		t.Fatal(err)
	}
	stock, err := os.ReadFile(filepath.Join(root, "ddraw.ini"))
	if err != nil {
		t.Fatal(err)
	}
	ddraw, err := ra1DDrawConfig(stock)
	if err != nil {
		t.Fatal(err)
	}
	if variant == "auto" {
		ddraw = []byte(strings.Replace(string(ddraw), "renderer=gdi\r\n", "renderer=auto\r\n", 1))
	}
	for name, content := range map[string][]byte{
		"spawn.ini": []byte(settings), "spawnmap.ini": mapData, "ddraw.ini": ddraw,
	} {
		if err := os.WriteFile(filepath.Join(root, name), content, 0600); err != nil {
			t.Fatal(err)
		}
	}
	ra1StartupIPv4Block(t, exe, variant)
	ipv6, err := ra1BlockIPv6(exe)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := ipv6.Close(); err != nil {
			t.Error(err)
		}
	})
	t.Log("PASS: native IPv6 application isolation verified")
	cmd := exec.Command(exe, "-SPAWN")
	cmd.Dir = root
	// Forward only Windows runtime/location settings, not CI credentials.
	for _, k := range []string{"SYSTEMROOT", "WINDIR", "PATH", "TEMP", "TMP", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "PROGRAMDATA", "USERNAME", "OS", "COMSPEC", "PROCESSOR_ARCHITECTURE", "NUMBER_OF_PROCESSORS", "SYSTEMDRIVE"} {
		if v, ok := os.LookupEnv(k); ok {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait(); close(done) }()
	stopped := false
	stop := func() {
		if stopped {
			return
		}
		stopped = true
		_ = cmd.Process.Kill()
		select {
		case <-done:
		case <-time.After(8 * time.Second):
			t.Error("startup fixture process did not stop")
		}
	}
	// Last cleanup registration runs first: keep the firewall in place
	// until the exact process has been stopped and reaped.
	t.Cleanup(stop)
	defer stop()
	deadline := time.Now().Add(40 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case err := <-done:
			t.Logf("startup variant=%s original process exited: %v", variant, err)
			return false
		default:
		}
		got := ra1PS(t, fmt.Sprintf("$a=@(Get-CimInstance -Namespace root/StandardCimv2 -ClassName MSFT_NetUDPEndpoint -Filter 'OwningProcess = %d' | Where-Object {$_.LocalPort -eq 1234 -and $_.LocalAddress -notlike '*:*'}); if($a.Count -gt 0){'ready'}else{'pending'}", cmd.Process.Pid))
		if got == "ready" {
			t.Logf("PASS: startup variant=%s real game process owns IPv4 UDP 1234; no peer or gameplay proof", variant)
			return true
		}
		time.Sleep(750 * time.Millisecond)
	}
	t.Logf("OPEN: startup variant=%s owned UDP 1234 not observed", variant)
	ra1StartupSnapshot(t, cmd.Process.Pid, "10.250.10.1", root, settings)
	t.Logf("RA1 isolated dialog captions (%s): %q", variant, ra1StartupDialogDetails(uint32(cmd.Process.Pid)))
	return false
}

func TestRA1IsolatedStartup(t *testing.T) {
	if os.Getenv("BATTLE_RA1_STARTUP_ONLY") != "true" {
		t.Skip("explicit isolated startup fixture only")
	}
	if os.Getenv("GITHUB_ACTIONS") != "true" || os.Getenv("RUNNER_OS") != "Windows" ||
		os.Getenv("GITHUB_REPOSITORY") != "xzcode/ex-battle" || os.Getenv("GITHUB_REF") != "refs/heads/master" ||
		os.Getenv("BATTLE_DUAL_MODE") != "ra1" || os.Getenv("BATTLE_DUAL_ROLE") != "a" {
		t.Fatal("not an authorized disposable RA1 startup run")
	}
	base := os.Getenv("BATTLE_CI_RA1_DIR")
	expected := filepath.Join(os.Getenv("RUNNER_TEMP"), "battle-ex-ra1-ci", "unpacked", "app")
	if base == "" || !strings.EqualFold(filepath.Clean(base), filepath.Clean(expected)) {
		t.Fatal("invalid pinned startup installation")
	}
	for _, variant := range []string{"gdi", "auto"} {
		passed := false
		t.Run(variant, func(t *testing.T) {
			passed = ra1StartupVariant(t, base, variant)
		})
		if passed {
			t.Logf("PASS: isolated startup candidate %s; native dual-peer game remains OPEN", variant)
			return
		}
	}
	t.Fatal("both isolated startup candidates failed to open the configured game socket; no gameplay certificate")
}
