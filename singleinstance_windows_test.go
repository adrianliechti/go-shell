//go:build windows

package shell

import (
	"errors"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestWhenTheFirstCopyCannotBeReachedTheSecondSaysSo(t *testing.T) {
	id := uniqueID(t)

	// Something holds the mutex but serves no pipe: a first copy that is stuck.
	mutexName, _, _, err := instanceNames(id)
	if err != nil {
		t.Fatal(err)
	}

	name, _ := windows.UTF16PtrFromString(mutexName)
	mutex, err := windows.CreateMutex(nil, false, name)
	if err != nil {
		t.Fatal(err)
	}

	defer windows.CloseHandle(mutex)

	previous := instanceConnectTimeout
	instanceConnectTimeout = 200 * time.Millisecond
	defer func() { instanceConnectTimeout = previous }()

	_, err = acquireSingleInstance(id, []string{"x"}, nil)
	if !errors.Is(err, ErrAlreadyRunning) || !strings.Contains(err.Error(), "could not be delivered") {
		t.Fatalf("the second copy = %v", err)
	}
}

func TestSomeoneElseHoldingThePipeNameStopsTheFirstCopyFromTrustingIt(t *testing.T) {
	id := uniqueID(t)

	_, pipeName, sid, err := instanceNames(id)
	if err != nil {
		t.Fatal(err)
	}

	// Another process of the same user made the pipe before the first copy did.
	squatter, err := startInstanceServer(pipeName, sid, func([]string) {})
	if err != nil {
		t.Fatal(err)
	}

	defer squatter.stop()

	if release, err := acquireSingleInstance(id, nil, nil); err == nil {
		release.close()
		t.Fatal("the first copy served a pipe that something else had created")
	}

	// And the lock was given back rather than leaked.
	mutexName, _, _, _ := instanceNames(id)
	name, _ := windows.UTF16PtrFromString(mutexName)

	mutex, err := windows.CreateMutex(nil, false, name)
	if err != nil {
		t.Fatalf("the mutex was left taken: %v", err)
	}

	windows.CloseHandle(mutex)
}

func TestReleaseReturnsPromptlyEvenWithAnIdleClient(t *testing.T) {
	id := uniqueID(t)
	log := new(argsLog)

	release, err := acquireSingleInstance(id, nil, log.add)
	if err != nil {
		t.Fatal(err)
	}

	_, pipeName, _, _ := instanceNames(id)
	name, _ := windows.UTF16PtrFromString(pipeName)

	// A client that connects and sends nothing.
	idle, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}

	defer windows.CloseHandle(idle)

	done := make(chan struct{})
	go func() {
		release.close()
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("release did not return")
	}
}
