package syncer

import (
	"context"
	"fmt"
	"sort"
	"sync/atomic"
	"testing"
	"time"

	"flow-analytics-backend/internal/librenms"
	"flow-analytics-backend/internal/model"
)

type mockSlowLibreClient struct {
	delay     time.Duration
	failEvery int
	calls     int64
}

func (m *mockSlowLibreClient) GetDevicePorts(ctx context.Context, deviceIP string) ([]librenms.LibrePort, error) {
	n := int(atomic.AddInt64(&m.calls, 1))
	select {
	case <-time.After(m.delay):
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if m.failEvery > 0 && n%m.failEvery == 0 {
		return nil, fmt.Errorf("simulated timeout for %s", deviceIP)
	}
	return []librenms.LibrePort{
		{
			IfIndex:         1,
			IfName:          "eth0",
			IfInOctetsRate:  1250000, // 10 Mbps
			IfOutOctetsRate: 625000,  // 5 Mbps
		},
	}, nil
}

func TestDeviceOverviewCache_50DevicesP95AndWorkerPool(t *testing.T) {
	queryFn := func(ctx context.Context) ([]model.DeviceOverviewItem, error) {
		items := make([]model.DeviceOverviewItem, 50)
		for i := 0; i < 50; i++ {
			items[i] = model.DeviceOverviewItem{
				ExporterIP: fmt.Sprintf("10.10.0.%d", i+1),
				DeviceName: fmt.Sprintf("sw-%02d", i+1),
				Interfaces: []model.DeviceInterfaceStat{
					{IfIndex: 1, IfName: "eth0", HasFlow: true, RxBps: 100, TxBps: 100},
				},
			}
		}
		return items, nil
	}

	mockLibre := &mockSlowLibreClient{
		delay:     80 * time.Millisecond,
		failEvery: 10,
	}
	cache := NewDeviceOverviewCache(queryFn, mockLibre, 5*time.Second, 10)
	defer cache.Stop()

	// Refresh across 50 devices with 10 workers: should complete much faster than serial 50*80ms = 4000ms
	startRefresh := time.Now()
	if err := cache.RefreshOnce(context.Background()); err != nil {
		t.Fatalf("RefreshOnce failed: %v", err)
	}
	refreshDur := time.Since(startRefresh)
	if refreshDur > 1500*time.Millisecond {
		t.Fatalf("worker pool too slow: %v (expected concurrent execution)", refreshDur)
	}

	// Verify LibreNMS rates were populated for non-failed devices
	items, err := cache.Get(context.Background())
	if err != nil {
		t.Fatalf("Get failed: %v", err)
	}
	if len(items) != 50 {
		t.Fatalf("expected 50 devices, got %d", len(items))
	}
	enriched := 0
	for _, dev := range items {
		if dev.TotalRxBps == 10000000 && dev.TotalTxBps == 5000000 {
			enriched++
		}
	}
	if enriched < 40 {
		t.Fatalf("expected >=40 LibreNMS-enriched devices, got %d", enriched)
	}

	// Verify P95 response latency < 300ms over 40 Get calls (including stale-while-revalidate async trigger)
	var durations []time.Duration
	for i := 0; i < 40; i++ {
		if i == 20 {
			// Simulate stale cache while slow LibreNMS runs async
			cache.mu.Lock()
			cache.updatedAt = time.Now().Add(-10 * time.Second)
			cache.mu.Unlock()
		}
		t0 := time.Now()
		res, err := cache.Get(context.Background())
		d := time.Since(t0)
		if err != nil || len(res) != 50 {
			t.Fatalf("Get #%d error=%v len=%d", i, err, len(res))
		}
		durations = append(durations, d)
	}
	sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
	p95 := durations[int(float64(len(durations))*0.95)]
	if p95 >= 300*time.Millisecond {
		t.Fatalf("P95 response time %v exceeds 300ms SLA", p95)
	}
	t.Logf("50-device worker refresh=%v, Get P95=%v, enriched=%d/50", refreshDur, p95, enriched)
}
