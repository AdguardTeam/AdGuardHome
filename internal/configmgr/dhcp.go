package configmgr

import (
	"fmt"
	"net"
	"net/netip"
	"strings"

	"github.com/AdguardTeam/golibs/errors"
	"github.com/AdguardTeam/golibs/netutil"
	"github.com/AdguardTeam/golibs/validate"
	yaml "go.yaml.in/yaml/v4"
)

// StaticLease is a static DHCPv4 lease.
type StaticLease struct {
	// HWAddr is the MAC address of the lease.
	HWAddr net.HardwareAddr

	// IP is the IPv4 address of the lease.
	IP netip.Addr

	// Hostname is the optional normalized hostname of the lease.
	Hostname string
}

// staticLeaseYAML is the YAML configuration structure of StaticLease.
type staticLeaseYAML struct {
	// HWAddr is the MAC address of the lease.
	HWAddr string `yaml:"mac"`

	// IP is the IPv4 address of the lease.
	IP netip.Addr `yaml:"ip"`

	// Hostname is the optional hostname of the lease.
	Hostname string `yaml:"hostname,omitempty"`
}

// type check
var (
	_ validate.Interface = (*StaticLease)(nil)
	_ yaml.Unmarshaler   = (*StaticLease)(nil)
	_ yaml.Marshaler     = StaticLease{}
)

// UnmarshalYAML implements the [yaml.Unmarshaler] interface for *StaticLease.
func (l *StaticLease) UnmarshalYAML(value *yaml.Node) (err error) {
	conf := &staticLeaseYAML{}

	err = value.Decode(conf)
	if err != nil {
		// Don't wrap the error since it's informative enough as is.
		return err
	}

	mac, err := parseStaticLeaseMAC(conf.HWAddr)
	if err != nil {
		return err
	}

	*l = StaticLease{
		HWAddr:   mac,
		IP:       conf.IP,
		Hostname: conf.Hostname,
	}

	return l.Validate()
}

// MarshalYAML implements the [yaml.Marshaler] interface for StaticLease.
func (l StaticLease) MarshalYAML() (v any, err error) {
	return staticLeaseYAML{
		HWAddr:   l.HWAddr.String(),
		IP:       l.IP,
		Hostname: l.Hostname,
	}, nil
}

// Validate implements the [validate.Interface] interface for *StaticLease.
// It normalizes l in place.
func (l *StaticLease) Validate() (err error) {
	var errs []error

	if macErr := netutil.ValidateMAC(l.HWAddr); macErr != nil {
		errs = append(errs, fmt.Errorf("mac: %w", macErr))
	}

	ip, ipErr := ensureIPv4(l.IP)
	if ipErr != nil {
		errs = append(errs, fmt.Errorf("ip: %w", ipErr))
	} else {
		l.IP = ip
	}

	hostname, hostErr := parseStaticLeaseHostname(l.Hostname)
	if hostErr != nil {
		errs = append(errs, hostErr)
	} else {
		l.Hostname = hostname
	}

	if len(errs) > 0 {
		return errors.Join(errs...)
	}

	return nil
}

// parseStaticLeaseMAC parses s as a MAC address.
func parseStaticLeaseMAC(s string) (mac net.HardwareAddr, err error) {
	mac, err = net.ParseMAC(s)
	if err != nil {
		return nil, fmt.Errorf("mac: %w", err)
	}

	return mac, nil
}

// parseStaticLeaseHostname normalizes and validates hostname.
func parseStaticLeaseHostname(hostname string) (norm string, err error) {
	if hostname == "" {
		return "", nil
	}

	norm, err = NormalizeDHCPHostname(hostname)
	if err != nil {
		return "", fmt.Errorf("hostname: %w", err)
	}

	err = netutil.ValidateHostname(norm)
	if err != nil {
		return "", fmt.Errorf("hostname: %w", err)
	}

	return norm, nil
}

// NormalizeDHCPHostname normalizes a DHCP hostname.  If err is not nil, norm
// is an empty string.
func NormalizeDHCPHostname(hostname string) (norm string, err error) {
	defer func() { err = errors.Annotate(err, "normalizing %q: %w", hostname) }()

	if hostname == "" {
		return "", nil
	}

	norm = strings.ToLower(hostname)
	parts := strings.FieldsFunc(norm, func(c rune) (ok bool) {
		return c != '.' && !netutil.IsValidHostOuterRune(c)
	})

	if len(parts) == 0 {
		return "", fmt.Errorf("no valid parts")
	}

	norm = strings.Join(parts, "-")
	norm = strings.TrimSuffix(norm, "-")

	return norm, nil
}

