package serviceipc

import (
	"strings"
	"testing"
)

// Require the actual server log to name the expected overlay source IP.
func gameEntered(log, remoteIP string) bool {
	return gameEntryCount(log, remoteIP) > 0
}

func gameEntryCount(log, remoteIP string) int {
	count := 0
	for _, line := range strings.Split(log, "\n") {
		if strings.Contains(line, "player has entered the game.") && strings.Contains(line, "addr="+remoteIP+":") {
			count++
		}
	}
	return count
}

func gameOnline(log string) bool {
	online := false
	for _, line := range strings.Split(log, "\n") {
		if strings.Contains(line, "state change.") {
			if strings.Contains(line, "current=3") {
				online = true
			} else if online {
				// Do not accept a previous join after the client leaves.
				return false
			}
		}
	}
	return online
}

func gameMessage(log, marker string) bool {
	for _, line := range strings.Split(log, "\n") {
		if strings.Contains(line, "chat/") && strings.Contains(line, marker) {
			return true
		}
	}
	return false
}

func TestNativeGameEvidenceParsing(t *testing.T) {
	if !gameEntered("player has entered the game. ClientID=0 addr=10.160.0.2:50001", "10.160.0.2") {
		t.Fatal("expected actual server entry")
	}
	if gameEntered("player has entered the game. ClientID=0 addr=10.160.0.20:50001", "10.160.0.2") {
		t.Fatal("unrelated player accepted")
	}
	entry := "player has entered the game. ClientID=0 addr=10.160.0.2:50001"
	if gameEntryCount(entry+"\n"+entry, "10.160.0.2") != 2 {
		t.Fatal("re-entry evidence not detected")
	}
	if gameOnline("state change. last=2 current=3\nstate change. last=3 current=0\nstate change. last=2 current=3") {
		t.Fatal("reconnected game session incorrectly considered continuous")
	}
	if !gameOnline("state change. last=1 current=2\nstate change. last=2 current=3") ||
		gameOnline("state change. last=2 current=3\nstate change. last=3 current=0") {
		t.Fatal("incorrect online/disconnected evidence")
	}
	if !gameMessage("[chat/all]: ***: fixture-message", "fixture-message") || gameMessage("[server]: fixture-message", "fixture-message") {
		t.Fatal("chat evidence must originate from game chat")
	}
}
