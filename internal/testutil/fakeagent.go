package testutil

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"
)

// FakeAgent exercises ANSI, alternate screen, native resume, prompts and exit.
// Args are new|resume, native ID, and an optional first prompt.
func FakeAgent(args []string) int {
	if len(args) < 2 {
		return 2
	}
	if err := os.MkdirAll(".maestro", 0o700); err != nil {
		return 2
	}
	state := filepath.Join(".maestro", "fake-"+filepath.Base(args[1]))
	if args[0] == "resume" {
		if _, err := os.Stat(state); err != nil {
			fmt.Println("unknown session")
			return 3
		}
	} else {
		if err := os.WriteFile(state, []byte("session"), 0o600); err != nil {
			return 2
		}
	}
	f, err := os.OpenFile(filepath.Join(".maestro", "launches.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return 2
	}
	_ = json.NewEncoder(f).Encode(args)
	_ = f.Close()
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt)
	defer signal.Stop(signals)
	go func() { <-signals; os.Exit(0) }()
	fmt.Printf("\x1b[?1049h\x1b[2J\x1b[H\x1b[32mready %s %s\x1b[0m\r\n", args[0], args[1])
	input := bufio.NewScanner(os.Stdin)
	for input.Scan() {
		line := input.Text()
		// Maestro asks the outgoing agent to write a handoff file before a
		// switch. Answer it like a real agent so switching works end to end.
		if dest, ok := handoffTarget(line); ok {
			if err := os.WriteFile(dest, []byte("The task is complete. Agent-written handoff.\n"), 0o600); err != nil {
				return 3
			}
			fmt.Print("handoff ready\r\n")
			continue
		}
		switch line {
		case "exit":
			return 0
		case "crash":
			return 7
		case "approve":
			fmt.Print("Allow command?")
		default:
			fmt.Printf("working: %s\r\n", line)
			time.Sleep(80 * time.Millisecond)
			fmt.Print("done\r\n\a")
		}
	}
	return 0
}

// handoffTarget extracts the handoff path from a Maestro wrap-up request.
func handoffTarget(line string) (string, bool) {
	const marker = "Write your goal, decisions, completed work, outstanding work, tests, blockers and next steps to "
	at := strings.Index(line, marker)
	if at < 0 {
		return "", false
	}
	rest := line[at+len(marker):]
	end := strings.Index(rest, ". Write the complete file")
	if end < 0 {
		return "", false
	}
	path := strings.TrimSpace(rest[:end])
	if path == "" {
		return "", false
	}
	return path, true
}
