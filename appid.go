package shell

import (
	"errors"
	"fmt"
	"unicode"
)

// validateAppUserModelID checks an AppUserModelID by the rules of Windows: at
// most 128 characters and no spaces.
func validateAppUserModelID(id string) error {
	if id == "" {
		return errors.New("shell: AppUserModelID is empty")
	}

	if len([]rune(id)) > 128 {
		return errors.New("shell: AppUserModelID is longer than 128 characters")
	}

	for _, r := range id {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return fmt.Errorf("shell: AppUserModelID %q must not contain spaces or control characters", id)
		}
	}

	return nil
}
