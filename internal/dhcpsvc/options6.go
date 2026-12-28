package dhcpsvc

import (
	"encoding"
	"encoding/binary"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/AdguardTeam/golibs/validate"
	"github.com/gopacket/gopacket/layers"
)

// iaNAMinLen is the minimum length of an IA_NA option data field, in bytes.
//
// See RFC 9915 Section 21.4.
const iaNAMinLen = 12

// IANAOption represents a parsed IA_NA (Identity Association for Non-temporary
// Addresses) option.
//
// See RFC 9915 Section 21.4.
type IANAOption struct {
	// Nested are the IA Address options Nested within this IA_NA.
	Nested []IAAddrOption

	// ID is the Identity Association Identifier, a 4-octet value uniquely
	// identifying this IA within the client.
	//
	// TODO(e.burkov):  Add new type.
	ID uint32

	// T1 is the time after which the client must contact the same server to
	// extend the lifetimes of the addresses in this IA.
	T1 time.Duration

	// T2 is the time after which the client may contact any available server to
	// extend the lifetimes.
	T2 time.Duration
}

// type check
var _ encoding.BinaryUnmarshaler = (*IANAOption)(nil)

// UnmarshalBinary implements the [encoding.BinaryUnmarshaler] interface for
// *IANAOption.  data should have the following format:
//
//	 0                   1                   2                   3
//	 0 1 2 3 4 5 6 7 8 9 0 1 2 3 4 5 6 7 8 9 0 1 2 3 4 5 6 7 8 9 0 1
//	+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
//	|                        IAID (4 octets)                        |
//	+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
//	|                              T1                               |
//	+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
//	|                              T2                               |
//	+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
//	|                                                               |
//	.                         IA_NA-options                         .
//	.                                                               .
//	+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
func (opt *IANAOption) UnmarshalBinary(data []byte) (err error) {
	err = validate.NoLessThan("data length", len(data), iaNAMinLen)
	if err != nil {
		// Don't wrap the error, since it's informative enough as is.
		return err
	}

	opt.ID = binary.BigEndian.Uint32(data[0:4])
	opt.T1 = time.Duration(binary.BigEndian.Uint32(data[4:8])) * time.Second
	opt.T2 = time.Duration(binary.BigEndian.Uint32(data[8:12])) * time.Second

	// Parse the nested options that follow the fixed fields.
	nested := data[iaNAMinLen:]
	for i := 0; len(nested) >= 4; i++ {
		code := layers.DHCPv6Opt(binary.BigEndian.Uint16(nested[0:2]))
		l := int(binary.BigEndian.Uint16(nested[2:4]))

		err = validate.NoGreaterThan("nested option length", l, len(nested)-4)
		if err != nil {
			return fmt.Errorf("nested option at index %d: %w", i, err)
		}

		if code == layers.DHCPv6OptIAAddr {
			addr := IAAddrOption{}
			err = addr.UnmarshalBinary(nested[4 : 4+l])
			if err != nil {
				return fmt.Errorf("nested ia_addr at index %d: %w", i, err)
			}

			opt.Nested = append(opt.Nested, addr)
		}

		nested = nested[4+l:]
	}

	return nil
}

// Encode serializes opt into a DHCPv6 IA_NA option.  Each contained
// [IAAddrOption] is encoded as a nested IA Address option.
func (opt IANAOption) Encode() (iaOpt layers.DHCPv6Option) {
	// Each nested IA Address option: code (2) + length (2) + data (24).
	const nestedAddrSize = 2 + 2 + iaAddrDataLen

	data := make([]byte, 0, iaNAMinLen+len(opt.Nested)*nestedAddrSize)

	data = binary.BigEndian.AppendUint32(data, opt.ID)
	data = binary.BigEndian.AppendUint32(data, uint32(opt.T1.Seconds()))
	data = binary.BigEndian.AppendUint32(data, uint32(opt.T2.Seconds()))

	for _, addr := range opt.Nested {
		data = addr.appendTo(data)
	}

	return layers.NewDHCPv6Option(layers.DHCPv6OptIANA, data)
}

// requestedAddr returns the first requested address within iana, if any.
func (opt IANAOption) requestedAddr() (addr netip.Addr, ok bool) {
	if len(opt.Nested) == 0 {
		return netip.Addr{}, false
	}

	addr = opt.Nested[0].Addr

	return addr, addr.IsValid()
}

