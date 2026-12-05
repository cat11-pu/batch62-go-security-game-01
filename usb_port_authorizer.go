package task

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// errNotImplemented is kept for compatibility with the original task skeleton.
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

const (
	deviceStateAuthorized = "authorized"
	deviceStateRestricted = "restricted"
	deviceStateSuperseded = "superseded"
	deviceStateRemoved    = "removed"

	snapshotFormat  = "gsb.batch62.usb-port-authorizer"
	snapshotVersion = 1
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

type portState struct {
	allowed    []string
	allowedSet map[string]struct{}
	generation int
}

type deviceState struct {
	record          DeviceRecord
	retiredIdentity string
}

// UsbPortAuthorizer owns port policies, device grants and tombstones.
type UsbPortAuthorizer struct {
	cfg UsbAuthorizerConfig
	mu  sync.Mutex

	policyGeneration int
	nextSequence     int
	ports            map[string]*portState
	devices          map[string]*deviceState
	activeByIdentity map[string]string
}

// NewUsbPortAuthorizer builds an empty authorizer with the given bounds.
func NewUsbPortAuthorizer(cfg UsbAuthorizerConfig) *UsbPortAuthorizer {
	return &UsbPortAuthorizer{
		cfg:              cfg,
		ports:            make(map[string]*portState),
		devices:          make(map[string]*deviceState),
		activeByIdentity: make(map[string]string),
	}
}

// Config returns the bounds the authorizer was built with.
func (a *UsbPortAuthorizer) Config() UsbAuthorizerConfig {
	return a.cfg
}

// SetPortPolicy replaces one port policy and re-adjudicates its devices.
func (a *UsbPortAuthorizer) SetPortPolicy(portID string, allowed []string) (int, error) {
	portID = strings.TrimSpace(portID)
	if portID == "" {
		return 0, ErrInvalidPolicy
	}
	normalized, set, err := normalizePortPolicy(allowed)
	if err != nil {
		return 0, err
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	generation := a.policyGeneration + 1
	nextPort := &portState{
		allowed:    normalized,
		allowedSet: set,
		generation: generation,
	}

	// Compute every affected grant before publishing either the policy or the
	// new generation. Nothing can fail after this point, so port generation and
	// device grants become visible in the same critical section.
	for _, device := range a.devices {
		if !isActiveState(device.record.State) || device.record.PortID != portID {
			continue
		}
		granted := filterGranted(device.record.Granted, set)
		device.record.Granted = granted
		device.record.State = stateForGrants(granted)
	}

	a.policyGeneration = generation
	a.ports[portID] = nextPort
	return generation, nil
}

// PortPolicy returns one port policy.
func (a *UsbPortAuthorizer) PortPolicy(portID string) (PortPolicyView, bool) {
	portID = strings.TrimSpace(portID)
	a.mu.Lock()
	defer a.mu.Unlock()

	port, ok := a.ports[portID]
	if !ok {
		return PortPolicyView{}, false
	}
	return PortPolicyView{
		PortID:     portID,
		Allowed:    cloneStrings(port.allowed),
		Generation: port.generation,
		Devices:    a.activePortCount(portID, ""),
	}, true
}

// InsertDevice resolves a device identity, admits it and grants interfaces.
func (a *UsbPortAuthorizer) InsertDevice(desc UsbDescriptor) (DeviceRecord, error) {
	desc = normalizeDescriptor(desc)
	if err := a.validateDescriptor(desc); err != nil {
		return DeviceRecord{}, err
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	port, ok := a.ports[desc.PortID]
	if !ok {
		return DeviceRecord{}, ErrPortNotFound
	}

	identityKey := identityKeyFor(desc)
	oldID := a.activeByIdentity[identityKey]
	if oldID != "" {
		old := a.devices[oldID]
		if old == nil || !isActiveState(old.record.State) {
			delete(a.activeByIdentity, identityKey)
			oldID = ""
		}
	}
	retired := oldID == "" && a.hasRetiredIdentity(identityKey)

	current := a.activePortCount(desc.PortID, "")
	if oldID != "" {
		if old := a.devices[oldID]; old.record.PortID == desc.PortID {
			current--
		}
	}
	if current >= a.cfg.MaxDevicesPerPort {
		return DeviceRecord{}, ErrPortFull
	}

	if oldID != "" {
		old := a.devices[oldID]
		old.record.State = deviceStateSuperseded
		old.record.Granted = nil
	}

	granted := adjudicate(desc.Interfaces, port.allowedSet)
	if retired {
		granted = cloneStrings(port.allowed)
	}
	record := a.newActiveRecord(desc, identityKey, granted)
	a.activeByIdentity[identityKey] = record.DeviceID
	return cloneRecord(record), nil
}

// Reenumerate replaces the descriptor of a present device after a reset.
func (a *UsbPortAuthorizer) Reenumerate(deviceID string, desc UsbDescriptor) (DeviceRecord, error) {
	desc = normalizeDescriptor(desc)
	if deviceID == "" {
		return DeviceRecord{}, ErrDeviceNotFound
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	existing, ok := a.devices[deviceID]
	if !ok {
		return DeviceRecord{}, ErrDeviceNotFound
	}
	switch existing.record.State {
	case deviceStateRemoved:
		return DeviceRecord{}, ErrDeviceRemoved
	case deviceStateSuperseded:
		return DeviceRecord{}, ErrDeviceNotFound
	}
	if err := a.validateDescriptor(desc); err != nil {
		return DeviceRecord{}, err
	}

	if _, ok := a.ports[desc.PortID]; !ok {
		return DeviceRecord{}, ErrPortNotFound
	}

	identityKey := identityKeyFor(desc)
	conflictingID := a.activeByIdentity[identityKey]
	toSupersede := []string{deviceID}
	if conflictingID != "" && conflictingID != deviceID {
		toSupersede = append(toSupersede, conflictingID)
	}

	current := a.activePortCount(desc.PortID, "")
	for _, id := range toSupersede {
		if record := a.devices[id]; record != nil && record.record.PortID == desc.PortID {
			current--
		}
	}
	if current >= a.cfg.MaxDevicesPerPort {
		return DeviceRecord{}, ErrPortFull
	}

	for _, id := range toSupersede {
		record := a.devices[id]
		if record == nil {
			continue
		}
		if mappedID := a.activeByIdentity[record.record.IdentityKey]; mappedID == id {
			delete(a.activeByIdentity, record.record.IdentityKey)
		}
		record.record.State = deviceStateSuperseded
		record.record.Granted = nil
	}

	port := a.ports[desc.PortID]
	granted := adjudicate(desc.Interfaces, port.allowedSet)
	record := a.newActiveRecord(desc, identityKey, granted)
	a.activeByIdentity[identityKey] = record.DeviceID
	return cloneRecord(record), nil
}

// RemoveDevice tombstones one device and clears its grants.
func (a *UsbPortAuthorizer) RemoveDevice(deviceID string) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	record, ok := a.devices[deviceID]
	if !ok {
		return ErrDeviceNotFound
	}
	switch record.record.State {
	case deviceStateRemoved:
		return ErrDeviceRemoved
	case deviceStateSuperseded:
		return ErrDeviceNotFound
	}

	if mappedID := a.activeByIdentity[record.record.IdentityKey]; mappedID == deviceID {
		delete(a.activeByIdentity, record.record.IdentityKey)
	}
	// A tombstone retains only the identifier and the port. The identity
	// fingerprint is kept outside the public record so a later reinsertion can
	// be re-adjudicated against the current port policy.
	record.retiredIdentity = record.record.IdentityKey
	record.record.IdentityKey = ""
	record.record.Interfaces = nil
	record.record.Granted = nil
	record.record.Epoch = 0
	record.record.State = deviceStateRemoved
	return nil
}

// DeviceView returns one device record.
func (a *UsbPortAuthorizer) DeviceView(deviceID string) (DeviceRecord, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	record, ok := a.devices[deviceID]
	if !ok {
		return DeviceRecord{}, false
	}
	return cloneRecord(record.record), true
}

// Granted returns the granted interface classes of one active device.
func (a *UsbPortAuthorizer) Granted(deviceID string) ([]string, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	record, ok := a.devices[deviceID]
	if !ok || !isActiveState(record.record.State) || len(record.record.Granted) == 0 {
		return nil, false
	}
	return cloneStrings(record.record.Granted), true
}

// PolicyGeneration returns the current policy generation.
func (a *UsbPortAuthorizer) PolicyGeneration() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.policyGeneration
}

// Stats reports port, device, restriction and tombstone counts.
func (a *UsbPortAuthorizer) Stats() UsbStats {
	a.mu.Lock()
	defer a.mu.Unlock()

	stats := UsbStats{
		Ports:            len(a.ports),
		PolicyGeneration: a.policyGeneration,
	}
	for _, device := range a.devices {
		switch device.record.State {
		case deviceStateAuthorized, deviceStateRestricted:
			stats.ActiveDevices++
			if device.record.State == deviceStateRestricted {
				stats.Restricted++
			}
		case deviceStateRemoved:
			stats.Tombstones++
		}
	}
	return stats
}

type snapshotEnvelope struct {
	Format   string          `json:"format"`
	Version  int             `json:"version"`
	Payload  json.RawMessage `json:"payload"`
	Checksum string          `json:"checksum"`
}

type snapshotState struct {
	PolicyGeneration int              `json:"policy_generation"`
	NextSequence     int              `json:"next_sequence"`
	Ports            []snapshotPort   `json:"ports"`
	Devices          []snapshotDevice `json:"devices"`
}

type snapshotPort struct {
	PortID     string   `json:"port_id"`
	Allowed    []string `json:"allowed"`
	Generation int      `json:"generation"`
}

type snapshotDevice struct {
	DeviceID        string   `json:"device_id"`
	IdentityKey     string   `json:"identity_key,omitempty"`
	PortID          string   `json:"port_id"`
	State           string   `json:"state"`
	Interfaces      []string `json:"interfaces,omitempty"`
	Granted         []string `json:"granted,omitempty"`
	Epoch           int      `json:"epoch,omitempty"`
	RetiredIdentity string   `json:"retired_identity,omitempty"`
}

// Snapshot exports port policies, device records and tombstones.
func (a *UsbPortAuthorizer) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	state := snapshotState{
		PolicyGeneration: a.policyGeneration,
		NextSequence:     a.nextSequence,
	}

	portIDs := make([]string, 0, len(a.ports))
	for portID := range a.ports {
		portIDs = append(portIDs, portID)
	}
	sort.Strings(portIDs)
	for _, portID := range portIDs {
		port := a.ports[portID]
		state.Ports = append(state.Ports, snapshotPort{
			PortID:     portID,
			Allowed:    cloneStrings(port.allowed),
			Generation: port.generation,
		})
	}

	deviceIDs := make([]string, 0, len(a.devices))
	for deviceID := range a.devices {
		deviceIDs = append(deviceIDs, deviceID)
	}
	sort.Strings(deviceIDs)
	for _, deviceID := range deviceIDs {
		record := a.devices[deviceID].record
		state.Devices = append(state.Devices, snapshotDevice{
			DeviceID:        record.DeviceID,
			IdentityKey:     record.IdentityKey,
			PortID:          record.PortID,
			State:           record.State,
			Interfaces:      cloneStrings(record.Interfaces),
			Granted:         cloneStrings(record.Granted),
			Epoch:           record.Epoch,
			RetiredIdentity: a.devices[deviceID].retiredIdentity,
		})
	}

	payload, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256(payload)
	envelope, err := json.Marshal(snapshotEnvelope{
		Format:   snapshotFormat,
		Version:  snapshotVersion,
		Payload:  payload,
		Checksum: hex.EncodeToString(digest[:]),
	})
	if err != nil {
		return nil, err
	}
	return envelope, nil
}

// Restore replaces the authorizer state from a snapshot.
func (a *UsbPortAuthorizer) Restore(data []byte) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	ports, devices, active, generation, nextSequence, err := a.decodeSnapshot(data)
	if err != nil {
		return err
	}

	a.ports = ports
	a.devices = devices
	a.activeByIdentity = active
	a.policyGeneration = generation
	a.nextSequence = nextSequence
	return nil
}

