package serviceipc

import (
	"fmt"
	"reflect"
	"testing"
	"time"
)

const gameSoakRounds = 4
const gameSoakInterval = 30 * time.Second
const gameFailoverMessageCount = 3 + gameSoakRounds

type gameTransportChecks struct {
	beginDirect, confirmDirect, beginFallback, confirmFallback func()
}

// exerciseLiveGame runs exactly the same server/client process across the
// transport transitions. Every exchange requires a unique actual game
// message observed by the client and the authorized player still in game.
func exerciseLiveGame(t *testing.T, nonce string, barrier func(string), exchange func(string, string, time.Duration), path *gameTransportChecks) (int, time.Duration) {
	t.Helper()
	marker := func(suffix string) string { return "bex-game-" + nonce + "-" + suffix }
	exchange(marker("one"), "game-message", 0)
	stable := time.Now()
	if path == nil {
		exchange(marker("two"), "game-synced", 15*time.Second)
		return 2, time.Since(stable)
	}
	path.beginDirect()
	exchange(marker("direct"), "game-direct-message", 0)
	path.confirmDirect()
	path.beginFallback()
	exchange(marker("fallback"), "game-fallback", 0)
	path.confirmFallback()
	stable = time.Now()
	for i := 1; i <= gameSoakRounds; i++ {
		suffix := fmt.Sprintf("soak-%d", i)
		exchange(marker(suffix), "game-"+suffix, gameSoakInterval)
		path.confirmFallback()
		t.Logf("PASS: same native game session fallback soak message %d/%d", i, gameSoakRounds)
	}
	barrier("game-synced")
	return gameFailoverMessageCount, time.Since(stable)
}

func TestLiveGameSessionPhaseOrder(t *testing.T) {
	var order []string
	var delays []time.Duration
	exchange := func(marker, phase string, delay time.Duration) {
		order = append(order, phase)
		delays = append(delays, delay)
	}
	barrier := func(phase string) { order = append(order, phase) }
	path := &gameTransportChecks{
		beginDirect:     func() { order = append(order, "begin-direct") },
		confirmDirect:   func() { order = append(order, "confirm-direct") },
		beginFallback:   func() { order = append(order, "begin-fallback") },
		confirmFallback: func() { order = append(order, "confirm-fallback") },
	}
	messages, _ := exerciseLiveGame(t, "nonce", barrier, exchange, path)
	expected := []string{"game-message", "begin-direct", "game-direct-message", "confirm-direct", "begin-fallback", "game-fallback", "confirm-fallback"}
	for i := 1; i <= 4; i++ {
		expected = append(expected, fmt.Sprintf("game-soak-%d", i), "confirm-fallback")
	}
	expected = append(expected, "game-synced")
	if messages != 7 || !reflect.DeepEqual(order, expected) {
		t.Fatalf("unexpected game phases: messages=%d order=%v", messages, order)
	}
	if !reflect.DeepEqual(delays, []time.Duration{0, 0, 0, 30 * time.Second, 30 * time.Second, 30 * time.Second, 30 * time.Second}) {
		t.Fatalf("soak intervals shortened: %v", delays)
	}
	order = nil
	delays = nil
	messages, _ = exerciseLiveGame(t, "nonce", barrier, exchange, nil)
	if messages != 2 || !reflect.DeepEqual(order, []string{"game-message", "game-synced"}) ||
		!reflect.DeepEqual(delays, []time.Duration{0, 15 * time.Second}) {
		t.Fatal("original G3 relay session changed")
	}
}
