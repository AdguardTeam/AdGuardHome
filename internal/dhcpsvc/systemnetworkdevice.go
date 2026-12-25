package dhcpsvc

import (
	"context"
)

// NewSystemNetworkDeviceManager returns the production implementation of
// [NetworkDeviceManager].  The manager is stateless, so every Open call creates
// a new device through the platform-specific implementation.
func NewSystemNetworkDeviceManager() (m NetworkDeviceManager) {
	return &systemNetworkDeviceManager{}
}

// systemNetworkDeviceManager is the OS-specific implementation of
// [NetworkDeviceManager].
type systemNetworkDeviceManager struct{}

// type check
var _ NetworkDeviceManager = (*systemNetworkDeviceManager)(nil)

// Open implements the [NetworkDeviceManager] interface for
// *systemNetworkDeviceManager.
func (m *systemNetworkDeviceManager) Open(
	ctx context.Context,
	conf *NetworkDeviceConfig,
) (dev NetworkDevice, err error) {
	return openPacketDevice(ctx, conf)
}