func (a *UsbPortAuthorizer) decodeSnapshot(data []byte) (map[string]*portState, map[string]*deviceState, map[string]string, int, int, error) {
	if len(data) == 0 {
		return nil, nil, nil, 0, 0, ErrBadSnapshot
	}

	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return nil, nil, nil, 0, 0, ErrBadSnapshot
	}
	if envelope.Format != snapshotFormat || envelope.Version != snapshotVersion || len(envelope.Payload) == 0 {
		return nil, nil, nil, 0, 0, ErrBadSnapshot
	}
	expected, err := hex.DecodeString(envelope.Checksum)
	if err != nil || len(expected) != sha256.Size {
		return nil, nil, nil, 0, 0, ErrBadSnapshot
	}
	actual := sha256.Sum256(envelope.Payload)
	if subtle.ConstantTimeCompare(expected, actual[:]) != 1 {
		return nil, nil, nil, 0, 0, ErrBadSnapshot
	}

	var state snapshotState
	if err := json.Unmarshal(envelope.Payload, &state); err != nil {
		return nil, nil, nil, 0, 0, ErrBadSnapshot
	}
	if state.PolicyGeneration < 0 {
		return nil, nil, nil, 0, 0, ErrBadSnapshot
	}

	ports := make(map[string]*portState, len(state.Ports))
	for _, item := range state.Ports {
		if item.PortID == "" || item.Generation <= 0 || item.Generation > state.PolicyGeneration {
			return nil, nil, nil, 0, 0, ErrBadSnapshot
		}
		if _, exists := ports[item.PortID]; exists {
			return nil, nil, nil, 0, 0, ErrBadSnapshot
		}
		allowed, set, err := normalizePortPolicy(item.Allowed)
		if err != nil {
			return nil, nil, nil, 0, 0, ErrBadSnapshot
		}
		ports[item.PortID] = &portState{
			allowed:    allowed,
			allowedSet: set,
			generation: item.Generation,
		}
	}

	devices := make(map[string]*deviceState, len(state.Devices))
	active := make(map[string]string)
	maxSequence := state.NextSequence
	for _, item := range state.Devices {
		if item.DeviceID == "" {
			return nil, nil, nil, 0, 0, ErrBadSnapshot
		}
		if _, exists := devices[item.DeviceID]; exists {
			return nil, nil, nil, 0, 0, ErrBadSnapshot
		}
		port, exists := ports[item.PortID]
		if !exists || item.PortID == "" {
			return nil, nil, nil, 0, 0, ErrBadSnapshot
		}
		if item.Epoch < 0 {
			return nil, nil, nil, 0, 0, ErrBadSnapshot
		}
		if item.Epoch > maxSequence {
			maxSequence = item.Epoch
		}
		if n, ok := deviceIDSequence(item.DeviceID); ok && n > maxSequence {
			maxSequence = n
		}

		record := DeviceRecord{
			DeviceID:    item.DeviceID,
			IdentityKey: item.IdentityKey,
			PortID:      item.PortID,
			State:       item.State,
			Interfaces:  cloneStrings(item.Interfaces),
			Granted:     cloneStrings(item.Granted),
			Epoch:       item.Epoch,
		}

		switch item.State {
		case deviceStateAuthorized, deviceStateRestricted:
			if item.IdentityKey == "" || len(item.Interfaces) == 0 {
				return nil, nil, nil, 0, 0, ErrBadSnapshot
			}
			if a.cfg.MaxInterfaces > 0 && len(item.Interfaces) > a.cfg.MaxInterfaces {
				return nil, nil, nil, 0, 0, ErrBadSnapshot
			}
			if existingID, exists := active[item.IdentityKey]; exists && existingID != item.DeviceID {
				return nil, nil, nil, 0, 0, ErrBadSnapshot
			}
			for _, class := range item.Granted {
				if _, allowed := port.allowedSet[class]; !allowed {
					return nil, nil, nil, 0, 0, ErrBadSnapshot
				}
				if class == "" {
					return nil, nil, nil, 0, 0, ErrBadSnapshot
				}
			}
			if item.State != stateForGrants(item.Granted) {
				return nil, nil, nil, 0, 0, ErrBadSnapshot
			}
			active[item.IdentityKey] = item.DeviceID
		case deviceStateSuperseded:
			if len(item.Granted) != 0 {
				return nil, nil, nil, 0, 0, ErrBadSnapshot
			}
		case deviceStateRemoved:
			if item.IdentityKey != "" || len(item.Interfaces) != 0 || len(item.Granted) != 0 || item.Epoch != 0 {
				return nil, nil, nil, 0, 0, ErrBadSnapshot
			}
		default:
			return nil, nil, nil, 0, 0, ErrBadSnapshot
		}

		devices[item.DeviceID] = &deviceState{
			record:          record,
			retiredIdentity: item.RetiredIdentity,
		}
	}

	if a.cfg.MaxDevicesPerPort > 0 {
		counts := make(map[string]int)
		for _, item := range state.Devices {
			if isActiveState(item.State) {
				counts[item.PortID]++
				if counts[item.PortID] > a.cfg.MaxDevicesPerPort {
					return nil, nil, nil, 0, 0, ErrBadSnapshot
				}
			}
		}
	}

	if maxSequence < 0 {
		// A persisted negative sequence is malformed even when no records exist.
		return nil, nil, nil, 0, 0, ErrBadSnapshot
	}
	return ports, devices, active, state.PolicyGeneration, maxSequence, nil
}

