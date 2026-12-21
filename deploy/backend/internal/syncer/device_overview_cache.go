package syncer

import (
	"context"
	"log"
	"sync"
	"time"

	"flow-analytics-backend/internal/librenms"
	"flow-analytics-backend/internal/model"
)

// LibrePortFetcher abstracts LibreNMS port rate retrieval for worker pool enrichment & testing.
type LibrePortFetcher interface {
	GetDevicePorts(ctx context.Context, deviceIdOrIP string) ([]librenms.LibrePort, error)
}

// DeviceOverviewCache maintains an asynchronously refreshed snapshot of device & interface overviews
// enriched via a bounded concurrent LibreNMS worker pool.
type DeviceOverviewCache struct {
	queryFn          func(ctx context.Context) ([]model.DeviceOverviewItem, error)
	libreClient      LibrePortFetcher
	ttl              time.Duration
	workers          int
	perDeviceTimeout time.Duration

	mu         sync.RWMutex
	cached     []model.DeviceOverviewItem
	updatedAt  time.Time
	hasData    bool
	refreshing bool
	readyCh    chan struct{}
	onceReady  sync.Once
	stopCh     chan struct{}
	stopOnce   sync.Once
}

// NewDeviceOverviewCache initializes the async concurrent device overview cache.
func NewDeviceOverviewCache(
	queryFn func(ctx context.Context) ([]model.DeviceOverviewItem, error),
	libreClient LibrePortFetcher,
	ttl time.Duration,
	workers int,
) *DeviceOverviewCache {
	if ttl <= 0 {
		ttl = 20 * time.Second
	}
	if workers <= 0 {
		workers = 8
	}
	return &DeviceOverviewCache{
		queryFn:          queryFn,
		libreClient:      libreClient,
		ttl:              ttl,
		workers:          workers,
		perDeviceTimeout: 2500 * time.Millisecond,
		readyCh:          make(chan struct{}),
		stopCh:           make(chan struct{}),
	}
}

// Start launches initial warm-up and background periodic refresh.
func (c *DeviceOverviewCache) Start() {
	go func() {
		log.Printf("[*] DeviceOverviewCache worker pool started (workers=%d, ttl=%v)", c.workers, c.ttl)
		_ = c.RefreshOnce(context.Background())

		interval := c.ttl / 2
		if interval < 5*time.Second {
			interval = 5 * time.Second
		}
		ticker := time.NewTicker(interval)
		defer ticker.Stop()

		for {
			select {
			case <-c.stopCh:
				return
			case <-ticker.C:
				_ = c.RefreshOnce(context.Background())
			}
		}
	}()
}

// Stop stops the background refresh loop cleanly.
func (c *DeviceOverviewCache) Stop() {
	c.stopOnce.Do(func() {
		close(c.stopCh)
	})
}

// Invalidate marks cache stale and triggers non-blocking background refresh.
func (c *DeviceOverviewCache) Invalidate() {
	c.mu.Lock()
	c.updatedAt = time.Time{}
	c.mu.Unlock()
	c.RefreshAsync()
}

// RefreshAsync schedules a non-blocking single-flight background refresh.
func (c *DeviceOverviewCache) RefreshAsync() {
	c.mu.Lock()
	if c.refreshing {
		c.mu.Unlock()
		return
	}
	c.refreshing = true
	c.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_ = c.RefreshOnce(ctx)
	}()
}

// Get returns cached device overviews immediately (<300ms target); triggers background refresh if stale.
func (c *DeviceOverviewCache) Get(ctx context.Context) ([]model.DeviceOverviewItem, error) {
	c.mu.RLock()
	has := c.hasData
	fresh := has && time.Since(c.updatedAt) < c.ttl
	snapshot := cloneDeviceOverview(c.cached)
	c.mu.RUnlock()

	if fresh {
		return snapshot, nil
	}
	if has {
		c.RefreshAsync()
		return snapshot, nil
	}

	// Cold cache: trigger warm-up and wait briefly before falling back to DB-only query
	c.RefreshAsync()
	waitTimer := time.NewTimer(250 * time.Millisecond)
	defer waitTimer.Stop()
	select {
	case <-c.readyCh:
		c.mu.RLock()
		snapshot = cloneDeviceOverview(c.cached)
		has = c.hasData
		c.mu.RUnlock()
		if has {
			return snapshot, nil
		}
	case <-waitTimer.C:
	case <-ctx.Done():
	}

	return c.queryFn(ctx)
}

