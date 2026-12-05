package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch62-go-safety-sys-05"
)

func newAuthorizer(maxPerPort, maxInterfaces int) *impl.UsbPortAuthorizer {
	return impl.NewUsbPortAuthorizer(impl.UsbAuthorizerConfig{
		MaxDevicesPerPort: maxPerPort,
		MaxInterfaces:     maxInterfaces,
	})
}

func mustPolicy(t *testing.T, a *impl.UsbPortAuthorizer, portID string, allowed ...string) int {
	t.Helper()
	generation, err := a.SetPortPolicy(portID, allowed)
	if err != nil {
		t.Fatalf("SetPortPolicy(%q) failed: %v", portID, err)
	}
	return generation
}

func usbDescriptor(vendor, product, serial, portID string, interfaces ...string) impl.UsbDescriptor {
	return impl.UsbDescriptor{
		VendorID:     vendor,
		ProductID:    product,
		Serial:       serial,
		PortID:       portID,
		TopologyPath: "1.2",
		Interfaces:   append([]string(nil), interfaces...),
	}
}

func mustInsert(t *testing.T, a *impl.UsbPortAuthorizer, desc impl.UsbDescriptor) impl.DeviceRecord {
	t.Helper()
	record, err := a.InsertDevice(desc)
	if err != nil {
		t.Fatalf("InsertDevice(%q) failed: %v", desc.Serial, err)
	}
	return record
}

func TestSetPortPolicyValidatesAndBumpsGeneration(t *testing.T) {
	a := newAuthorizer(4, 4)
	if _, err := a.SetPortPolicy("", []string{"hid"}); !errors.Is(err, impl.ErrInvalidPolicy) {
		t.Fatalf("blank port error = %v, want ErrInvalidPolicy", err)
	}
	if _, err := a.SetPortPolicy("port-a", []string{"hid", " "}); !errors.Is(err, impl.ErrInvalidPolicy) {
		t.Fatalf("blank class error = %v, want ErrInvalidPolicy", err)
	}
	if a.PolicyGeneration() != 0 {
		t.Fatalf("generation after rejected policies = %d, want 0", a.PolicyGeneration())
	}
	generation := mustPolicy(t, a, "port-a", "hid", "audio")
	if generation != 1 || a.PolicyGeneration() != 1 {
		t.Fatalf("first policy generation = %d/%d, want 1", generation, a.PolicyGeneration())
	}
	view, ok := a.PortPolicy("port-a")
	if !ok || !reflect.DeepEqual(view.Allowed, []string{"hid", "audio"}) || view.Generation != 1 || view.Devices != 0 {
		t.Fatalf("policy view = %+v/%v", view, ok)
	}
	if next := mustPolicy(t, a, "port-a", "hid"); next != 2 {
		t.Fatalf("second policy generation = %d, want 2", next)
	}
}

func TestInsertRequiresKnownPort(t *testing.T) {
	a := newAuthorizer(4, 4)
	_, err := a.InsertDevice(usbDescriptor("vendor", "product", "serial-1", "port-missing", "hid"))
	if !errors.Is(err, impl.ErrPortNotFound) {
		t.Fatalf("InsertDevice error = %v, want ErrPortNotFound", err)
	}
	if stats := a.Stats(); stats.ActiveDevices != 0 || stats.Tombstones != 0 {
		t.Fatalf("stats = %+v, want no devices", stats)
	}
}

func TestInsertValidatesDescriptor(t *testing.T) {
	a := newAuthorizer(4, 4)
	mustPolicy(t, a, "port-a", "hid", "storage", "audio", "video", "network")
	invalid := []struct {
		desc impl.UsbDescriptor
		want error
	}{
		{usbDescriptor("", "product", "serial-1", "port-a", "hid"), impl.ErrInvalidDescriptor},
		{usbDescriptor("vendor", "", "serial-1", "port-a", "hid"), impl.ErrInvalidDescriptor},
		{usbDescriptor("vendor", "product", "serial-1", "port-a"), impl.ErrInvalidDescriptor},
		{usbDescriptor("vendor", "product", "serial-1", "port-a", "hid", "audio", "storage", "video", "network"), impl.ErrTooManyInterfaces},
	}
	for _, item := range invalid {
		if _, err := a.InsertDevice(item.desc); !errors.Is(err, item.want) {
			t.Fatalf("InsertDevice(%+v) error = %v, want %v", item.desc, err, item.want)
		}
	}
	if stats := a.Stats(); stats.ActiveDevices != 0 {
		t.Fatalf("stats = %+v, want no devices", stats)
	}
}

