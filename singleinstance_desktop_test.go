//go:build darwin || windows

package shell

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// argsLog collects what the first copy is handed.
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

func uniqueID(t *testing.T) string {
	return fmt.Sprintf("go-shell-test-%s-%d-%d", t.Name(), os.Getpid(), time.Now().UnixNano())
}

func first(t *testing.T, id string, log *argsLog) *singleInstance {
	t.Helper()

	release, err := acquireSingleInstance(id, nil, log.add)
	if err != nil {
		t.Fatalf("the first copy: %v", err)
	}

	t.Cleanup(release.close)
	return release
}

func TestASecondCopyHandsItsArgumentsToTheFirstAndIsTurnedAway(t *testing.T) {
	id := uniqueID(t)
	log := new(argsLog)
	first(t, id, log).ready()

	for _, args := range [][]string{{"agent"}, {"--flag", "with space", "ünïcode 漢字"}, nil, {}} {
		if _, err := acquireSingleInstance(id, args, nil); !errors.Is(err, ErrAlreadyRunning) {
			t.Fatalf("the second copy = %v, want %v", err, ErrAlreadyRunning)
		}
	}

	waitFor(t, "the arguments", func() bool { return len(log.snapshot()) == 4 })

	want := [][]string{{"agent"}, {"--flag", "with space", "ünïcode 漢字"}, nil, {}}
	for i, got := range log.snapshot() {
		if len(got) == 0 && len(want[i]) == 0 {
			continue
		}

		if !slices.Equal(got, want[i]) {
			t.Errorf("copy %d handed over %q, want %q", i, got, want[i])
		}
	}
}

func TestArgumentsWaitForTheGate(t *testing.T) {
	id := uniqueID(t)
	log := new(argsLog)
	primary := first(t, id, log)

	// The app is not up yet: the second copy is told its arguments arrived, but
	// the app does not see them.
	if _, err := acquireSingleInstance(id, []string{"early"}, nil); !errors.Is(err, ErrAlreadyRunning) {
		t.Fatalf("the second copy = %v", err)
	}

	time.Sleep(150 * time.Millisecond)

	if got := log.snapshot(); len(got) != 0 {
		t.Fatalf("the app saw %v before its window was open", got)
	}

	primary.ready()

	waitFor(t, "the early arguments", func() bool { return len(log.snapshot()) == 1 })

	if got := log.snapshot()[0]; !slices.Equal(got, []string{"early"}) {
		t.Fatalf("got %q", got)
	}
}

func TestLargeArgumentsArriveIntact(t *testing.T) {
	id := uniqueID(t)
	log := new(argsLog)
	first(t, id, log).ready()

	big := strings.Repeat("ü漢x", 60_000) // about 300 KB, below the limit
	if _, err := acquireSingleInstance(id, []string{big, "tail"}, nil); !errors.Is(err, ErrAlreadyRunning) {
		t.Fatalf("the second copy = %v", err)
	}

	waitFor(t, "the arguments", func() bool { return len(log.snapshot()) == 1 })

	if got := log.snapshot()[0]; len(got) != 2 || got[0] != big || got[1] != "tail" {
		t.Fatalf("the arguments were changed on the way (%d parts)", len(got))
	}
}

func TestAnOversizedMessageIsRefusedAndNotDelivered(t *testing.T) {
	id := uniqueID(t)
	log := new(argsLog)
	first(t, id, log).ready()

	tooBig := strings.Repeat("x", maxInstanceMessage+1024)

	_, err := acquireSingleInstance(id, []string{tooBig}, nil)
	if !errors.Is(err, ErrAlreadyRunning) || !strings.Contains(err.Error(), "could not be delivered") {
		t.Fatalf("the second copy = %v, want ErrAlreadyRunning noting that nothing was delivered", err)
	}

	time.Sleep(100 * time.Millisecond)

	if got := log.snapshot(); len(got) != 0 {
		t.Fatalf("the app was handed %d bytes of arguments", len(got[0][0]))
	}

	// The first copy is still serving.
	if _, err := acquireSingleInstance(id, []string{"after"}, nil); !errors.Is(err, ErrAlreadyRunning) {
		t.Fatalf("a later copy = %v", err)
	}

	waitFor(t, "the later arguments", func() bool { return len(log.snapshot()) == 1 })
}

func TestTheSlotIsFreeAgainOnceTheFirstCopyReleasesIt(t *testing.T) {
	id := uniqueID(t)
	log := new(argsLog)

	release, err := acquireSingleInstance(id, nil, log.add)
	if err != nil {
		t.Fatal(err)
	}

	release.close()

	again, err := acquireSingleInstance(id, nil, log.add)
	if err != nil {
		t.Fatalf("a new first copy after the release: %v", err)
	}

	again.close()
}

func TestDifferentNamesDoNotInterfere(t *testing.T) {
	log := new(argsLog)
	first(t, uniqueID(t)+"-a", log)

	other, err := acquireSingleInstance(uniqueID(t)+"-b", nil, log.add)
	if err != nil {
		t.Fatalf("an app with another name was turned away: %v", err)
	}

	other.close()
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()

	for range 200 {
		if cond() {
			return
		}

		time.Sleep(10 * time.Millisecond)
	}

	t.Fatalf("timed out waiting for %s", what)
}
