// Package livetest holds tests that drive real windows of the shell. They run
// the app's event loop on the test binary's main goroutine, which the tests of
// package shell cannot do.
package livetest
