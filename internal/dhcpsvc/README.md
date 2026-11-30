# dhcpsvc

Package dhcpsvc implements a DHCPv4 and DHCPv6 server for one or more network interfaces.  It manages leases and provides the client lookups used by the rest of AdGuard Home.

<!-- TODO(e.burkov): Add manual testing section, including the docker / virtual machine setup, when the network device implementations will be added. -->

## Layout

- `v4.go`, `v6.go`: per-family configuration, address ranges, and interface types.
- `handler4.go`, `handler6.go`: incoming message handling and serving loops.
- `options4.go`, `options6.go`: DHCP option construction and parsing.
- `lease*.go`: lease values and the index used for lookups.
- `jsondatabase.go`: the default JSON-backed lease database.
- `networkdevice*.go`: network device and device manager interfaces and their implementations.
- `icmp.go`: ICMP-based checks for address availability.

## Locking

`DHCPServer.leasesMu` protects the lease index and every interface's leases, leased offsets, and hostname maps.  Do not call the database or the network while holding it, except at the call sites that already do so.

## Lifecycle

`New` loads the lease database, `Start` opens the network devices, and `Shutdown` closes them and waits for the serving goroutines.

## Testing

Run `go test ./internal/dhcpsvc/`.  The device manager and the database are mocked in tests, so no network access or real lease file is required.