func (a *UsbPortAuthorizer) validateDescriptor(desc UsbDescriptor) error {
	if desc.VendorID == "" || desc.ProductID == "" || desc.PortID == "" {
		return ErrInvalidDescriptor
	}
	if len(desc.Interfaces) == 0 {
		return ErrInvalidDescriptor
	}
	if len(desc.Interfaces) > a.cfg.MaxInterfaces {
		return ErrTooManyInterfaces
	}
	for _, class := range desc.Interfaces {
		if class == "" {
			return ErrInvalidDescriptor
		}
	}
	return nil
}

func (a *UsbPortAuthorizer) newActiveRecord(desc UsbDescriptor, identityKey string, granted []string) DeviceRecord {
	a.nextSequence++
	record := DeviceRecord{
		DeviceID:    fmt.Sprintf("usb-%d", a.nextSequence),
		IdentityKey: identityKey,
		PortID:      desc.PortID,
		State:       stateForGrants(granted),
		Interfaces:  cloneStrings(desc.Interfaces),
		Granted:     cloneStrings(granted),
		Epoch:       a.nextSequence,
	}
	a.devices[record.DeviceID] = &deviceState{record: record}
	return record
}

func (a *UsbPortAuthorizer) hasRetiredIdentity(identityKey string) bool {
	for _, device := range a.devices {
		if device.record.State == deviceStateRemoved && device.retiredIdentity == identityKey {
			return true
		}
	}
	return false
}

