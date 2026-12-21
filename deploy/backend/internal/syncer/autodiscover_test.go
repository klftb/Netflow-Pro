package syncer

import (
	"context"
	"errors"
	"testing"

	"flow-analytics-backend/internal/librenms"
	"flow-analytics-backend/internal/model"
)

type mockAutoDiscoverStore struct {
	unregistered []string
	devices      map[string]model.ExporterDevice
	interfaces   map[string]map[uint32]model.DeviceInterface
	activePorts  map[string][]uint32
}

func newMockAutoDiscoverStore() *mockAutoDiscoverStore {
	return &mockAutoDiscoverStore{
		devices:     make(map[string]model.ExporterDevice),
		interfaces:  make(map[string]map[uint32]model.DeviceInterface),
		activePorts: make(map[string][]uint32),
	}
}

func (m *mockAutoDiscoverStore) FindUnregisteredExporters(ctx context.Context, minutes int) ([]string, error) {
	return m.unregistered, nil
}

func (m *mockAutoDiscoverStore) ExporterExists(ctx context.Context, exporterIP string) (bool, error) {
	_, ok := m.devices[exporterIP]
	return ok, nil
}

func (m *mockAutoDiscoverStore) GetExporterDevices(ctx context.Context) ([]model.ExporterDevice, error) {
	out := make([]model.ExporterDevice, 0, len(m.devices))
	for _, d := range m.devices {
		out = append(out, d)
	}
	return out, nil
}

func (m *mockAutoDiscoverStore) SaveExporterDevice(ctx context.Context, dev model.ExporterDevice) error {
	m.devices[dev.ExporterIP] = dev
	return nil
}

func (m *mockAutoDiscoverStore) SaveDeviceInterface(ctx context.Context, item model.DeviceInterface) error {
	if _, ok := m.interfaces[item.ExporterIP]; !ok {
		m.interfaces[item.ExporterIP] = make(map[uint32]model.DeviceInterface)
	}
	m.interfaces[item.ExporterIP][item.IfIndex] = item
	return nil
}

func (m *mockAutoDiscoverStore) GetActiveInterfacesForExporter(ctx context.Context, exporterIP string) ([]uint32, error) {
	return m.activePorts[exporterIP], nil
}

type mockLibreFetcher struct {
	devices map[string]*librenms.LibreDevice
	ports   map[string][]librenms.LibrePort
	err     error
}

func (f *mockLibreFetcher) GetDeviceByIP(ctx context.Context, ip string) (*librenms.LibreDevice, error) {
	if f.err != nil {
		return nil, f.err
	}
	d, ok := f.devices[ip]
	if !ok {
		return nil, errors.New("not found")
	}
	return d, nil
}

func (f *mockLibreFetcher) GetDevicePorts(ctx context.Context, deviceIdOrIP string) ([]librenms.LibrePort, error) {
	if f.err != nil {
		return nil, f.err
	}
	p, ok := f.ports[deviceIdOrIP]
	if !ok {
		return nil, errors.New("ports not found for " + deviceIdOrIP)
	}
	return p, nil
}

func TestSyncDevice_DoesNotOverwriteExistingOnLibreError(t *testing.T) {
	store := newMockAutoDiscoverStore()
	store.devices["10.5.1.1"] = model.ExporterDevice{
		ExporterIP:   "10.5.1.1",
		DeviceName:   "Core-SW-01 (10.5.1.1)",
		DeviceType:   "Switch",
		SamplingRate: 1000,
	}
	store.interfaces["10.5.1.1"] = map[uint32]model.DeviceInterface{
		10: {ExporterIP: "10.5.1.1", IfIndex: 10, IfName: "Gi1/0/2", IfAlias: "core to firewall", DisplayName: "Gi1/0/2 (core to firewall)"},
	}

	libre := &mockLibreFetcher{err: errors.New("LibreNMS HTTP error 401: Unauthorized")}
	s := NewAutoDiscoverSyncer(store, libre, 0)

	count, err := s.SyncAllRegisteredDevices(context.Background())
	if err == nil || count != 0 {
		t.Fatalf("expected error & 0 synced when LibreNMS fails, got count=%d err=%v", count, err)
	}
	if store.devices["10.5.1.1"].DeviceName != "Core-SW-01 (10.5.1.1)" {
		t.Fatalf("existing device name was overwritten: %s", store.devices["10.5.1.1"].DeviceName)
	}
	if store.interfaces["10.5.1.1"][10].DisplayName != "Gi1/0/2 (core to firewall)" {
		t.Fatalf("existing interface alias was overwritten: %s", store.interfaces["10.5.1.1"][10].DisplayName)
	}
}