// DHCPConfig is the on-disk DHCP configuration.
type DHCPConfig struct {
	// Conf4 is the configuration of the DHCPv4 server.
	Conf4 *DHCPv4Config `yaml:"dhcpv4"`

	// Conf6 is the configuration of the DHCPv6 server.
	Conf6 *DHCPv6Config `yaml:"dhcpv6"`

	// StaticLeases is the authoritative list of static DHCPv4 leases when it is
	// non-nil, including when empty.  If nil, static leases are managed only
	// through the lease database.
	StaticLeases *[]StaticLease `yaml:"static_leases,omitempty"`

	// InterfaceName is the name of the network interface the DHCP server
	// listens on.  It must be a valid network interface name if Enabled is
	// true.
	InterfaceName string `yaml:"interface_name"`

	// LocalDomainName is the domain name used for DHCP hosts.  For example, a
	// DHCP client with the hostname "myhost" can be addressed as "myhost.lan"
	// when LocalDomainName is "lan".  It must be a valid domain name if it is
	// not empty.
	//
	// TODO(e.burkov):  Probably, remove this field.  See the TODO on
	// [dhcpd.Interface.Enabled].
	LocalDomainName string `yaml:"local_domain_name"`

	// Enabled defines if the DHCP server is enabled.
	Enabled bool `yaml:"enabled"`
}

// DHCPv4Config is the on-disk configuration of the DHCPv4 server.
type DHCPv4Config struct {
	// GatewayIP is the IPv4 address of the network gateway advertised to DHCP
	// clients.  It must be outside the RangeStart–RangeEnd range.
	GatewayIP netip.Addr `yaml:"gateway_ip"`

	// RangeStart is the first IPv4 address of the dynamic lease range.  It
	// must be within the subnet defined by GatewayIP and SubnetMask and must
	// be less than RangeEnd.
	RangeStart netip.Addr `yaml:"range_start"`

	// RangeEnd is the last IPv4 address of the dynamic lease range.  It must
	// be within the subnet defined by GatewayIP and SubnetMask and must be
	// greater than RangeStart.
	RangeEnd netip.Addr `yaml:"range_end"`

	// SubnetMask is the IPv4 subnet mask of the served network.
	SubnetMask netip.Addr `yaml:"subnet_mask"`

	// Options is the list of custom DHCPv4 options.
	//
	// Option with arbitrary hexadecimal data:
	//     DEC_CODE hex HEX_DATA
	// where DEC_CODE is a decimal DHCPv4 option code in range [1..255]
	//
	// Option with IP data (only 1 IP is supported):
	//     DEC_CODE ip IP_ADDR
	//
	// It must not be mutated after the configuration is loaded.
	Options []string `yaml:"options"`

	// ICMPTimeout is the time in milliseconds to wait for an ICMP reply during
	// IP conflict detection.  A value of 0 disables the detection.
	ICMPTimeout uint32 `yaml:"icmp_timeout_msec"`

	// LeaseDuration is the duration of lease in seconds.
	LeaseDuration uint32 `yaml:"lease_duration"`
}

// DHCPv6Config is the on-disk configuration of the DHCPv6 server.
type DHCPv6Config struct {
	// RangeStart is the first IPv6 address of the dynamic lease range.  The
	// last allowed IP address ends with the 0xff byte.
	RangeStart netip.Addr `yaml:"range_start"`

	// LeaseDuration is the duration of lease in seconds.
	LeaseDuration uint32 `yaml:"lease_duration"`

	// RASLAACOnly defines whether to send ICMPv6.RA packets without MO flags.
	RASLAACOnly bool `yaml:"ra_slaac_only"`

	// RAAllowSLAAC defines whether to send ICMPv6.RA packets with MO flags.
	RAAllowSLAAC bool `yaml:"ra_allow_slaac"`
}

// type check
var _ validate.Interface = (*DHCPConfig)(nil)

