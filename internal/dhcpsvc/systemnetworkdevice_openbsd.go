//go:build openbsd

package dhcpsvc

import "golang.org/x/sys/unix"

// bpfDirectionIOCTL is the ioctl used to configure BPF packet direction.
const bpfDirectionIOCTL = unix.BIOCSDIRFILT

// bpfDirectionValue is the direction to ignore, so BPF capture is restricted
// to incoming packets.
const bpfDirectionValue = unix.BPF_DIRECTION_OUT