func TestInsertAuthorizesAllowedInterfaces(t *testing.T) {
	a := newAuthorizer(4, 4)
	mustPolicy(t, a, "port-a", "hid", "audio", "storage")
	record := mustInsert(t, a, usbDescriptor("vendor", "product", "serial-1", "port-a", "hid", "audio"))
	if record.State != "authorized" || !reflect.DeepEqual(record.Granted, []string{"hid", "audio"}) {
		t.Fatalf("record = %+v, want both allowed interfaces", record)
	}
	granted, ok := a.Granted(record.DeviceID)
	if !ok || !reflect.DeepEqual(granted, []string{"hid", "audio"}) {
		t.Fatalf("Granted = %v/%v, want [hid audio]", granted, ok)
	}
	view, ok := a.DeviceView(record.DeviceID)
	if !ok || !reflect.DeepEqual(view.Granted, []string{"hid", "audio"}) {
		t.Fatalf("DeviceView = %+v/%v", view, ok)
	}
	if stats := a.Stats(); stats.ActiveDevices != 1 || stats.Restricted != 0 {
		t.Fatalf("stats = %+v, want one authorized device", stats)
	}
}

func TestInsertRestrictedWhenNoInterfaceAllowed(t *testing.T) {
	a := newAuthorizer(4, 4)
	mustPolicy(t, a, "port-a", "hid")
	record := mustInsert(t, a, usbDescriptor("vendor", "product", "serial-1", "port-a", "storage"))
	if record.State != "restricted" || len(record.Granted) != 0 {
		t.Fatalf("record = %+v, want a restricted device without grants", record)
	}
	if granted, ok := a.Granted(record.DeviceID); ok || granted != nil {
		t.Fatalf("Granted = %v/%v, want no grants", granted, ok)
	}
	if stats := a.Stats(); stats.Restricted != 1 {
		t.Fatalf("stats = %+v, want one restricted device", stats)
	}
}

func TestDeviceRemovalAndTombstone(t *testing.T) {
	a := newAuthorizer(4, 4)
	mustPolicy(t, a, "port-a", "hid")
	record := mustInsert(t, a, usbDescriptor("vendor", "product", "serial-1", "port-a", "hid"))
	if err := a.RemoveDevice(record.DeviceID); err != nil {
		t.Fatalf("RemoveDevice failed: %v", err)
	}
	view, ok := a.DeviceView(record.DeviceID)
	if !ok || view.State != "removed" || len(view.Granted) != 0 {
		t.Fatalf("removed view = %+v/%v, want a tombstone without grants", view, ok)
	}
	if _, ok := a.Granted(record.DeviceID); ok {
		t.Fatal("removed device still reports grants")
	}
	if err := a.RemoveDevice(record.DeviceID); !errors.Is(err, impl.ErrDeviceRemoved) {
		t.Fatalf("second removal error = %v, want ErrDeviceRemoved", err)
	}
	if err := a.RemoveDevice("usb-999"); !errors.Is(err, impl.ErrDeviceNotFound) {
		t.Fatalf("unknown removal error = %v, want ErrDeviceNotFound", err)
	}
	stats := a.Stats()
	if stats.Tombstones != 1 || stats.ActiveDevices != 0 {
		t.Fatalf("stats = %+v, want one tombstone", stats)
	}
}

func TestSameSerialOnSecondPortSupersedesFirst(t *testing.T) {
	a := newAuthorizer(4, 4)
	mustPolicy(t, a, "port-a", "hid")
	mustPolicy(t, a, "port-b", "hid")
	first := mustInsert(t, a, usbDescriptor("vendor", "product", "serial-1", "port-a", "hid"))
	second := mustInsert(t, a, usbDescriptor("vendor", "product", "serial-1", "port-b", "hid"))
	old, ok := a.DeviceView(first.DeviceID)
	if !ok || old.State != "superseded" || len(old.Granted) != 0 {
		t.Fatalf("old record = %+v/%v, want a superseded record", old, ok)
	}
	if _, ok := a.Granted(first.DeviceID); ok {
		t.Fatal("superseded device still reports grants")
	}
	if stats := a.Stats(); stats.ActiveDevices != 1 {
		t.Fatalf("stats = %+v, want exactly one active device", stats)
	}
	if second.State != "authorized" || second.PortID != "port-b" {
		t.Fatalf("second record = %+v, want authorization on port-b", second)
	}
}

