//go:build windows

package shell

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// One copy of the app per user session. The first one holds a named mutex, which
// Windows releases when its process ends however it ends, and serves a named
// pipe. A later copy that finds the mutex taken sends its arguments through the
// pipe and gives up. The pipe is open to this user alone and refuses remote
// clients.

// The timeouts are variables so that tests can shorten them.
var (
	instanceConnectTimeout = 3 * time.Second // how long a turned-away copy keeps trying to reach the first
	instanceReplyTimeout   = 5 * time.Second
	instanceReadTimeout    = 5 * time.Second
)

// secondInstanceGate keeps the first copy from handing arguments to the app
// before its first window is open.
var secondInstanceGate struct {
	mu   sync.Mutex
	ch   chan struct{}
	once *sync.Once
}

func openSecondInstanceGate() {
	secondInstanceGate.mu.Lock()
	ch, once := secondInstanceGate.ch, secondInstanceGate.once
	secondInstanceGate.mu.Unlock()

	if once != nil {
		once.Do(func() { close(ch) })
	}
}

// instanceNames are the kernel object names for an app, private to the current
// user and session.
func instanceNames(id string) (mutex, pipe, sid string, err error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return "", "", "", fmt.Errorf("shell: cannot tell which user runs the app: %w", err)
	}

	sid = user.User.Sid.String()

	var session uint32
	if err := windows.ProcessIdToSessionId(windows.GetCurrentProcessId(), &session); err != nil {
		return "", "", "", fmt.Errorf("shell: cannot tell the session of the app: %w", err)
	}

	key := instanceKey(id, fmt.Sprintf("%s|%d", sid, session))

	return `Local\go-shell-` + key, `\\.\pipe\go-shell-` + key, sid, nil
}

// acquireSingleInstance makes this copy the first one, or hands its arguments
// to the first and returns ErrAlreadyRunning. The returned function gives the
// slot up.
func acquireSingleInstance(id string, args []string, onSecond func([]string)) (func(), error) {
	mutexName, pipeName, sid, err := instanceNames(id)
	if err != nil {
		return nil, err
	}

	name, err := windows.UTF16PtrFromString(mutexName)
	if err != nil {
		return nil, fmt.Errorf("shell: SingleInstance: %w", err)
	}

	mutex, err := windows.CreateMutex(nil, false, name)
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		windows.CloseHandle(mutex)

		if sendErr := sendToFirstInstance(pipeName, args); sendErr != nil {
			return nil, fmt.Errorf("%w (its arguments could not be delivered: %v)", ErrAlreadyRunning, sendErr)
		}

		return nil, ErrAlreadyRunning
	}

	if err != nil {
		return nil, fmt.Errorf("shell: cannot take the single-instance lock: %w", err)
	}

	gate, once := make(chan struct{}), new(sync.Once)

	secondInstanceGate.mu.Lock()
	secondInstanceGate.ch, secondInstanceGate.once = gate, once
	secondInstanceGate.mu.Unlock()

	server, err := startInstanceServer(pipeName, sid, func(args []string) {
		<-gate
		if onSecond != nil {
			onSecond(args)
		}
	})
	if err != nil {
		windows.CloseHandle(mutex)
		return nil, err
	}

	return func() {
		// A callback waiting for the gate must not outlive the app.
		once.Do(func() { close(gate) })
		server.stop()
		windows.CloseHandle(mutex)
	}, nil
}

// sendToFirstInstance delivers args and waits for the first copy to confirm. The
// first copy may still be starting up, so a missing pipe is retried for a while.
func sendToFirstInstance(pipeName string, args []string) error {
	name, err := windows.UTF16PtrFromString(pipeName)
	if err != nil {
		return err
	}

	var handle windows.Handle

	deadline := time.Now().Add(instanceConnectTimeout)
	for {
		handle, err = windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, 0, 0)
		if err == nil {
			break
		}

		if time.Now().After(deadline) {
			return fmt.Errorf("cannot reach the running app: %w", err)
		}

		time.Sleep(50 * time.Millisecond)
	}

	file := os.NewFile(uintptr(handle), "single-instance pipe")
	defer file.Close()

	timer := time.AfterFunc(instanceReplyTimeout, func() { windows.CancelIoEx(handle, nil) })
	defer timer.Stop()

	if err := json.NewEncoder(file).Encode(instanceMessage{Args: args}); err != nil {
		return err
	}

	reply := make([]byte, 3)
	if _, err := io.ReadFull(file, reply); err != nil || string(reply) != "ok\n" {
		return errors.New("the running app did not confirm")
	}

	return nil
}

