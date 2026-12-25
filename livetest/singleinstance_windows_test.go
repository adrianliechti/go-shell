//go:build windows

package livetest

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	shell "github.com/adrianliechti/go-shell"
)

// instanceID names the app for this test run, so runs do not turn each other away.
var instanceID = fmt.Sprintf("go-shell-livetest-%d", os.Getpid())

const secondInstanceEnv = "GOSHELL_LIVETEST_SECOND_INSTANCE"

// exitCodeAlreadyRunning is what the child exits with when Run says another copy
// is running, as an app would.
const exitCodeAlreadyRunning = 3

var secondArgs argsLog

type argsLog struct {
	mu   sync.Mutex
	list [][]string
}

func (l *argsLog) add(args []string) {
	l.mu.Lock()
	l.list = append(l.list, args)
	l.mu.Unlock()
}

func (l *argsLog) snapshot() [][]string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([][]string(nil), l.list...)
}

// runAsSecondInstance is the test binary behaving as a second copy of the app:
// the same SingleInstance name, whatever arguments it was started with.
func runAsSecondInstance() (exitCode int, ok bool) {
	id := os.Getenv(secondInstanceEnv)
	if id == "" {
		return 0, false
	}

	// Without a first copy this one would become it and run for ever.
	time.AfterFunc(15*time.Second, func() { os.Exit(4) })

	err := shell.Run(shell.Options{Title: "second", URL: "http://127.0.0.1:1", SingleInstance: id})

	switch {
	case errors.Is(err, shell.ErrAlreadyRunning):
		return exitCodeAlreadyRunning, true
	case err != nil:
		fmt.Fprintln(os.Stderr, "second instance:", err)
		return 1, true
	default:
		return 0, true
	}
}

func startSecondInstance(t *testing.T, args ...string) int {
	t.Helper()

	cmd := exec.Command(os.Args[0], args...)
	cmd.Env = append(os.Environ(), secondInstanceEnv+"="+instanceID)

	output, err := cmd.CombinedOutput()

	var exit *exec.ExitError
	switch {
	case err == nil:
		return 0
	case errors.As(err, &exit):
		if len(output) > 0 {
			t.Logf("second instance output: %s", output)
		}

		return exit.ExitCode()
	default:
		t.Fatalf("cannot start the second instance: %v", err)
		return -1
	}
}

func TestASecondProcessIsTurnedAwayAndItsCommandLineReachesTheFirst(t *testing.T) {
	before := len(secondArgs.snapshot())

	args := []string{"agent", "--name=with space", "ünï 漢字"}
	if code := startSecondInstance(t, args...); code != exitCodeAlreadyRunning {
		t.Fatalf("the second process exited with %d, want %d (Run returning ErrAlreadyRunning)", code, exitCodeAlreadyRunning)
	}

	waitFor(t, "the arguments in the first process", func() bool { return len(secondArgs.snapshot()) == before+1 })

	if got := secondArgs.snapshot()[before]; !slices.Equal(got, args) {
		t.Fatalf("the first process was handed %q, want %q", got, args)
	}
}

func TestSeveralSecondProcessesAreHandedOverInOrder(t *testing.T) {
	before := len(secondArgs.snapshot())

	for i := range 3 {
		if code := startSecondInstance(t, fmt.Sprintf("open-%d", i)); code != exitCodeAlreadyRunning {
			t.Fatalf("process %d exited with %d", i, code)
		}
	}

	waitFor(t, "three hand-overs", func() bool { return len(secondArgs.snapshot()) == before+3 })

	var got []string
	for _, args := range secondArgs.snapshot()[before:] {
		got = append(got, strings.Join(args, " "))
	}

	if want := []string{"open-0", "open-1", "open-2"}; !slices.Equal(got, want) {
		t.Fatalf("handed over %v, want %v", got, want)
	}
}