// iaAddrDataLen is the minimum length of an IA Address option data field, which
// is encoded [iaAddrOption], in bytes, excluding any nested options.  It
// consists of the IPv6 address (16 bytes) and the preferred and valid lifetimes
// (4 bytes each).
const iaAddrDataLen = 24

// IAAddrOption represents a parsed IA Address option.
//
// See RFC 9915 Section 21.6.
type IAAddrOption struct {
	// Addr is the IPv6 address.
	Addr netip.Addr

	// PreferredLifetime is the preferred lifetime of the address.  When it is
	// zero, the address is deprecated.
	PreferredLifetime time.Duration

	// ValidLifetime is the valid lifetime of the address.  When it is zero, the
	// address is no longer valid.
	ValidLifetime time.Duration
}

// type check
var _ encoding.BinaryUnmarshaler = (*IAAddrOption)(nil)

// UnmarshalBinary implements the [encoding.BinaryUnmarshaler] interface for
// *IAAddrOption.  Nested options within IA Address, if any, are
// ignored.  data should have the following format:
//
//	 0                   1                   2                   3
//	 0 1 2 3 4 5 6 7 8 9 0 1 2 3 4 5 6 7 8 9 0 1 2 3 4 5 6 7 8 9 0 1
//	+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
//	|                                                               |
//	|                         IPv6-address                          |
//	|                                                               |
//	|                                                               |
//	+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
//	|                      preferred-lifetime                       |
//	+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
//	|                        valid-lifetime                         |
//	+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
//	.                                                               .
//	.                        IAaddr-options                         .
//	.                                                               .
//	+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
func (ia *IAAddrOption) UnmarshalBinary(data []byte) (err error) {
	err = validate.NoLessThan("data length", len(data), iaAddrDataLen)
	if err != nil {
		// Don't wrap the error, since it's informative enough as is.
		return err
	}

	var ok bool
	ia.Addr, ok = netip.AddrFromSlice(data[0:16])
	if !ok {
		return fmt.Errorf("ia_addr: invalid ipv6 address bytes")
	}

	ia.PreferredLifetime = time.Duration(binary.BigEndian.Uint32(data[16:20])) * time.Second
	ia.ValidLifetime = time.Duration(binary.BigEndian.Uint32(data[20:24])) * time.Second

	return nil
}

// appendTo returns the data portion of the IA Address option encoding, suitable
// for use as a nested option inside an IA_NA.
func (ia IAAddrOption) appendTo(orig []byte) (data []byte) {
	data = orig

	data = binary.BigEndian.AppendUint16(data, uint16(layers.DHCPv6OptIAAddr))
	data = binary.BigEndian.AppendUint16(data, uint16(iaAddrDataLen))

	// [netip.Addr.AppendBinary] never returns errors.
	data, _ = ia.Addr.AppendBinary(data)

	data = binary.BigEndian.AppendUint32(data, uint32(ia.PreferredLifetime.Seconds()))
	data = binary.BigEndian.AppendUint32(data, uint32(ia.ValidLifetime.Seconds()))

	return data
}

// newServerDUID creates a DUID-LL (Link-Layer Address) from the given MAC
// address per RFC 9915 §11.4.  The result is deterministic: the same MAC
// address always produces the same DUID, satisfying the stability requirement
// of §11.  mac must be a valid MAC address according to [netutil.ValidateMAC].
func newServerDUID(mac net.HardwareAddr) (duid *layers.DHCPv6DUID) {
	return &layers.DHCPv6DUID{
		Type:             layers.DHCPv6DUIDTypeLL,
		HardwareType:     HardwareTypeEthernet,
		LinkLayerAddress: mac,
	}
}

// findOption6 returns the data of the first option with the given code in
// opts.  It returns nil and false if no such option is found.
func findOption6(opts layers.DHCPv6Options, code layers.DHCPv6Opt) (data []byte, ok bool) {
	for _, opt := range opts {
		if opt.Code == code {
			return opt.Data, true
		}
	}

	return nil, false
}

