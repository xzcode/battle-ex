//go:build windows

package serviceipc

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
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

const teeworldsCommit = "5d682733e482950f686663c129adc4b751c8d790"

type nativeGameProcess struct {
	cmd  *exec.Cmd
	done chan error
	log  string
}

// This test launches unmodified upstream native game executables. The
// synthetic echo sockets of G1 are not used as the game client or server.
func startNativeGame(t *testing.T, exe, directory string, settings []string) *nativeGameProcess {
	t.Helper()
	for _, sub := range []string{"dumps", "demos", "demos/auto", "maps", "downloadedmaps", "screenshots", "configs", "skins"} {
		if err := os.MkdirAll(filepath.Join(directory, sub), 0700); err != nil {
			t.Fatal(err)
		}
	}
	// Keep all generated settings and logs outside the upstream build and
	// the runner account's normal game directory.
	if err := os.WriteFile(filepath.Join(directory, "storage.cfg"), []byte("add_path $CURRENTDIR\nadd_path $DATADIR\n"), 0600); err != nil {
		t.Fatal(err)
	}
	settings = append(settings, "logfile bex-game", "logfile_timestamp 0", "console_output_level 2", "debug 1")
	if err := os.WriteFile(filepath.Join(directory, "fixture.cfg"), []byte(strings.Join(settings, "\n")+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	output, err := os.Create(filepath.Join(directory, "process.log"))
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-f", "fixture.cfg")
	cmd.Dir = directory
	cmd.Env = []string{}
	for _, item := range os.Environ() {
		key, _, _ := strings.Cut(item, "=")
		key = strings.ToUpper(key)
		if strings.HasPrefix(key, "BATTLE_") || strings.HasPrefix(key, "GITHUB_") ||
			strings.HasPrefix(key, "ACTIONS_") || key == "GH_TOKEN" ||
			key == "SDL_VIDEODRIVER" || key == "SDL_AUDIODRIVER" {
			continue
		}
		cmd.Env = append(cmd.Env, item)
	}
	cmd.Env = append(cmd.Env, "SDL_VIDEODRIVER=dummy", "SDL_AUDIODRIVER=dummy")
	cmd.Stdout, cmd.Stderr = output, output
	if err := cmd.Start(); err != nil {
		output.Close()
		t.Fatalf("start upstream game executable: %v", err)
	}
	game := &nativeGameProcess{cmd: cmd, done: make(chan error, 1), log: filepath.Join(directory, "dumps", "bex-game.txt")}
	go func() {
		err := cmd.Wait()
		output.Close()
		game.done <- err
		close(game.done)
	}()
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		select {
		case <-game.done:
		case <-time.After(5 * time.Second):
			t.Error("upstream game process did not exit")
		}
		if t.Failed() {
			secrets := []string{os.Getenv("BATTLE_DUAL_TOKEN"), os.Getenv("BATTLE_DUAL_NONCE")}
			for _, line := range settings {
				key, value, _ := strings.Cut(line, " ")
				if strings.Contains(key, "password") {
					secrets = append(secrets, value)
				}
			}
			for _, path := range []string{game.log, filepath.Join(directory, "process.log")} {
				raw, err := os.ReadFile(path)
				if err != nil {
					continue
				}
				log := string(raw)
				for _, secret := range secrets {
					if secret != "" {
						log = strings.ReplaceAll(log, secret, "[redacted]")
					}
				}
				if len(log) > 4000 {
					log = log[len(log)-4000:]
				}
				t.Logf("game failure diagnostics (%s): %s", filepath.Base(path), log)
			}
		}
	})
	return game
}

func (g *nativeGameProcess) text() string {
	b, _ := os.ReadFile(g.log)
	return string(b)
}

func (g *nativeGameProcess) alive(t *testing.T) {
	t.Helper()
	select {
	case err := <-g.done:
		t.Fatalf("upstream game exited unexpectedly: %v", err)
	default:
	}
}

