package syncer

import (
	"context"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"flow-analytics-backend/internal/model"
	"flow-analytics-backend/internal/netbox"
	"flow-analytics-backend/internal/repository"
)

const (
	cfgNetboxIPCursor     = "netbox_last_ip_cursor"
	cfgNetboxPrefixCursor = "netbox_last_prefix_cursor"
	cfgNetboxLastFullSync = "netbox_last_full_sync"
	cfgNetboxLastSyncURL  = "netbox_last_sync_url"
	cfgNetboxLastSummary  = "netbox_last_sync_summary"
	cfgNetboxLastTime     = "netbox_last_sync_time"

	netboxDeltaInterval   = 15 * time.Minute
	netboxFullInterval    = 24 * time.Hour
	netboxClockSkewWindow = 5 * time.Minute
)

// NetboxSyncer orchestrates industry-standard hybrid NetBox sync:
// - Persistent RFC3339 cursor + ?last_updated__gte= & ?fields= delta sync every 15m
// - Delete reconciliation via NetBox 4.x /core/object-changes/?action=delete
// - Automatic 24h full reconciliation fallback (and manual full sync option)
type NetboxSyncer struct {
	repo         *repository.ClickHouseRepo
	netboxClient *netbox.Client
	resolver     *repository.IPResolver

	mu     sync.RWMutex
	status model.NetboxSyncStatus
}

// NewNetboxSyncer initializes a new NetboxSyncer instance
func NewNetboxSyncer(repo *repository.ClickHouseRepo, nbClient *netbox.Client, resolver *repository.IPResolver) *NetboxSyncer {
	return &NetboxSyncer{
		repo:         repo,
		netboxClient: nbClient,
		resolver:     resolver,
		status: model.NetboxSyncStatus{
			LastSyncTime:   "从未同步",
			LastSyncStatus: "idle",
		},
	}
}

func (s *NetboxSyncer) loadPersistedStatus(ctx context.Context) {
	cfgs, err := s.repo.GetSystemConfigs(ctx)
	if err != nil {
		return
	}
	s.mu.Lock()
	if v := strings.TrimSpace(cfgs[cfgNetboxLastTime]); v != "" {
		s.status.LastSyncTime = v
	}
	if v := strings.TrimSpace(cfgs[cfgNetboxLastSummary]); v != "" {
		s.status.LastSyncStatus = v
	}
	s.mu.Unlock()
}

// Start loads cached DB state, runs an initial delta/full sync asynchronously, and schedules 15m delta + 24h full reconciliation.
func (s *NetboxSyncer) Start(ctx context.Context) {
	// First: Initial reload of resolver from existing DB data (instant startup, no blocking NetBox call)
	if err := s.resolver.Reload(ctx, s.repo); err != nil {
		log.Printf("[!] Failed to initial load IPResolver: %v", err)
	} else {
		nbC, locC := s.resolver.GetHostCounts()
		log.Printf("[*] IPResolver initialized: %d NetBox hosts, %d Local hosts", nbC, locC)
		s.mu.Lock()
		s.status.TotalNetboxIPs = nbC
		s.status.TotalLocalIPs = locC
		s.mu.Unlock()
	}
	s.loadPersistedStatus(ctx)

	// Trigger lightweight async sync on startup (delta when cursor exists & <24h since full, otherwise full)
	go func() {
		time.Sleep(3 * time.Second)
		baseURL, token := s.netboxClient.GetConfig()
		if baseURL != "" && token != "" {
			log.Println("[*] Starting initial NetBox synchronization (delta-first with 24h full reconciliation)...")
			if err := s.SyncDelta(context.Background()); err != nil {
				log.Printf("[!] Initial NetBox sync completed with error: %v", err)
			}
		}
	}()

	// Periodic 15-minute incremental sync (auto-upgrades to full every 24h)
	ticker := time.NewTicker(netboxDeltaInterval)
	go func() {
		for {
			select {
			case <-ctx.Done():
				ticker.Stop()
				return
			case <-ticker.C:
				baseURL, token := s.netboxClient.GetConfig()
				if baseURL != "" && token != "" {
					_ = s.SyncDelta(context.Background())
				}
			}
		}
	}()
}

// SyncNow executes incremental sync when a valid cursor exists (or full sync when needed).
func (s *NetboxSyncer) SyncNow(ctx context.Context) error {
	return s.SyncDelta(ctx)
}