type instanceServer struct {
	pipeName string
	stopping atomic.Bool
	done     chan struct{}
}

func startInstanceServer(pipeName, sid string, deliver func([]string)) (*instanceServer, error) {
	// Only this user, and no one else, may connect.
	descriptor, err := windows.SecurityDescriptorFromString("D:P(A;;GA;;;" + sid + ")")
	if err != nil {
		return nil, fmt.Errorf("shell: single-instance pipe security: %w", err)
	}

	attrs := &windows.SecurityAttributes{SecurityDescriptor: descriptor}
	attrs.Length = uint32(unsafe.Sizeof(*attrs))

	name, err := windows.UTF16PtrFromString(pipeName)
	if err != nil {
		return nil, err
	}

	create := func(first bool) (windows.Handle, error) {
		flags := uint32(windows.PIPE_ACCESS_DUPLEX)
		if first {
			// Fails if something else already made the pipe: the name is ours alone.
			flags |= windows.FILE_FLAG_FIRST_PIPE_INSTANCE
		}

		return windows.CreateNamedPipe(name, flags,
			windows.PIPE_TYPE_BYTE|windows.PIPE_READMODE_BYTE|windows.PIPE_WAIT|windows.PIPE_REJECT_REMOTE_CLIENTS,
			windows.PIPE_UNLIMITED_INSTANCES, 4096, 4096, 0, attrs)
	}

	pipe, err := create(true)
	if err != nil {
		return nil, fmt.Errorf("shell: cannot create the single-instance pipe: %w", err)
	}

	s := &instanceServer{pipeName: pipeName, done: make(chan struct{})}
	events := new(callbacks)

	go func() {
		defer close(s.done)

		for {
			err := windows.ConnectNamedPipe(pipe, nil)
			if s.stopping.Load() {
				windows.CloseHandle(pipe)
				return
			}

			if err != nil && !errors.Is(err, windows.ERROR_PIPE_CONNECTED) {
				windows.CloseHandle(pipe)
			} else {
				go serveInstanceConnection(pipe, events, deliver)
			}

			if pipe, err = create(false); err != nil {
				return
			}
		}
	}()

	return s, nil
}

// serveInstanceConnection reads one message, queues it for the app and confirms.
func serveInstanceConnection(handle windows.Handle, events *callbacks, deliver func([]string)) {
	file := os.NewFile(uintptr(handle), "single-instance pipe")
	defer file.Close()

	// A client that connects and says nothing must not hold the handle forever.
	timer := time.AfterFunc(instanceReadTimeout, func() { windows.CancelIoEx(handle, nil) })
	defer timer.Stop()

	var message instanceMessage
	if err := json.NewDecoder(io.LimitReader(file, maxInstanceMessage)).Decode(&message); err != nil {
		return
	}

	events.post(func() { deliver(message.Args) })

	file.Write([]byte("ok\n"))
	windows.FlushFileBuffers(handle)
	windows.DisconnectNamedPipe(handle)
}

// stop ends the server. The loop waits in ConnectNamedPipe, so a connection
// from here wakes it.
func (s *instanceServer) stop() {
	s.stopping.Store(true)

	if name, err := windows.UTF16PtrFromString(s.pipeName); err == nil {
		if handle, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, 0, 0); err == nil {
			windows.CloseHandle(handle)
		}
	}

	select {
	case <-s.done:
	case <-time.After(2 * time.Second):
	}
}
