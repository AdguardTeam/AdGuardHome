package dhcpsvc

import (
	"fmt"
	"log/slog"
	"maps"
	"slices"

	"github.com/AdguardTeam/golibs/errors"
	"github.com/AdguardTeam/golibs/netutil"
	"github.com/AdguardTeam/golibs/validate"
)

// Config is the configuration for the DHCP service.
type Config struct {
	// AddressChecker is used to check the availability of IP addresses.  It
	// must not be nil.
	AddressChecker AddressChecker

	// Database is the storage for DHCP leases.  It must not be nil.
	Database Database

	// Interfaces stores configurations of DHCP server specific for the network
	// interface identified by its name.  It must not be empty and must only
	// contain valid interface names and configurations.
	Interfaces map[string]*InterfaceConfig

	// NetworkDeviceManager is the manager of network devices.  It must not be
	// nil.
	//
	// TODO(e.burkov):  Implement and set.
	NetworkDeviceManager NetworkDeviceManager

	// Logger will be used to log the DHCP events.  It must not be nil.
	Logger *slog.Logger

	// LocalDomainName is the top-level domain name to use for resolving DHCP
	// clients' hostnames.  It must be a valid domain name.
	LocalDomainName string

	// Enabled is the state of the service, whether it is enabled or not.
	Enabled bool
}

// type check
var _ validate.Interface = (*Config)(nil)

// errAllInterfacesDisabled is returned when no interfaces are enabled within
// the configuration of an enabled DHCP service.
const errAllInterfacesDisabled errors.Error = "no enabled interfaces"

// Validate implements the [validate.Interface] for *Config.
func (conf *Config) Validate() (err error) {
	switch {
	case conf == nil:
		return errors.ErrNoValue
	case !conf.Enabled:
		return nil
	}

	errs := []error{
		validate.NotNilInterface("conf.Database", conf.Database),
		validate.NotNilInterface("conf.AddressChecker", conf.AddressChecker),
		validate.NotNil("conf.Logger", conf.Logger),
		validate.NotNilInterface("conf.NetworkDeviceManager", conf.NetworkDeviceManager),
	}

	err = netutil.ValidateDomainName(conf.LocalDomainName)
	if err != nil {
		errs = append(errs, fmt.Errorf("conf.LocalDomainName: %w", err))
	}

	errs = conf.validateInterfaces(errs)

	return errors.Join(errs...)
}

// validateInterfaces appends the validation errors for the interface
// configurations within conf.
func (conf *Config) validateInterfaces(orig []error) (errs []error) {
	errs = orig

	if len(conf.Interfaces) == 0 {
		err := fmt.Errorf("conf.Interfaces: %w", errors.ErrEmptyValue)
		errs = append(errs, err)

		return errs
	}

	var enabledNames4, enabledNames6 []string

	for _, name := range slices.Sorted(maps.Keys(conf.Interfaces)) {
		ifaceConf := conf.Interfaces[name]

		if err := validateNamedInterface(name, ifaceConf); err != nil {
			errs = append(errs, fmt.Errorf("conf.Interfaces: %q: %w", name, err))

			continue
		}

		if ifaceConf.isIPv4Enabled() {
			enabledNames4 = append(enabledNames4, name)
		}

		if ifaceConf.isIPv6Enabled() {
			enabledNames6 = append(enabledNames6, name)
		}
	}

	if len(enabledNames4) == 0 && len(enabledNames6) == 0 {
		errs = append(errs, fmt.Errorf("conf.Interfaces: %w", errAllInterfacesDisabled))

		return errs
	}

	return conf.validateOverlaps(errs, enabledNames4, enabledNames6)
}

// validateNamedInterface checks the validity of a single interface
// configuration along with its name.
func validateNamedInterface(name string, ifaceConf *InterfaceConfig) (err error) {
	// TODO(e.burkov):  Consider improving interface name validation.
	if name == "" {
		return errors.ErrEmptyValue
	}

	err = ifaceConf.Validate()
	if err != nil {
		// Don't wrap the error, because it's wrapped by the caller.
		return err
	}

	return nil
}

// InterfaceConfig is the configuration of a single DHCP interface.
type InterfaceConfig struct {
	// IPv4 is the configuration of DHCP protocol for IPv4 address family.
	IPv4 *IPv4Config

	// IPv6 is the configuration of DHCP protocol for IPv6 address family.
	IPv6 *IPv6Config
}

// type check
var _ validate.Interface = (*InterfaceConfig)(nil)