func TestPolicyTighteningRemovesGrantsImmediately(t *testing.T) {
	a := newAuthorizer(4, 4)
	mustPolicy(t, a, "port-a", "hid", "audio")
	record := mustInsert(t, a, usbDescriptor("vendor", "product", "serial-1", "port-a", "hid", "audio"))
	before := a.PolicyGeneration()
	after := mustPolicy(t, a, "port-a", "hid")
	if after != before+1 {
		t.Fatalf("generation after tightening = %d, want %d", after, before+1)
	}
	view, ok := a.DeviceView(record.DeviceID)
	if !ok || view.State != "authorized" || !reflect.DeepEqual(view.Granted, []string{"hid"}) {
		t.Fatalf("tightened view = %+v/%v, want only the hid grant", view, ok)
	}
}

func TestPolicyWideningDoesNotRegrant(t *testing.T) {
	a := newAuthorizer(4, 4)
	mustPolicy(t, a, "port-a", "hid")
	first := mustInsert(t, a, usbDescriptor("vendor", "product", "serial-1", "port-a", "hid"))
	mustPolicy(t, a, "port-a", "hid", "audio")
	view, _ := a.DeviceView(first.DeviceID)
	if !reflect.DeepEqual(view.Granted, []string{"hid"}) {
		t.Fatalf("grants after widening = %v, want only [hid]", view.Granted)
	}
	if err := a.RemoveDevice(first.DeviceID); err != nil {
		t.Fatalf("RemoveDevice failed: %v", err)
	}
	second := mustInsert(t, a, usbDescriptor("vendor", "product", "serial-1", "port-a", "hid"))
	if !reflect.DeepEqual(second.Granted, []string{"hid", "audio"}) {
		t.Fatalf("grants after reinsertion = %v, want [hid audio]", second.Granted)
	}
}

func TestTighteningToEmptyRestrictsDevice(t *testing.T) {
	a := newAuthorizer(4, 4)
	mustPolicy(t, a, "port-a", "hid")
	record := mustInsert(t, a, usbDescriptor("vendor", "product", "serial-1", "port-a", "hid"))
	mustPolicy(t, a, "port-a")
	view, ok := a.DeviceView(record.DeviceID)
	if !ok || view.State != "restricted" || len(view.Granted) != 0 {
		t.Fatalf("view after empty policy = %+v/%v, want restricted", view, ok)
	}
	if err := a.RemoveDevice(record.DeviceID); err != nil {
		t.Fatalf("RemoveDevice failed: %v", err)
	}
	again := mustInsert(t, a, usbDescriptor("vendor", "product", "serial-1", "port-a", "hid"))
	if again.State != "restricted" {
		t.Fatalf("reinserted state = %q, want restricted", again.State)
	}
}

func TestPortCapacityLimit(t *testing.T) {
	a := newAuthorizer(1, 4)
	mustPolicy(t, a, "port-a", "hid")
	mustInsert(t, a, usbDescriptor("vendor", "product", "serial-1", "port-a", "hid"))
	_, err := a.InsertDevice(usbDescriptor("vendor", "product", "serial-2", "port-a", "hid"))
	if !errors.Is(err, impl.ErrPortFull) {
		t.Fatalf("second insert error = %v, want ErrPortFull", err)
	}
	if stats := a.Stats(); stats.ActiveDevices != 1 {
		t.Fatalf("stats = %+v, want one device", stats)
	}
}