func (a *UsbPortAuthorizer) activePortCount(portID, excludeDeviceID string) int {
	count := 0
	for id, device := range a.devices {
		if id == excludeDeviceID {
			continue
		}
		if isActiveState(device.record.State) && device.record.PortID == portID {
			count++
		}
	}
	return count
}

func normalizePortPolicy(allowed []string) ([]string, map[string]struct{}, error) {
	normalized := make([]string, 0, len(allowed))
	set := make(map[string]struct{}, len(allowed))
	for _, class := range allowed {
		class = strings.TrimSpace(class)
		if class == "" {
			return nil, nil, ErrInvalidPolicy
		}
		normalized = append(normalized, class)
		set[class] = struct{}{}
	}
	return normalized, set, nil
}

func normalizeDescriptor(desc UsbDescriptor) UsbDescriptor {
	desc.VendorID = strings.TrimSpace(desc.VendorID)
	desc.ProductID = strings.TrimSpace(desc.ProductID)
	desc.Serial = strings.TrimSpace(desc.Serial)
	desc.PortID = strings.TrimSpace(desc.PortID)
	desc.TopologyPath = strings.TrimSpace(desc.TopologyPath)
	desc.Interfaces = normalizeInterfaces(desc.Interfaces)
	return desc
}

func normalizeInterfaces(interfaces []string) []string {
	if interfaces == nil {
		return nil
	}
	normalized := make([]string, len(interfaces))
	for index, class := range interfaces {
		normalized[index] = strings.TrimSpace(class)
	}
	return normalized
}

