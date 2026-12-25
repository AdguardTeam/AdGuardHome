//go:build windows

package dhcpsvc

import (
	"context"
	"fmt"

	"github.com/AdguardTeam/golibs/errors"
)

// openPacketDevice returns an error wrapping [errors.ErrUnsupported] since raw
// packet devices are not supported on Windows.  conf must be valid.
func openPacketDevice(
	_ context.Context,
	_ *NetworkDeviceConfig,
) (dev NetworkDevice, err error) {
	return nil, fmt.Errorf("packet devices: %w", errors.ErrUnsupported)
}
