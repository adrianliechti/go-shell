package shell

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
)

// ErrAlreadyRunning is what Run returns in a copy of the app that was turned
// away because another one holds Options.SingleInstance. The first copy has
// been handed this one's arguments by then, so the usual response is to exit
// quietly:
//
//	if err := shell.Run(opts); errors.Is(err, shell.ErrAlreadyRunning) {
//		return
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