func TestSyncDevice_SyncsNameAndInterfaceAliasByDeviceID(t *testing.T) {
	store := newMockAutoDiscoverStore()
	store.devices["10.5.1.1"] = model.ExporterDevice{
		ExporterIP:   "10.5.1.1",
		DeviceName:   "网络设备 (10.5.1.1)",
		SamplingRate: 512,
	}

	libre := &mockLibreFetcher{
		devices: map[string]*librenms.LibreDevice{
			"10.5.1.1": {
				DeviceID: 42,
				Hostname: "core-sw-01.example.com",
				SysName:  "Core-SW-01",
				IP:       "10.5.1.1",
				Hardware: "WS-C3850",
				OS:       "iosxe",
				Location: "CQ-DC-A01",
			},
		},
		// Keyed strictly by DeviceID "42" (verifies we resolve by device_id rather than IP)
		ports: map[string][]librenms.LibrePort{
			"42": {
				{IfIndex: 10, IfName: "Gi1/0/2", IfDescr: "GigabitEthernet1/0/2", IfAlias: "core to firewall", IfSpeed: 10000000000},
				{IfIndex: 11, IfName: "", IfDescr: "TenGigabitEthernet1/0/3", IfAlias: "Uplink-ISP", IfSpeed: 10000000000},
			},
		},
	}

	s := NewAutoDiscoverSyncer(store, libre, 0)
	if err := s.SyncDevice(context.Background(), "10.5.1.1"); err != nil {
		t.Fatalf("SyncDevice failed: %v", err)
	}

	dev := store.devices["10.5.1.1"]
	if dev.DeviceName != "Core-SW-01 (10.5.1.1)" {
		t.Fatalf("unexpected device name: %s", dev.DeviceName)
	}
	if dev.SamplingRate != 512 {
		t.Fatalf("expected sampling rate 512 preserved, got %d", dev.SamplingRate)
	}
	if dev.Location != "CQ-DC-A01" {
		t.Fatalf("unexpected location: %s", dev.Location)
	}

	ifc10 := store.interfaces["10.5.1.1"][10]
	if ifc10.IfAlias != "core to firewall" || ifc10.DisplayName != "Gi1/0/2 (core to firewall)" {
		t.Fatalf("unexpected interface 10 fields: %+v", ifc10)
	}
	ifc11 := store.interfaces["10.5.1.1"][11]
	if ifc11.IfName != "TenGigabitEthernet1/0/3" || ifc11.DisplayName != "TenGigabitEthernet1/0/3 (Uplink-ISP)" {
		t.Fatalf("unexpected interface 11 fields: %+v", ifc11)
	}
}

func TestCheckAndSyncNewExporters_FallbackOnlyForNew(t *testing.T) {
	store := newMockAutoDiscoverStore()
	store.unregistered = []string{"10.9.9.9"}
	store.activePorts["10.9.9.9"] = []uint32{5}

	libre := &mockLibreFetcher{err: errors.New("not found")}
	s := NewAutoDiscoverSyncer(store, libre, 0)

	synced, err := s.CheckAndSyncNewExporters(context.Background())
	if err != nil || len(synced) != 1 {
		t.Fatalf("expected 1 fallback registration, got %v err=%v", synced, err)
	}
	if store.devices["10.9.9.9"].DeviceName != "网络设备 (10.9.9.9)" {
		t.Fatalf("expected fallback name for new unregistered exporter, got %s", store.devices["10.9.9.9"].DeviceName)
	}
}