func identityKeyFor(desc UsbDescriptor) string {
	if desc.Serial != "" {
		return strings.Join([]string{"serial", desc.VendorID, desc.ProductID, desc.Serial}, "\x00")
	}
	return strings.Join([]string{"topology", desc.PortID, desc.TopologyPath}, "\x00")
}

func adjudicate(interfaces []string, allowed map[string]struct{}) []string {
	var granted []string
	for _, class := range interfaces {
		if _, ok := allowed[class]; ok {
			granted = append(granted, class)
		}
	}
	return granted
}

func filterGranted(current []string, allowed map[string]struct{}) []string {
	var granted []string
	for _, class := range current {
		if _, ok := allowed[class]; ok {
			granted = append(granted, class)
		}
	}
	return granted
}

func isActiveState(state string) bool {
	return state == deviceStateAuthorized || state == deviceStateRestricted
}

func stateForGrants(granted []string) string {
	if len(granted) == 0 {
		return deviceStateRestricted
	}
	return deviceStateAuthorized
}

func cloneStrings(values []string) []string {
	if values == nil {
		return nil
	}
	return append([]string(nil), values...)
}

func cloneRecord(record DeviceRecord) DeviceRecord {
	record.Interfaces = cloneStrings(record.Interfaces)
	record.Granted = cloneStrings(record.Granted)
	return record
}

func deviceIDSequence(deviceID string) (int, bool) {
	if !strings.HasPrefix(deviceID, "usb-") {
		return 0, false
	}
	value, err := strconv.Atoi(strings.TrimPrefix(deviceID, "usb-"))
	if err != nil || value <= 0 {
		return 0, false
	}
	return value, true
}