// Validate implements the [validate.Interface] interface for *DHCPConfig.
func (c *DHCPConfig) Validate() (err error) {
	if c == nil {
		return errors.ErrNoValue
	}

	var errs []error

	// TODO(a.garipov):  Consider unconditional validation.
	if c.Enabled {
		errs = c.validateServerConfigs()
	}

	if c.StaticLeases != nil {
		scope := c.scope()
		err = ValidateStaticLeases(*c.StaticLeases, scope.gatewayIP, scope.subnet)
		if err != nil {
			errs = append(errs, err)
		}
	}

	// TODO(d.kolyshev):  Add more validations.

	return errors.Join(errs...)
}

// validateServerConfigs validates the DHCP server configurations.
func (c *DHCPConfig) validateServerConfigs() (errs []error) {
	if c.Conf4 != nil && c.Conf4.RangeStart.IsValid() {
		errs = validate.Append(errs, "dhcpv4", c.Conf4)
	}

	if c.Conf6 != nil && c.Conf6.RangeStart.IsValid() {
		errs = validate.Append(errs, "dhcpv6", c.Conf6)
	}

	return errs
}

// scope returns the DHCPv4 network scope used to validate static leases.
func (c *DHCPConfig) scope() (scope dhcpv4Scope) {
	if !c.Enabled || c.Conf4 == nil {
		return scope
	}

	return c.Conf4.scope()
}

// dhcpv4Scope is the DHCPv4 network scope used to validate static leases.
type dhcpv4Scope struct {
	// gatewayIP is the gateway address of the DHCPv4 server.
	gatewayIP netip.Addr

	// subnet is the subnet of the DHCPv4 server.
	subnet netip.Prefix

	// valid indicates whether gatewayIP and subnet are valid and checks
	// should be performed.
	valid bool
}

// ValidateStaticLeases validates the static DHCPv4 leases.  If gatewayIP and
// subnet are valid, leases are also checked against the gateway and subnet.
func ValidateStaticLeases(leases []StaticLease, gatewayIP netip.Addr, subnet netip.Prefix) (err error) {
	scope := dhcpv4Scope{
		gatewayIP: gatewayIP,
		subnet:    subnet,
		valid:     gatewayIP.IsValid() && subnet.IsValid(),
	}

	seen := &staticLeaseSeen{
		macs:  make(map[string]struct{}, len(leases)),
		ips:   make(map[netip.Addr]struct{}, len(leases)),
		hosts: make(map[string]struct{}, len(leases)),
	}

	var errs []error
	for i := range leases {
		for _, err := range validateStaticLeaseAt(&leases[i], scope, seen) {
			errs = append(errs, fmt.Errorf("static_leases: at index %d: %w", i, err))
		}
	}

	return errors.Join(errs...)
}

// staticLeaseSeen tracks keys already seen during list validation.
type staticLeaseSeen struct {
	// macs contains canonical MAC addresses seen so far.
	macs map[string]struct{}

	// ips contains lease IP addresses seen so far.
	ips map[netip.Addr]struct{}

	// hosts contains normalized hostnames seen so far.
	hosts map[string]struct{}
}

// validateStaticLeaseAt validates the lease l within scope and records its keys
// in seen.
func validateStaticLeaseAt(
	l *StaticLease,
	scope dhcpv4Scope,
	seen *staticLeaseSeen,
) (errs []error) {
	err := l.Validate()
	if err != nil {
		return []error{err}
	}

	errs = append(errs, seen.check(l.HWAddr, l.IP, l.Hostname)...)
	errs = append(errs, scope.check(l.IP)...)

	return errs
}

// check checks the parsed lease values for duplicates and records them in s,
// returning any errors.
func (s *staticLeaseSeen) check(
	mac net.HardwareAddr,
	ip netip.Addr,
	hostname string,
) (errs []error) {
	errs = addStaticLeaseKey(s.macs, mac.String(), "mac", errs)
	errs = addStaticLeaseKey(s.ips, ip, "ip", errs)

	if hostname != "" {
		errs = addStaticLeaseKey(s.hosts, hostname, "hostname", errs)
	}

	return errs
}

// addStaticLeaseKey adds key to seen or appends a duplicate error to errs.
func addStaticLeaseKey[K comparable](
	seen map[K]struct{},
	key K,
	field string,
	errs []error,
) (res []error) {
	if _, ok := seen[key]; ok {
		return append(errs, fmt.Errorf("%s: %w", field, errors.ErrDuplicated))
	}

	seen[key] = struct{}{}

	return errs
}

