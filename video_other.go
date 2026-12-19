//go:build !darwin && !windows

package shell

func platformDecodes(string) bool { return false }