// RefreshOnce queries base DB device overview and concurrently enriches port rates using a worker pool.
func (c *DeviceOverviewCache) RefreshOnce(ctx context.Context) error {
	c.mu.Lock()
	c.refreshing = true
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		c.refreshing = false
		c.mu.Unlock()
	}()

	dbCtx, dbCancel := context.WithTimeout(ctx, 10*time.Second)
	devices, err := c.queryFn(dbCtx)
	dbCancel()
	if err != nil {
		return err
	}

	if c.libreClient != nil && len(devices) > 0 {
		workerCount := c.workers
		if len(devices) < workerCount {
			workerCount = len(devices)
		}
		jobs := make(chan int, len(devices))
		var wg sync.WaitGroup
		for w := 0; w < workerCount; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for idx := range jobs {
					dev := &devices[idx]
					pCtx, pCancel := context.WithTimeout(ctx, c.perDeviceTimeout)
					ports, pErr := c.libreClient.GetDevicePorts(pCtx, dev.ExporterIP)
					pCancel()
					if pErr != nil || len(ports) == 0 {
						continue
					}
					applyLibrePortsToDevice(dev, ports)
				}
			}()
		}
		for i := range devices {
			jobs <- i
		}
		close(jobs)
		wg.Wait()
	}

	c.mu.Lock()
	c.cached = cloneDeviceOverview(devices)
	c.updatedAt = time.Now()
	c.hasData = true
	c.mu.Unlock()
	c.onceReady.Do(func() {
		close(c.readyCh)
	})
	return nil
}

func applyLibrePortsToDevice(dev *model.DeviceOverviewItem, ports []librenms.LibrePort) {
	portRateMap := make(map[uint32]librenms.LibrePort, len(ports))
	for _, p := range ports {
		portRateMap[p.IfIndex] = p
	}
	var libreRxTotal, libreTxTotal float64
	var hasLibreTraffic bool
	for j := range dev.Interfaces {
		ifc := &dev.Interfaces[j]
		if lp, ok := portRateMap[ifc.IfIndex]; ok {
			if ifc.IfDescr == "" && lp.IfDescr != "" {
				ifc.IfDescr = lp.IfDescr
			}
			if ifc.IfAlias == "" && lp.IfAlias != "" {
				ifc.IfAlias = lp.IfAlias
			}
			ifc.LibreInBps = lp.IfInOctetsRate * 8.0
			ifc.LibreOutBps = lp.IfOutOctetsRate * 8.0
			if ifc.LibreInBps > 0 || ifc.LibreOutBps > 0 {
				hasLibreTraffic = true
				ifc.RxBps = ifc.LibreInBps
				ifc.TxBps = ifc.LibreOutBps
				libreRxTotal += ifc.LibreInBps
				libreTxTotal += ifc.LibreOutBps
			}
		}
	}
	if hasLibreTraffic {
		dev.TotalRxBps = libreRxTotal
		dev.TotalTxBps = libreTxTotal
	}
}

func cloneDeviceOverview(src []model.DeviceOverviewItem) []model.DeviceOverviewItem {
	if len(src) == 0 {
		return nil
	}
	out := make([]model.DeviceOverviewItem, len(src))
	for i := range src {
		out[i] = src[i]
		if len(src[i].Interfaces) > 0 {
			out[i].Interfaces = make([]model.DeviceInterfaceStat, len(src[i].Interfaces))
			copy(out[i].Interfaces, src[i].Interfaces)
		}
	}
	return out
}
