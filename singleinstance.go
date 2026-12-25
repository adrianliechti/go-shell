package shell

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"time"
)

// ErrAlreadyRunning indicates that another process holds
// [Options.SingleInstance]. Run returns this value directly when the first
// process acknowledges receipt of the arguments. A wrapped error matching
// errors.Is(err, ErrAlreadyRunning) reports a delivery failure.
//
//	if err := shell.Run(opts); err != nil && err != shell.ErrAlreadyRunning {
//		log.Print(err)
//	}
var ErrAlreadyRunning = errors.New("shell: another instance of the app is already running")

// instanceMessage is what a turned-away copy sends the first one.
type instanceMessage struct {
	Args []string `json:"args"`
}

// maxInstanceMessage bounds what the first copy reads from a connection, as the
// pipe is open to every process of the same user.
const maxInstanceMessage = 1 << 20

// instanceKey is a short name for SingleInstance that is safe in kernel object
// names, however the app spelled it. scope separates users and sessions.
func instanceKey(id, scope string) string {
	sum := sha256.Sum256([]byte(id + "\x00" + scope))
	return hex.EncodeToString(sum[:12])
}

// The first process can acknowledge a launch while native windows are still
// starting. Only deliver it to the app after startup succeeds.
type singleInstance struct {
	started chan struct{}
	stopped chan struct{}
	release func()
	events  callbacks
}

func acquireSingleInstance(id string, args []string, onSecond func([]string)) (*singleInstance, error) {
	i := &singleInstance{started: make(chan struct{}), stopped: make(chan struct{})}
	release, err := claimInstance(id, args, func(args []string) {
		if onSecond == nil {
			return
		}
		i.events.post(func() {
			select {
			case <-i.started:
			case <-i.stopped:
				return
			}
			select {
			case <-i.stopped:
			default:
				onSecond(args)
			}
		})
	})
	if err != nil {
		return nil, err
	}
	i.release = release
	return i, nil
}

func (i *singleInstance) ready() {
	if i != nil {
		close(i.started)
	}
}

func (i *singleInstance) close() {
	close(i.stopped)
	i.release()
}

// The first copy may be between taking the lock and opening its listener.
var instanceConnectTimeout = 3 * time.Second

const (
	instanceReplyTimeout = 5 * time.Second
	instanceReadTimeout  = 5 * time.Second
)

func sendInstanceMessage(conn io.ReadWriter, args []string) error {
	data, err := json.Marshal(instanceMessage{Args: args})
	if err != nil {
		return err
	}
	if len(data) > maxInstanceMessage {
		return errors.New("arguments exceed 1 MiB")
	}
	if _, err := conn.Write(data); err != nil {
		return err
	}
	var reply [3]byte
	if _, err := io.ReadFull(conn, reply[:]); err != nil || string(reply[:]) != "ok\n" {
		return errors.New("the running app did not confirm")
	}
	return nil
}

func receiveInstanceMessage(conn io.ReadWriter, deliver func([]string)) bool {
	var message instanceMessage
	if err := json.NewDecoder(io.LimitReader(conn, maxInstanceMessage)).Decode(&message); err != nil {
		return false
	}
	deliver(message.Args)
	_, err := io.WriteString(conn, "ok\n")
	return err == nil
}