// Validate implements the [validate.Interface] interface for *InterfaceConfig.
func (ic *InterfaceConfig) Validate() (err error) {
	if ic == nil {
		return errors.ErrNoValue
	}

	var errs []error
	if ic.IPv4 != nil {
		errs = append(errs, errors.Annotate(ic.IPv4.Validate(), "ipv4: %w"))
	}

	if ic.IPv6 != nil {
		errs = append(errs, errors.Annotate(ic.IPv6.Validate(), "ipv6: %w"))
	}

	return errors.Join(errs...)
}

// validateOverlaps returns errors for overlapping address ranges of the
// configured interfaces.  names4 and names6 must only contain names of valid
// and enabled interfaces.
func (conf *Config) validateOverlaps(orig []error, names4, names6 []string) (errs []error) {
	errs = orig

	for i, nameA := range names4 {
		for _, nameB := range names4[i+1:] {
			errs = conf.validateOverlap4(errs, nameA, nameB)
		}
	}

	for i, nameA := range names6 {
		for _, nameB := range names6[i+1:] {
			errs = conf.validateOverlap6(errs, nameA, nameB)
		}
	}

	return errs
}

// validateOverlap4 checks if the IPv4 ranges of two interfaces overlap and
// appends an error if they do.  nameA and nameB must be names of valid and
// enabled interfaces.
func (conf *Config) validateOverlap4(orig []error, nameA, nameB string) (errs []error) {
	errs = orig

	ifaceA, ifaceB := conf.Interfaces[nameA], conf.Interfaces[nameB]

	if overlaps4(ifaceA.IPv4, ifaceB.IPv4) {
		err := fmt.Errorf("conf.Interfaces: %q: ipv4 range overlaps with %q", nameB, nameA)
		errs = append(errs, err)
	}

	return errs
}

// validateOverlap6 checks if the IPv6 ranges of two interfaces overlap and
// appends an error if they do.  nameA and nameB must be names of valid and
// enabled interfaces.
func (conf *Config) validateOverlap6(orig []error, nameA, nameB string) (errs []error) {
	errs = orig

	ifaceA, ifaceB := conf.Interfaces[nameA], conf.Interfaces[nameB]

	if overlaps6(ifaceA.IPv6, ifaceB.IPv6) {
		err := fmt.Errorf("conf.Interfaces: %q: ipv6 range overlaps with %q", nameB, nameA)
		errs = append(errs, err)
	}

	return errs
}

// isIPv4Enabled returns true if the IPv4 configuration of ic is enabled.
func (ic *InterfaceConfig) isIPv4Enabled() (ok bool) {
	return ic != nil && ic.IPv4 != nil && ic.IPv4.Enabled
}

// isIPv6Enabled returns true if the IPv6 configuration of ic is enabled.
func (ic *InterfaceConfig) isIPv6Enabled() (ok bool) {
	return ic != nil && ic.IPv6 != nil && ic.IPv6.Enabled
}

// overlaps4 returns true if the IPv4 ranges of the two interfaces overlap.  a
// and b must be valid IPv4 configurations.
func overlaps4(a, b *IPv4Config) (ok bool) {
	switch {
	case
		!a.RangeStart.Is4(),
		!a.RangeEnd.Is4(),
		!b.RangeStart.Is4(),
		!b.RangeEnd.Is4():
		return false
	default:
		return a.RangeStart.Compare(b.RangeEnd) <= 0 && b.RangeStart.Compare(a.RangeEnd) <= 0
	}
}

// overlaps6 returns true if the IPv6 ranges of the two interfaces overlap.  a
// and b must be valid IPv6 configurations.
func overlaps6(a, b *IPv6Config) (ok bool) {
	switch {
	case
		!a.RangeStart.Is6(),
		!a.RangeEnd.Is6(),
		!b.RangeStart.Is6(),
		!b.RangeEnd.Is6():
		return false
	default:
		return a.RangeStart.Compare(b.RangeEnd) <= 0 && b.RangeStart.Compare(a.RangeEnd) <= 0
	}
}

// validateOption validates the code and data length of a DHCP option from
// configuration.  data is the option's data field.  validLen is the expected
// length of the data.
//
// TODO(e.burkov):  Consider allowing custom codes beyond the range.
func validateOption(code uint16, data []byte, validLen int) (err error) {
	return errors.Join(
		validate.InRange("code", code, 1, 254),
		validate.Equal("length", validLen, len(data)),
	)
}