func TestInvalidPolicyKeepsGrants(t *testing.T) {
	a := newAuthorizer(4, 4)
	mustPolicy(t, a, "port-a", "hid")
	record := mustInsert(t, a, usbDescriptor("vendor", "product", "serial-1", "port-a", "hid"))
	generation := a.PolicyGeneration()
	if _, err := a.SetPortPolicy("port-a", []string{"hid", "  "}); !errors.Is(err, impl.ErrInvalidPolicy) {
		t.Fatalf("invalid policy error = %v, want ErrInvalidPolicy", err)
	}
	if a.PolicyGeneration() != generation {
		t.Fatalf("invalid policy changed generation to %d", a.PolicyGeneration())
	}
	if granted, ok := a.Granted(record.DeviceID); !ok || !reflect.DeepEqual(granted, []string{"hid"}) {
		t.Fatalf("grants after invalid policy = %v/%v, want [hid]", granted, ok)
	}
}

func TestSnapshotRestorePreservesDevices(t *testing.T) {
	a := newAuthorizer(4, 4)
	mustPolicy(t, a, "port-a", "hid", "audio")
	mustPolicy(t, a, "port-b", "storage")
	first := mustInsert(t, a, usbDescriptor("vendor", "product", "serial-1", "port-a", "hid"))
	second := mustInsert(t, a, usbDescriptor("vendor", "product", "serial-2", "port-b", "storage"))
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewUsbPortAuthorizer(a.Config())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.PolicyGeneration() != a.PolicyGeneration() {
		t.Fatalf("restored generation = %d, want %d", restored.PolicyGeneration(), a.PolicyGeneration())
	}
	for _, want := range []impl.DeviceRecord{first, second} {
		view, ok := restored.DeviceView(want.DeviceID)
		if !ok || !reflect.DeepEqual(view, want) {
			t.Fatalf("restored device = %+v/%v, want %+v", view, ok, want)
		}
		if granted, ok := restored.Granted(want.DeviceID); !ok || !reflect.DeepEqual(granted, want.Granted) {
			t.Fatalf("restored grants = %v/%v, want %v", granted, ok, want.Granted)
		}
	}
	third := mustInsert(t, restored, usbDescriptor("vendor", "product", "serial-3", "port-a", "audio"))
	if third.State != "authorized" {
		t.Fatalf("insert after restore = %+v, want authorized", third)
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	a := newAuthorizer(4, 4)
	mustPolicy(t, a, "port-a", "hid")
	record := mustInsert(t, a, usbDescriptor("vendor", "product", "serial-1", "port-a", "hid"))
	generation := a.PolicyGeneration()
	for _, payload := range [][]byte{nil, []byte("broken-snapshot")} {
		if err := a.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(%q) error = %v, want ErrBadSnapshot", payload, err)
		}
	}
	if a.PolicyGeneration() != generation {
		t.Fatalf("bad restore changed generation to %d", a.PolicyGeneration())
	}
	view, ok := a.DeviceView(record.DeviceID)
	if !ok || view.State != "authorized" {
		t.Fatalf("device after bad restore = %+v/%v, want authorized", view, ok)
	}
}

func TestConcurrentInsertAndTighten(t *testing.T) {
	a := newAuthorizer(32, 4)
	mustPolicy(t, a, "port-a", "hid", "audio")
	const workers = 12
	var wg sync.WaitGroup
	records := make(chan impl.DeviceRecord, workers)
	errs := make(chan error, workers+1)
	wg.Add(1)
	go func() {
		defer wg.Done()
		if _, err := a.SetPortPolicy("port-a", []string{"hid"}); err != nil {
			errs <- err
		}
	}()
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			record, err := a.InsertDevice(usbDescriptor("vendor", "product", fmtSerial(n), "port-a", "hid", "audio"))
			if err != nil {
				errs <- err
				return
			}
			records <- record
		}(i)
	}
	wg.Wait()
	close(records)
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent operation failed: %v", err)
	}
	count := 0
	for record := range records {
		count++
		view, ok := a.DeviceView(record.DeviceID)
		if !ok {
			t.Fatalf("device %q missing after concurrent admission", record.DeviceID)
		}
		for _, class := range view.Granted {
			if class != "hid" {
				t.Fatalf("device %q kept class %q outside the final policy", record.DeviceID, class)
			}
		}
	}
	if count != workers {
		t.Fatalf("inserted devices = %d, want %d", count, workers)
	}
	if stats := a.Stats(); stats.ActiveDevices != workers {
		t.Fatalf("stats = %+v, want %d active devices", stats, workers)
	}
}

func fmtSerial(n int) string {
	return "serial-" + string(rune('a'+n))
}