// clientDUID6 returns the data of the Client Identifier option (option 1) of
// msg.
func clientDUID6(opts layers.DHCPv6Options) (duid []byte, ok bool) {
	return findOption6(opts, layers.DHCPv6OptClientID)
}

// serverDUID6 returns the data of the Server Identifier option (option 2) of
// msg.
func serverDUID6(opts layers.DHCPv6Options) (duid []byte, ok bool) {
	return findOption6(opts, layers.DHCPv6OptServerID)
}

// DefaultSolMaxRT is the recommended SOL_MAX_RT value sent to clients.  It caps
// the client's solicit retransmission interval.
//
// See RFC 9915 Section 21.24.
const DefaultSolMaxRT = 1 * time.Hour

// newPreferenceOption returns a DHCPv6 Preference option with the given value.
//
// See RFC 9915 Section 21.8.
func newPreferenceOption(pref byte) (opt layers.DHCPv6Option) {
	return layers.NewDHCPv6Option(layers.DHCPv6OptPreference, []byte{pref})
}

// newSOLMaxRTOption returns a DHCPv6 SOL_MAX_RT option with the given value.
//
// See RFC 9915 Section 21.24.
func newSOLMaxRTOption(rtt time.Duration) (opt layers.DHCPv6Option) {
	data := binary.BigEndian.AppendUint32(nil, uint32(rtt.Seconds()))

	return layers.NewDHCPv6Option(layers.DHCPv6OptSolMaxRt, data)
}

// newStatusCodeOption returns a DHCPv6 Status Code option with the given
// status.
//
// See RFC 9915 Section 21.13.
func newStatusCodeOption(status layers.DHCPv6StatusCode) (opt layers.DHCPv6Option) {
	data := binary.BigEndian.AppendUint16(nil, uint16(status))

	return layers.NewDHCPv6Option(layers.DHCPv6OptStatusCode, data)
}

// newIANAWithStatus returns a DHCPv6 IA_NA option carrying only a Status Code
// nested option, with T1 and T2 set to zero.  It is used when the server can't
// assign an address to the requested IA.
//
// See RFC 9915 Sections 21.4 and 21.13.
func newIANAWithStatus(iaid uint32, status layers.DHCPv6StatusCode) (opt layers.DHCPv6Option) {
	// Nested Status Code option: code (2) + length (2) + status (2) = 6 bytes.
	const statusOptLen = 6

	data := make([]byte, 0, iaNAMinLen+statusOptLen)

	data = binary.BigEndian.AppendUint32(data, iaid)
	// T1 and T2 are set to zero.
	data = binary.BigEndian.AppendUint32(data, 0)
	data = binary.BigEndian.AppendUint32(data, 0)

	// Nested Status Code option.
	data = binary.BigEndian.AppendUint16(data, uint16(layers.DHCPv6OptStatusCode))

	// The length of the Status Code option data is 2 bytes.
	data = binary.BigEndian.AppendUint16(data, 2)
	data = binary.BigEndian.AppendUint16(data, uint16(status))

	return layers.NewDHCPv6Option(layers.DHCPv6OptIANA, data)
}

// requestedOptions6 returns the list of option codes in the Option Request
// option of msg, if any.  msg must not be nil.
//
// TODO(e.burkov):  Use [iter.Seq].
func requestedOptions6(msg *layers.DHCPv6) (codes []layers.DHCPv6Opt) {
	data, ok := findOption6(msg.Options, layers.DHCPv6OptOro)
	if !ok {
		return nil
	}

	for codeData := range slices.Chunk(data, 2) {
		if len(codeData) != 2 {
			return codes
		}

		code := binary.BigEndian.Uint16(codeData)
		codes = append(codes, layers.DHCPv6Opt(code))
	}

	return codes
}

// clientFQDN6 returns the client's fully qualified domain name without trailing
// dot from the Client FQDN option of msg, if any.
//
// See RFC 4704.
func clientFQDN6(msg *layers.DHCPv6) (hostname string) {
	data, ok := findOption6(msg.Options, layers.DHCPv6OptClientFQDN)
	if !ok || len(data) < 1 {
		return ""
	}

	// The first byte of the FQDN option data is the flags field, which we
	// intentionally ignore.
	//
	// See RFC 4704 Section 4.1.
	return strings.TrimSuffix(string(data[1:]), ".")
}
