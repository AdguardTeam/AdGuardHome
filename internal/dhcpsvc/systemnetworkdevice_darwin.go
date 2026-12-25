//go:build darwin

package dhcpsvc

import "golang.org/x/sys/unix"

// bpfDirectionIOCTL is the ioctl used to configure BPF packet direction.
const bpfDirectionIOCTL = unix.BIOCSSEESENT

// bpfDirectionValue restricts BPF capture to incoming packets.
const bpfDirectionValue = 0
