//go:build !windows && !linux && !darwin

package protocol

import "errors"

func Register(string) error {
	return errors.New("govnc:// protocol registration is not supported on this platform")
}