func gameWait(t *testing.T, g *nativeGameProcess, description string, timeout time.Duration, predicate func(string) bool) {
	t.Helper()
	waitFor(t, description, timeout, func() bool {
		g.alive(t)
		return predicate(g.text())
	})
}

func gameConsoleRead(conn net.Conn, reader *bufio.Reader, predicate func(string) bool) error {
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	for i := 0; i < 256; i++ {
		line, err := reader.ReadString('\n')
		if err != nil {
			return err
		}
		if predicate(line) {
			return nil
		}
	}
	return fmt.Errorf("local game console did not produce expected response")
}

func runNativeGameFixture(t *testing.T, role, localIP, remoteIP, nonce string, barrier func(string)) {
	t.Helper()
	root := os.Getenv("BATTLE_CI_GAME_DIR")
	if root == "" || os.Getenv("BATTLE_CI_GAME_COMMIT") != teeworldsCommit {
		t.Fatal("pinned upstream Teeworlds build missing")
	}
	for _, name := range []string{"teeworlds.exe", "teeworlds_srv.exe", "data/maps/dm1.map"} {
		if _, err := os.Stat(filepath.Join(root, name)); err != nil {
			t.Fatalf("missing upstream fixture file: %s", name)
		}
	}
	if net.ParseIP(localIP).To4() == nil || net.ParseIP(remoteIP).To4() == nil || len(nonce) != 32 {
		t.Fatal("invalid authorized game fixture addresses")
	}
	// Both addresses come from verified room snapshots. No public game
	// server, public registration, or public console is involved.
	player := "BattlePeer"
	first := "bex-game-" + nonce + "-one"
	second := "bex-game-" + nonce + "-two"
	work := t.TempDir()
	var game *nativeGameProcess
	start := time.Now()
	var observed time.Duration
	if role == "a" {
		rule := "Battle EX G3 private Teeworlds"
		args := []string{"advfirewall", "firewall", "add", "rule", "name=" + rule, "dir=in", "action=allow",
			"protocol=UDP", "localport=8303", "localip=" + localIP, "remoteip=" + remoteIP, "profile=any"}
		if out, err := exec.Command("netsh", args...).CombinedOutput(); err != nil {
			t.Fatalf("private game firewall rule: %v (%s)", err, out)
		}
		t.Cleanup(func() { _ = exec.Command("netsh", "advfirewall", "firewall", "delete", "rule", "name="+rule).Run() })

		// Ephemeral local game console used solely to send real in-game chat
		// and inspect this test server's player list. Never publish its config.
		var localRandom [12]byte
		if _, err := rand.Read(localRandom[:]); err != nil {
			t.Fatal(err)
		}
		gameSecret := hex.EncodeToString(localRandom[:])
		game = startNativeGame(t, filepath.Join(root, "teeworlds_srv.exe"), work, []string{
			"bindaddr " + localIP, "sv_port 8303", "sv_register 0", "sv_max_clients 2", "sv_name BattleEX-CI",
			"sv_map dm1", "sv_gametype dm", "sv_timelimit 0", "sv_scorelimit 0",
			"ec_bindaddr 127.0.0.1", "ec_port 18304", "ec_password " + gameSecret,
			"ec_output_level 2", "sv_rcon_password " + gameSecret,
		})
		gameWait(t, game, "actual Teeworlds server loaded map and started loopback console", 75*time.Second, func(log string) bool {
			return strings.Contains(log, "server name is 'BattleEX-CI'") && strings.Contains(log, "bound to 127.0.0.1:18304")
		})
		console, err := net.DialTimeout("tcp4", "127.0.0.1:18304", 5*time.Second)
		if err != nil {
			t.Fatal("local game console unavailable", err)
		}
		defer console.Close()
		reader := bufio.NewReader(console)
		if err := gameConsoleRead(console, reader, func(line string) bool { return strings.Contains(line, "Enter password:") }); err != nil {
			t.Fatal("local game console greeting", err)
		}
		if _, err := fmt.Fprintln(console, gameSecret); err != nil {
			t.Fatal("local game console authentication write failed")
		}
		if err := gameConsoleRead(console, reader, func(line string) bool { return strings.Contains(line, "Authentication successful.") }); err != nil {
			t.Fatal("local game console authentication failed")
		}
		barrier("game-ready")
		gameWait(t, game, "upstream game server received actual peer ENTERGAME", 100*time.Second, func(log string) bool {
			return gameEntered(log, remoteIP)
		})
		barrier("game-joined")
		requirePlayer := func() {
			t.Helper()
			game.alive(t)
			if _, err := fmt.Fprintln(console, "status"); err != nil {
				t.Fatal("game status command failed")
			}
			if err := gameConsoleRead(console, reader, func(line string) bool {
				return strings.Contains(line, "addr="+remoteIP+":") && strings.Contains(line, "name='"+player+"'")
			}); err != nil {
				t.Fatal("actual overlay peer not in game player list")
			}
		}
		say := func(marker string) {
			t.Helper()
			if _, err := fmt.Fprintln(console, "say "+marker); err != nil {
				t.Fatal("game message command failed")
			}
		}
		requirePlayer()
		say(first)
		barrier("game-message")
		stable := time.Now()
		time.Sleep(15 * time.Second)
		requirePlayer()
		say(second)
		barrier("game-synced")
		observed = time.Since(stable)
		game.alive(t)
		// Stop the dedicated server using its own local console only after
		// both peers attest to the second real game message.
		_, _ = fmt.Fprintln(console, "shutdown")
		t.Log("PASS: native Teeworlds server saw actual overlay player enter and remain in game; two in-game messages sent")
	} else if role == "b" {
		barrier("game-ready")
		game = startNativeGame(t, filepath.Join(root, "teeworlds.exe"), work, []string{
			"bindaddr " + localIP, "player_name " + player, "snd_enable 0", "show_console_window 0",
			"cl_show_welcome 0", "cl_skip_start_menu 1", "cl_showchat 1", "cl_cpu_throttle 2",
			"cl_version_server 127.0.0.1", "connect " + net.JoinHostPort(remoteIP, "8303"),
		})
		// Upstream enters STATE_ONLINE only after two valid game snapshots.
		gameWait(t, game, "native Teeworlds client entered STATE_ONLINE from game snapshots", 100*time.Second, gameOnline)
		barrier("game-joined")
		gameWait(t, game, "native game client received first in-game chat", 30*time.Second, func(log string) bool {
			return gameOnline(log) && gameMessage(log, first)
		})
		barrier("game-message")
		stable := time.Now()
		gameWait(t, game, "native game client received second in-game chat without disconnect", 45*time.Second, func(log string) bool {
			return gameOnline(log) && gameMessage(log, second)
		})
		observed = time.Since(stable)
		barrier("game-synced")
		t.Log("PASS: native headless Teeworlds client joined a real game, received valid snapshots and both actual game chat messages")
	} else {
		t.Fatal("invalid G3 peer role")
	}
	// Retain only structured non-secret evidence, no raw settings, game
	// binary, credentials, or public network details.
	evidence := map[string]any{"game": "Teeworlds", "upstreamCommit": teeworldsCommit,
		"role": role, "joined": true, "gameMessages": 2, "stableSeconds": observed.Seconds(),
		"elapsedSeconds": time.Since(start).Seconds(), "transport": "forced-wss"}
	encoded, err := json.MarshalIndent(evidence, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	dir := os.Getenv("BATTLE_DUAL_GAME_EVIDENCE")
	if dir == "" {
		t.Fatal("game evidence output directory missing")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "game-evidence.json"), append(encoded, '\n'), 0600); err != nil {
		t.Fatal(err)
	}
}
