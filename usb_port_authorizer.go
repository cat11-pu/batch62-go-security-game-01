package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while setting port policy, admitting devices and restoring
// authorizer state.
var (
	ErrInvalidPolicy     = errors.New("invalid port policy")
	ErrPortNotFound      = errors.New("port policy not found")
	ErrInvalidDescriptor = errors.New("invalid device descriptor")
	ErrPortFull          = errors.New("port device limit reached")
	ErrTooManyInterfaces = errors.New("too many device interfaces")
	ErrDeviceNotFound    = errors.New("device not found")
	ErrDeviceRemoved     = errors.New("device already removed")
	ErrBadSnapshot       = errors.New("malformed authorizer snapshot")
)

// UsbAuthorizerConfig carries the admission bounds.
type UsbAuthorizerConfig struct {
	MaxDevicesPerPort int
	MaxInterfaces     int
}

// UsbDescriptor is one device descriptor presented at a port.
type UsbDescriptor struct {
	VendorID     string
	ProductID    string
	Serial       string
	PortID       string
	TopologyPath string
	Interfaces   []string
}

// PortPolicyView is the current policy of one port.
type PortPolicyView struct {
	PortID     string
	Allowed    []string
	Generation int
	Devices    int
}

// DeviceRecord is the admission result of one device insertion.
type DeviceRecord struct {
	DeviceID    string
	IdentityKey string
	PortID      string
	State       string
	Interfaces  []string
	Granted     []string
	Epoch       int
}

// UsbStats reports port and device counts.
type UsbStats struct {
	Ports            int
	ActiveDevices    int
	Restricted       int
	Tombstones       int
	PolicyGeneration int
}

// UsbPortAuthorizer owns port policies, device grants and tombstones.
type UsbPortAuthorizer struct {
	cfg UsbAuthorizerConfig
	mu  sync.Mutex
}

// NewUsbPortAuthorizer builds an empty authorizer with the given bounds.
func NewUsbPortAuthorizer(cfg UsbAuthorizerConfig) *UsbPortAuthorizer {
	return &UsbPortAuthorizer{cfg: cfg}
}

// Config returns the bounds the authorizer was built with.
func (a *UsbPortAuthorizer) Config() UsbAuthorizerConfig {
	return a.cfg
}

// SetPortPolicy replaces one port policy and re-adjudicates its devices.
func (a *UsbPortAuthorizer) SetPortPolicy(portID string, allowed []string) (int, error) {
	return 0, errNotImplemented
}

// PortPolicy returns one port policy.
func (a *UsbPortAuthorizer) PortPolicy(portID string) (PortPolicyView, bool) {
	return PortPolicyView{}, false
}

// InsertDevice resolves a device identity, admits it and grants interfaces.
func (a *UsbPortAuthorizer) InsertDevice(desc UsbDescriptor) (DeviceRecord, error) {
	return DeviceRecord{}, errNotImplemented
}

// Reenumerate replaces the descriptor of a present device after a reset.
func (a *UsbPortAuthorizer) Reenumerate(deviceID string, desc UsbDescriptor) (DeviceRecord, error) {
	return DeviceRecord{}, errNotImplemented
}

// RemoveDevice tombstones one device and clears its grants.
func (a *UsbPortAuthorizer) RemoveDevice(deviceID string) error {
	return errNotImplemented
}

// DeviceView returns one device record.
func (a *UsbPortAuthorizer) DeviceView(deviceID string) (DeviceRecord, bool) {
	return DeviceRecord{}, false
}

// Granted returns the granted interface classes of one active device.
func (a *UsbPortAuthorizer) Granted(deviceID string) ([]string, bool) {
	return nil, false
}

// PolicyGeneration returns the current policy generation.
func (a *UsbPortAuthorizer) PolicyGeneration() int {
	return 0
}

// Stats reports port, device, restriction and tombstone counts.
func (a *UsbPortAuthorizer) Stats() UsbStats {
	return UsbStats{}
}

// Snapshot exports port policies, device records and tombstones.
func (a *UsbPortAuthorizer) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the authorizer state from a snapshot.
func (a *UsbPortAuthorizer) Restore(data []byte) error {
	return errNotImplemented
}
