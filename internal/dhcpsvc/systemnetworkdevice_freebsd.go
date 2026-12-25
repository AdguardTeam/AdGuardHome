//go:build freebsd

package dhcpsvc

import "golang.org/x/sys/unix"

// bpfDirectionIOCTL is the ioctl used to configure BPF packet direction.
//
// BIOCSSEESENT is an alias of BIOCSDIRECTION on FreeBSD.
const bpfDirectionIOCTL = unix.BIOCSDIRECTION

// bpfDirectionValue restricts BPF capture to incoming packets.  BPF_D_IN is 0
// on FreeBSD.
const bpfDirectionValue = 0