// SyncDelta runs an incremental NetBox sync using persisted last_updated cursors and delete changelog.
// Automatically falls back to a full sync if no cursor exists, URL changed, local table is empty, or >=24h since last full.
func (s *NetboxSyncer) SyncDelta(ctx context.Context) error {
	return s.runSync(ctx, false)
}

// SyncFull forces a full NetBox reconciliation for all IPs and prefixes.
func (s *NetboxSyncer) SyncFull(ctx context.Context) error {
	return s.runSync(ctx, true)
}

func parseRFC3339OrZero(raw string) time.Time {
	t, err := time.Parse(time.RFC3339, strings.TrimSpace(raw))
	if err != nil {
		return time.Time{}
	}
	return t
}

func (s *NetboxSyncer) runSync(ctx context.Context, forceFull bool) error {
	s.mu.Lock()
	if s.status.IsSyncing {
		s.mu.Unlock()
		return fmt.Errorf("同步正在进行中，请稍候")
	}
	s.status.IsSyncing = true
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		s.status.IsSyncing = false
		s.mu.Unlock()
	}()

	startTime := time.Now()
	syncCursor := startTime.UTC()
	baseURL, _ := s.netboxClient.GetConfig()
	cfgs, _ := s.repo.GetSystemConfigs(ctx)

	ipCursor := parseRFC3339OrZero(cfgs[cfgNetboxIPCursor])
	prefixCursor := parseRFC3339OrZero(cfgs[cfgNetboxPrefixCursor])
	lastFull := parseRFC3339OrZero(cfgs[cfgNetboxLastFullSync])
	lastURL := strings.TrimRight(strings.TrimSpace(cfgs[cfgNetboxLastSyncURL]), "/")
	curURL := strings.TrimRight(strings.TrimSpace(baseURL), "/")

	nbLoaded, _ := s.resolver.GetHostCounts()
	useDelta := !forceFull &&
		nbLoaded > 0 &&
		!ipCursor.IsZero() &&
		!prefixCursor.IsZero() &&
		!lastFull.IsZero() &&
		time.Since(lastFull) < netboxFullInterval &&
		(lastURL == "" || strings.EqualFold(lastURL, curURL))

	var ipSince, prefixSince time.Time
	modeLabel := "全量对账"
	if useDelta {
		modeLabel = "增量同步"
		ipSince = ipCursor.Add(-netboxClockSkewWindow)
		prefixSince = prefixCursor.Add(-netboxClockSkewWindow)
	}

	log.Printf("[NetboxSyncer] Starting %s (ipSince=%s, prefixSince=%s)...", modeLabel, formatSince(ipSince), formatSince(prefixSince))

	// 1. Fetch IP addresses (delta or full, always with ?fields= projection)
	hosts, err := s.netboxClient.FetchIPsSince(ctx, ipSince)
	if err != nil {
		s.mu.Lock()
		s.status.LastSyncTime = startTime.Format("2006-01-02 15:04:05")
		s.status.LastSyncStatus = fmt.Sprintf("%s拉取失败: %v", modeLabel, err)
		s.mu.Unlock()
		return err
	}

	// 2. Fetch deleted IPs (delta mode only via NetBox 4.x /core/object-changes/)
	var deletedIPs []string
	if useDelta {
		if del, dErr := s.netboxClient.FetchDeletedObjectsSince(ctx, "ipam.ipaddress", ipSince); dErr == nil {
			deletedIPs = del
		} else {
			log.Printf("[NetboxSyncer] Warning: failed to query deleted IPs: %v", dErr)
		}
	}

	// 3. Protect Local IP overrides
	var validHosts []model.IPHost
	if len(hosts) > 0 {
		localSet, lErr := s.repo.GetLocalIPHostSet(ctx)
		if lErr != nil {
			log.Printf("[NetboxSyncer] Warning: failed to query local IP set: %v", lErr)
			localSet = make(map[string]bool)
		}
		for _, h := range hosts {
			if localSet[h.IP] {
				continue
			}
			validHosts = append(validHosts, h)
		}
	}

	// 4. Write changed IPs and optimize once
	if len(validHosts) > 0 {
		batchSize := 2000
		for i := 0; i < len(validHosts); i += batchSize {
			end := i + batchSize
			if end > len(validHosts) {
				end = len(validHosts)
			}
			if err := s.repo.BatchSaveIPHostsNoOptimize(ctx, validHosts[i:end]); err != nil {
				log.Printf("[NetboxSyncer] Batch save error [%d:%d]: %v", i, end, err)
				s.mu.Lock()
				s.status.LastSyncTime = time.Now().Format("2006-01-02 15:04:05")
				s.status.LastSyncStatus = fmt.Sprintf("%s入库失败: %v", modeLabel, err)
				s.mu.Unlock()
				return err
			}
		}
		s.repo.OptimizeIPHosts(ctx)
	}

	ipDelCount := 0
	if len(deletedIPs) > 0 {
		if n, dErr := s.repo.DeleteNetboxIPHosts(ctx, deletedIPs); dErr == nil {
			ipDelCount = n
		} else {
			log.Printf("[NetboxSyncer] Warning: delete netbox IPs failed: %v", dErr)
		}
	}

	// 5. Fetch & upsert prefixes (delta or full)
	prefixes, pErr := s.netboxClient.FetchPrefixesSince(ctx, prefixSince)
	if pErr != nil {
		s.mu.Lock()
		s.status.LastSyncTime = time.Now().Format("2006-01-02 15:04:05")
		s.status.LastSyncStatus = fmt.Sprintf("%s网段拉取失败: %v", modeLabel, pErr)
		s.mu.Unlock()
		return pErr
	}

	var deletedPrefixes []string
	if useDelta {
		if del, dErr := s.netboxClient.FetchDeletedObjectsSince(ctx, "ipam.prefix", prefixSince); dErr == nil {
			deletedPrefixes = del
		} else {
			log.Printf("[NetboxSyncer] Warning: failed to query deleted prefixes: %v", dErr)
		}
	}

	prefixSynced := 0
	if len(prefixes) > 0 {
		if n, uErr := s.repo.UpsertNetboxBusinessGroups(ctx, prefixes); uErr == nil {
			prefixSynced = n
		} else {
			log.Printf("[NetboxSyncer] Warning: upsert netbox prefixes failed: %v", uErr)
		}
	}

	prefixDelCount := 0
	if len(deletedPrefixes) > 0 {
		if n, dErr := s.repo.DeleteNetboxBusinessGroupsByCIDRs(ctx, deletedPrefixes); dErr == nil {
			prefixDelCount = n
		} else {
			log.Printf("[NetboxSyncer] Warning: delete netbox prefixes failed: %v", dErr)
		}
	}

	// 6. Reload in-memory IPResolver only when data actually changed
	anyChange := len(validHosts) > 0 || ipDelCount > 0 || prefixSynced > 0 || prefixDelCount > 0
	if anyChange {
		if err := s.resolver.Reload(ctx, s.repo); err != nil {
			log.Printf("[NetboxSyncer] Failed to reload resolver after sync: %v", err)
		}
	}

	nbCount, locCount := s.resolver.GetHostCounts()
	elapsed := time.Since(startTime).Round(time.Millisecond)
	nowLabel := time.Now().Format("2006-01-02 15:04:05")

	summary := fmt.Sprintf("%s: 无变更 (耗时 %s)", modeLabel, elapsed)
	if anyChange {
		summary = fmt.Sprintf("%s: +%d/-%d IP, +%d/-%d 网段 (耗时 %s)", modeLabel, len(validHosts), ipDelCount, prefixSynced, prefixDelCount, elapsed)
	}

	// 7. Persist cursors & summary (only after every fetch/write succeeded)
	toPersist := map[string]string{
		cfgNetboxIPCursor:     syncCursor.Format(time.RFC3339),
		cfgNetboxPrefixCursor: syncCursor.Format(time.RFC3339),
		cfgNetboxLastSyncURL:  curURL,
		cfgNetboxLastTime:     nowLabel,
		cfgNetboxLastSummary:  summary,
	}
	if !useDelta {
		toPersist[cfgNetboxLastFullSync] = syncCursor.Format(time.RFC3339)
	}
	_ = s.repo.SaveSystemConfigs(ctx, toPersist)

	s.mu.Lock()
	s.status.LastSyncTime = nowLabel
	s.status.LastSyncStatus = summary
	s.status.TotalNetboxIPs = nbCount
	s.status.TotalLocalIPs = locCount
	s.mu.Unlock()

	log.Printf("[NetboxSyncer] %s finished. Netbox=%d, Local=%d", summary, nbCount, locCount)
	return nil
}

func formatSince(t time.Time) string {
	if t.IsZero() {
		return "ALL"
	}
	return t.UTC().Format(time.RFC3339)
}

// GetStatus returns the current sync status
func (s *NetboxSyncer) GetStatus() model.NetboxSyncStatus {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.status
}
