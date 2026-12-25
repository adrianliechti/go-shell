//go:build !darwin && !windows

package shell

import "errors"

func listDisplays() ([]Display, error) { return nil, errors.ErrUnsupported }
func cursorPoint() (Point, error)      { return Point{}, errors.ErrUnsupported }
func displayAt(Point) (Display, error) { return Display{}, errors.ErrUnsupported }
