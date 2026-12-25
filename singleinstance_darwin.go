package shell

/*
#cgo LDFLAGS: -framework Security
#include <Security/AuthSession.h>
#include <unistd.h>
*/
import "C"

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"
)

// The system's private per-user directory is stable across launches from
// Finder and the terminal. An arbitrary TMPDIR need not be private or stable.
func instancePath(id string) (string, error) {
	var dir [unix.PathMax]C.char
	if n := C.confstr(C._CS_DARWIN_USER_TEMP_DIR, &dir[0], C.size_t(len(dir))); n == 0 || n > C.size_t(len(dir)) {
		return "", errors.New("shell: cannot find the user's temporary directory")
	}
	var session C.SecuritySessionId
	if C.SessionGetInfo(C.callerSecuritySession, &session, nil) != 0 {
		return "", errors.New("shell: cannot identify the user's session")
	}
	key := instanceKey(id, fmt.Sprintf("%d|%d", os.Getuid(), session))
	return filepath.Join(C.GoString(&dir[0]), "go-shell-"+key), nil
}

// Keep the lock file in place throughout. Removing it on exit could let
// different copies lock different files while another launch is in progress.
func claimInstance(id string, args []string, deliver func([]string)) (func(), error) {
	path, err := instancePath(id)
	if err != nil {
		return nil, err
	}
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR|unix.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, fmt.Errorf("shell: open single-instance lock: %w", err)
	}
	if err := unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		lock.Close()
		if !errors.Is(err, unix.EWOULDBLOCK) {
			return nil, fmt.Errorf("shell: take single-instance lock: %w", err)
		}
		if err := sendToFirstInstance(path, args); err != nil {
			return nil, fmt.Errorf("%w (its arguments could not be delivered: %v)", ErrAlreadyRunning, err)
		}
		return nil, ErrAlreadyRunning
	}

	// Only the holder may clean up a socket left by a terminated process.
	if info, err := os.Lstat(path); err == nil && info.Mode()&os.ModeSocket != 0 {
		os.Remove(path)
	}
	listener, err := net.Listen("unix", path)
	if err != nil {
		lock.Close()
		return nil, fmt.Errorf("shell: listen for a second instance: %w", err)
	}
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				conn.SetDeadline(time.Now().Add(instanceReadTimeout))
				receiveInstanceMessage(conn, deliver)
			}()
		}
	}()
	return func() {
		listener.Close()
		lock.Close()
	}, nil
}

func sendToFirstInstance(path string, args []string) error {
	deadline := time.Now().Add(instanceConnectTimeout)
	for {
		conn, err := net.DialTimeout("unix", path, time.Until(deadline))
		if err == nil {
			defer conn.Close()
			conn.SetDeadline(time.Now().Add(instanceReplyTimeout))
			return sendInstanceMessage(conn, args)
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("cannot reach the running app: %w", err)
		}
		time.Sleep(50 * time.Millisecond)
	}
}