// check checks ip against the gateway and subnet of s, returning any errors.
func (s dhcpv4Scope) check(ip netip.Addr) (errs []error) {
	if !s.valid {
		return nil
	}

	if s.gatewayIP == ip {
		errs = append(errs, fmt.Errorf("ip: can't assign the gateway ip %q", s.gatewayIP))
	} else if !s.subnet.Contains(ip) {
		errs = append(errs, fmt.Errorf("ip: subnet %s does not contain the ip %q", s.subnet, ip))
	}

	return errs
}

// scope returns the DHCPv4 network scope of c.
func (c *DHCPv4Config) scope() (scope dhcpv4Scope) {
	if c == nil {
		return scope
	}

	gatewayIP, err := ensureIPv4(c.GatewayIP)
	if err != nil {
		return scope
	}

	subnetMask, err := ensureIPv4(c.SubnetMask)
	if err != nil {
		return scope
	}

	maskLen, _ := net.IPMask(subnetMask.AsSlice()).Size()

	return dhcpv4Scope{
		gatewayIP: gatewayIP,
		subnet:    netip.PrefixFrom(gatewayIP, maskLen),
		valid:     true,
	}
}

// type check
var _ validate.Interface = (*DHCPv4Config)(nil)

// Validate implements the [validate.Interface] interface for *DHCPv4Config.
func (c *DHCPv4Config) Validate() (err error) {
	if c == nil {
		return errors.ErrNoValue
	}

	var errs []error
	gatewayIP, err := ensureIPv4(c.GatewayIP)
	if err != nil {
		errs = append(errs, fmt.Errorf("gateway_ip: %w", err))
	}

	subnetMask, err := ensureIPv4(c.SubnetMask)
	if err != nil {
		errs = append(errs, fmt.Errorf("subnet_mask: %w", err))
	}

	rangeStart, err := ensureIPv4(c.RangeStart)
	if err != nil {
		errs = append(errs, fmt.Errorf("range_start: %w", err))
	}

	rangeEnd, err := ensureIPv4(c.RangeEnd)
	if err != nil {
		errs = append(errs, fmt.Errorf("range_end: %w", err))
	}

	err = errors.Join(errs...)
	if err != nil {
		// Don't wrap the error, since it's informative enough as is.
		return err
	}

	return c.validateRange(rangeStart, rangeEnd, gatewayIP, subnetMask)
}

// validateRange checks that the range is valid for the given network.
func (c *DHCPv4Config) validateRange(
	rangeStart netip.Addr,
	rangeEnd netip.Addr,
	gatewayIP netip.Addr,
	subnetMask netip.Addr,
) (err error) {
	if rangeStart.Compare(rangeEnd) >= 0 {
		return fmt.Errorf("invalid ip range: %v-%v", c.RangeStart, c.RangeEnd)
	}

	if rangeStart.Compare(gatewayIP) <= 0 && gatewayIP.Compare(rangeEnd) <= 0 {
		return fmt.Errorf(
			"gateway_ip: gateway ip %v in the ip range: %v-%v",
			gatewayIP,
			c.RangeStart,
			c.RangeEnd,
		)
	}

	// TODO(a.garipov):  Add masking helper in netutil.
	maskLen, _ := net.IPMask(subnetMask.AsSlice()).Size()
	subnet := netip.PrefixFrom(gatewayIP, maskLen)
	if !subnet.Contains(rangeStart) {
		return fmt.Errorf(
			"range_start: range start %v is outside network %v",
			c.RangeStart,
			subnet,
		)
	}

	if !subnet.Contains(rangeEnd) {
		return fmt.Errorf(
			"range_end: range end %v is outside network %v",
			c.RangeEnd,
			subnet,
		)
	}

	return nil
}

// ensureIPv4 returns an unmapped version of ip.  An error is returned if the
// passed ip is not an IPv4.
func ensureIPv4(ip netip.Addr) (ip4 netip.Addr, err error) {
	ip4 = ip.Unmap()
	if !ip4.IsValid() || !ip4.Is4() {
		return netip.Addr{}, fmt.Errorf("%q is not an IPv4", ip)
	}

	return ip4, nil
}

// type check
var _ validate.Interface = (*DHCPv6Config)(nil)

// Validate implements the [validate.Interface] interface for *DHCPv6Config.
func (c *DHCPv6Config) Validate() (err error) {
	if c == nil {
		return errors.ErrNoValue
	}

	// TODO(f.setrakov): Validate [DHCPv6Config.RangeStart] using
	// [aghnet.IsIPv6].

	return nil
}
