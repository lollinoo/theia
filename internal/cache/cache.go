package cache

// This file defines cache cache behavior and expiry assumptions.

import (
	"fmt"
	"net/netip"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"github.com/lollinoo/theia/internal/domain"
	"github.com/lollinoo/theia/internal/observability"
)

// DeviceIPMatch holds denormalized device metadata returned by a lock-free IP lookup.
type DeviceIPMatch struct {
	DeviceID uuid.UUID
	Hostname string
	Vendor   string
	IP       string
}

type deviceChangeSource interface {
	DeviceChanges() <-chan domain.DeviceChangeEvent
	DrainDeviceRepair() bool
}

type deviceChangeSubscriber interface {
	SubscribeDeviceChanges(buffer int) <-chan domain.DeviceChangeEvent
	DrainDeviceRepair() bool
}

type linkChangeSource interface {
	LinkChanges() <-chan domain.LinkChangeEvent
	DrainLinkRepair() bool
}

type linkChangeSubscriber interface {
	SubscribeLinkChanges(buffer int) <-chan domain.LinkChangeEvent
	DrainLinkRepair() bool
}

type linkEndpointKey struct {
	sourceDeviceID uuid.UUID
	sourceIfName   string
	targetDeviceID uuid.UUID
	targetIfName   string
}

// DeviceLinkCache keeps devices and links resident in memory. Startup and
// repair still use a full DB reload; steady-state writes are applied from
// incremental repo change events.
type DeviceLinkCache struct {
	deviceRepo domain.DeviceRepository
	linkRepo   domain.LinkRepository

	mu          sync.Mutex
	refreshing  bool
	refreshDone chan struct{}

	devicesByID      map[uuid.UUID]domain.Device
	devicesBySysName map[string]uuid.UUID
	ipIndex          atomic.Pointer[map[string]DeviceIPMatch]
	linksByID        map[uuid.UUID]domain.Link
	linksByEndpoint  map[linkEndpointKey]uuid.UUID
	linksByDevice    map[uuid.UUID]map[uuid.UUID]struct{}

	devices []domain.Device
	links   []domain.Link

	devicesDirty    bool
	linksDirty      bool
	loaded          bool
	needsFullReload bool

	invalidateCh   <-chan struct{}
	deviceChanges  <-chan domain.DeviceChangeEvent
	linkChanges    <-chan domain.LinkChangeEvent
	deviceRepair   func() bool
	linkRepair     func() bool
	useIncremental bool
}

// NewDeviceLinkCache creates a new cache that prefers incremental repo events
// when supported and falls back to legacy invalidation otherwise.
func NewDeviceLinkCache(deviceRepo domain.DeviceRepository, linkRepo domain.LinkRepository, invalidateCh <-chan struct{}) *DeviceLinkCache {
	cache := &DeviceLinkCache{
		deviceRepo:       deviceRepo,
		linkRepo:         linkRepo,
		invalidateCh:     invalidateCh,
		devicesByID:      make(map[uuid.UUID]domain.Device),
		devicesBySysName: make(map[string]uuid.UUID),
		linksByID:        make(map[uuid.UUID]domain.Link),
		linksByEndpoint:  make(map[linkEndpointKey]uuid.UUID),
		linksByDevice:    make(map[uuid.UUID]map[uuid.UUID]struct{}),
		devicesDirty:     true,
		linksDirty:       true,
		needsFullReload:  true,
	}
	emptyIPIndex := make(map[string]DeviceIPMatch)
	cache.ipIndex.Store(&emptyIPIndex)

	if source, ok := deviceRepo.(deviceChangeSubscriber); ok {
		cache.deviceChanges = source.SubscribeDeviceChanges(256)
		cache.deviceRepair = source.DrainDeviceRepair
		cache.useIncremental = true
	} else if source, ok := deviceRepo.(deviceChangeSource); ok {
		cache.deviceChanges = source.DeviceChanges()
		cache.deviceRepair = source.DrainDeviceRepair
		cache.useIncremental = true
	}
	if source, ok := linkRepo.(linkChangeSubscriber); ok {
		cache.linkChanges = source.SubscribeLinkChanges(256)
		cache.linkRepair = source.DrainLinkRepair
		cache.useIncremental = true
	} else if source, ok := linkRepo.(linkChangeSource); ok {
		cache.linkChanges = source.LinkChanges()
		cache.linkRepair = source.DrainLinkRepair
		cache.useIncremental = true
	}

	return cache
}

// GetDevices returns cached devices after applying any pending incremental
// updates. Full reload is used only on first load or when repair is required.
func (c *DeviceLinkCache) GetDevices() ([]domain.Device, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if err := c.prepareLocked(); err != nil {
		return nil, err
	}
	if c.devicesDirty {
		c.devices = buildSortedDevices(c.devicesByID)
		c.devicesDirty = false
	}

	return c.devices, nil
}

// GetLinks returns cached links after applying any pending incremental
// updates. Full reload is used only on first load or when repair is required.
func (c *DeviceLinkCache) GetLinks() ([]domain.Link, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if err := c.prepareLocked(); err != nil {
		return nil, err
	}
	if c.linksDirty {
		c.links = buildSortedLinks(c.linksByID)
		c.linksDirty = false
	}

	return c.links, nil
}

// LookupDeviceByIP resolves a canonical IP address against the latest
// published device snapshot without acquiring locks or querying the database.
func (c *DeviceLinkCache) LookupDeviceByIP(ip string) (DeviceIPMatch, bool) {
	key := normalizeCanonicalIP(ip)
	if key == "" {
		return DeviceIPMatch{}, false
	}
	snap := c.ipIndex.Load()
	if snap == nil {
		return DeviceIPMatch{}, false
	}
	match, ok := (*snap)[key]
	return match, ok
}

// GetDeviceByID retrieves device by id data from the package.
func (c *DeviceLinkCache) GetDeviceByID(id uuid.UUID) (domain.Device, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if err := c.prepareLocked(); err != nil {
		return domain.Device{}, false, err
	}

	device, ok := c.devicesByID[id]
	return device, ok, nil
}

// GetDeviceBySysName retrieves device by sys name data from the package.
func (c *DeviceLinkCache) GetDeviceBySysName(sysName string) (domain.Device, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if err := c.prepareLocked(); err != nil {
		return domain.Device{}, false, err
	}

	deviceID, ok := c.devicesBySysName[normalizeSysNameLookup(sysName)]
	if !ok {
		return domain.Device{}, false, nil
	}
	device, ok := c.devicesByID[deviceID]
	return device, ok, nil
}

// GetLinkByID retrieves link by id data from the package.
func (c *DeviceLinkCache) GetLinkByID(id uuid.UUID) (domain.Link, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if err := c.prepareLocked(); err != nil {
		return domain.Link{}, false, err
	}

	link, ok := c.linksByID[id]
	return link, ok, nil
}

// GetLinkByEndpointPair retrieves link by endpoint pair data from the package.
func (c *DeviceLinkCache) GetLinkByEndpointPair(sourceDeviceID uuid.UUID, sourceIfName string, targetDeviceID uuid.UUID, targetIfName string) (domain.Link, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if err := c.prepareLocked(); err != nil {
		return domain.Link{}, false, err
	}

	linkID, ok := c.linksByEndpoint[makeLinkEndpointKey(domain.Link{
		SourceDeviceID: sourceDeviceID,
		SourceIfName:   sourceIfName,
		TargetDeviceID: targetDeviceID,
		TargetIfName:   targetIfName,
	})]
	if !ok {
		return domain.Link{}, false, nil
	}
	link, ok := c.linksByID[linkID]
	return link, ok, nil
}

// GetDeviceTopology returns only incident links and their cached endpoints.
// The returned containers belong to the caller; work scales with the device's degree.
func (c *DeviceLinkCache) GetDeviceTopology(id uuid.UUID) (map[uuid.UUID]domain.Device, []domain.Link, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.prepareLocked(); err != nil {
		return nil, nil, err
	}
	devices := make(map[uuid.UUID]domain.Device)
	if device, ok := c.devicesByID[id]; ok {
		devices[id] = device
	}
	links := make([]domain.Link, 0, len(c.linksByDevice[id]))
	for linkID := range c.linksByDevice[id] {
		link := c.linksByID[linkID]
		links = append(links, link)
		for _, endpoint := range []uuid.UUID{link.SourceDeviceID, link.TargetDeviceID} {
			if device, ok := c.devicesByID[endpoint]; ok {
				devices[endpoint] = device
			}
		}
	}
	sort.Slice(links, func(i, j int) bool {
		if !links[i].CreatedAt.Equal(links[j].CreatedAt) {
			return links[i].CreatedAt.Before(links[j].CreatedAt)
		}
		return links[i].ID.String() < links[j].ID.String()
	})
	return devices, links, nil
}

func (c *DeviceLinkCache) prepareLocked() error {
	if c.refreshing {
		// Existing readers can use the last complete snapshot while one reader
		// fetches changes. Cold readers wait for publication without holding mu.
		if c.loaded {
			return nil
		}
		done := c.refreshDone
		c.mu.Unlock()
		<-done
		c.mu.Lock()
		return c.prepareLocked()
	}

	if c.useIncremental {
		if c.deviceRepair != nil && c.deviceRepair() {
			c.needsFullReload = true
		}
		if c.linkRepair != nil && c.linkRepair() {
			c.needsFullReload = true
		}
	} else {
		c.drainInvalidations()
	}

	if !c.loaded || c.needsFullReload {
		if err := c.reloadLocked(); err != nil {
			return err
		}
		if c.useIncremental {
			if err := c.applyPendingIncrementalChangesLocked(); err != nil {
				c.needsFullReload = true
				return err
			}
		}
		return nil
	}

	if !c.useIncremental {
		return nil
	}

	if err := c.applyPendingIncrementalChangesLocked(); err != nil {
		c.needsFullReload = true
		return c.reloadLocked()
	}

	return nil
}

func (c *DeviceLinkCache) drainInvalidations() {
	for {
		select {
		case <-c.invalidateCh:
			c.needsFullReload = true
		default:
			return
		}
	}
}

func (c *DeviceLinkCache) applyPendingIncrementalChangesLocked() error {
	// Coalesce a bounded batch before fetching: multiple queued updates to the
	// same row need only its latest committed value. Events arriving during I/O
	// remain queued for the next refresh.
	devices := make(map[uuid.UUID]domain.DeviceChangeEvent)
	links := make(map[uuid.UUID]domain.LinkChangeEvent)
	for i := 0; i < 512; i++ {
		select {
		case event := <-c.deviceChanges:
			devices[event.DeviceID] = event
		default:
			i = 512
		}
	}
	for i := 0; i < 512; i++ {
		select {
		case event := <-c.linkChanges:
			links[event.LinkID] = event
		default:
			i = 512
		}
	}
	if len(devices) == 0 && len(links) == 0 {
		return nil
	}

	finish := c.beginRefreshLocked()
	defer finish()
	loadedDevices, loadedLinks, err := c.loadChanges(devices, links)
	if err != nil {
		return err
	}
	for id, event := range devices {
		if event.Kind == domain.ChangeKindDeleted {
			c.deleteDeviceLocked(id)
		} else if device, ok := loadedDevices[id]; ok {
			c.upsertDeviceLocked(device)
		}
	}
	if len(devices) > 0 {
		c.rebuildIPIndexLocked()
	}
	for id, event := range links {
		if event.Kind == domain.ChangeKindDeleted {
			c.deleteLinkLocked(id)
		} else if link, ok := loadedLinks[id]; ok {
			c.upsertLinkLocked(link)
		}
	}
	return nil
}

func (c *DeviceLinkCache) loadChanges(devices map[uuid.UUID]domain.DeviceChangeEvent, links map[uuid.UUID]domain.LinkChangeEvent) (map[uuid.UUID]domain.Device, map[uuid.UUID]domain.Link, error) {
	c.mu.Unlock()
	defer c.relockAfterRead()
	loadedDevices := make(map[uuid.UUID]domain.Device, len(devices))
	loadedLinks := make(map[uuid.UUID]domain.Link, len(links))

	deviceIDs := make([]uuid.UUID, 0, len(devices))
	for id, event := range devices {
		if event.Kind == domain.ChangeKindCreated || event.Kind == domain.ChangeKindUpdated {
			deviceIDs = append(deviceIDs, id)
		}
	}
	if len(deviceIDs) > 1 {
		if batchRepo, ok := c.deviceRepo.(interface {
			GetByIDs([]uuid.UUID) ([]domain.Device, error)
		}); ok {
			fetched, err := batchRepo.GetByIDs(deviceIDs)
			if err != nil {
				return nil, nil, err
			}
			for _, device := range fetched {
				loadedDevices[device.ID] = device
			}
			for _, id := range deviceIDs {
				if _, exists := loadedDevices[id]; !exists {
					return nil, nil, fmt.Errorf("changed device %s is missing", id)
				}
			}
			deviceIDs = nil
		}
	}
	for _, id := range deviceIDs {
		device, err := c.deviceRepo.GetByID(id)
		if err != nil {
			return nil, nil, err
		}
		if device == nil {
			return nil, nil, fmt.Errorf("changed device %s is missing", id)
		}
		loadedDevices[id] = *device
	}

	linkIDs := make([]uuid.UUID, 0, len(links))
	for id, event := range links {
		if event.Kind == domain.ChangeKindCreated || event.Kind == domain.ChangeKindUpdated {
			linkIDs = append(linkIDs, id)
		}
	}
	if len(linkIDs) > 1 {
		if batchRepo, ok := c.linkRepo.(interface {
			GetByIDs([]uuid.UUID) ([]domain.Link, error)
		}); ok {
			fetched, err := batchRepo.GetByIDs(linkIDs)
			if err != nil {
				return nil, nil, err
			}
			for _, link := range fetched {
				loadedLinks[link.ID] = link
			}
			for _, id := range linkIDs {
				if _, exists := loadedLinks[id]; !exists {
					return nil, nil, fmt.Errorf("changed link %s is missing", id)
				}
			}
			linkIDs = nil
		}
	}
	for _, id := range linkIDs {
		link, err := c.linkRepo.GetByID(id)
		if err != nil {
			return nil, nil, err
		}
		if link == nil {
			return nil, nil, fmt.Errorf("changed link %s is missing", id)
		}
		loadedLinks[id] = *link
	}
	return loadedDevices, loadedLinks, nil
}

func (c *DeviceLinkCache) reloadLocked() error {
	finish := c.beginRefreshLocked()
	defer finish()
	devices, links, err := c.loadSnapshot()
	if err != nil {
		return err
	}

	c.devicesByID = make(map[uuid.UUID]domain.Device, len(devices))
	c.devicesBySysName = make(map[string]uuid.UUID, len(devices))
	for _, device := range devices {
		c.devicesByID[device.ID] = device
		if normalized := normalizeSysNameLookup(device.SysName); normalized != "" {
			c.devicesBySysName[normalized] = device.ID
		}
	}

	c.linksByDevice = make(map[uuid.UUID]map[uuid.UUID]struct{})
	c.linksByID = make(map[uuid.UUID]domain.Link, len(links))
	c.linksByEndpoint = make(map[linkEndpointKey]uuid.UUID, len(links))
	for _, link := range links {
		c.linksByID[link.ID] = link
		c.linksByEndpoint[makeLinkEndpointKey(link)] = link.ID
		c.indexLinkEndpointsLocked(link)
	}

	c.devices = devices
	c.links = links
	c.devicesDirty = false
	c.linksDirty = false
	c.loaded = true
	c.needsFullReload = false
	c.rebuildIPIndexLocked()
	observability.Default().IncCacheReload()

	return nil
}

func (c *DeviceLinkCache) beginRefreshLocked() func() {
	c.refreshing = true
	c.refreshDone = make(chan struct{})
	return func() { c.refreshing = false; close(c.refreshDone) }
}

// relockAfterRead restores getter lock ownership even when repository code
// panics. Repair is required because drained events may not have been applied.
func (c *DeviceLinkCache) relockAfterRead() {
	c.mu.Lock()
	if value := recover(); value != nil {
		c.needsFullReload = true
		panic(value)
	}
}

func (c *DeviceLinkCache) loadSnapshot() ([]domain.Device, []domain.Link, error) {
	c.mu.Unlock()
	defer c.relockAfterRead()
	devices, err := c.deviceRepo.GetAll()
	if err != nil {
		return nil, nil, err
	}
	links, err := c.linkRepo.GetAll()
	if err != nil {
		return nil, nil, err
	}
	return devices, links, nil
}

func (c *DeviceLinkCache) upsertDeviceLocked(device domain.Device) {
	if existing, ok := c.devicesByID[device.ID]; ok {
		if normalized := normalizeSysNameLookup(existing.SysName); normalized != "" {
			delete(c.devicesBySysName, normalized)
		}
	}

	c.devicesByID[device.ID] = device
	if normalized := normalizeSysNameLookup(device.SysName); normalized != "" {
		c.devicesBySysName[normalized] = device.ID
	}
	c.devicesDirty = true
}

func (c *DeviceLinkCache) deleteDeviceLocked(deviceID uuid.UUID) {
	existing, ok := c.devicesByID[deviceID]
	if !ok {
		return
	}

	delete(c.devicesByID, deviceID)
	if normalized := normalizeSysNameLookup(existing.SysName); normalized != "" {
		delete(c.devicesBySysName, normalized)
	}
	c.devicesDirty = true
}

func (c *DeviceLinkCache) upsertLinkLocked(link domain.Link) {
	if existing, ok := c.linksByID[link.ID]; ok {
		c.unindexLinkEndpointsLocked(existing)
		delete(c.linksByEndpoint, makeLinkEndpointKey(existing))
	}

	c.linksByID[link.ID] = link
	c.linksByEndpoint[makeLinkEndpointKey(link)] = link.ID
	c.indexLinkEndpointsLocked(link)
	c.linksDirty = true
}

func (c *DeviceLinkCache) deleteLinkLocked(linkID uuid.UUID) {
	existing, ok := c.linksByID[linkID]
	if !ok {
		return
	}

	c.unindexLinkEndpointsLocked(existing)
	delete(c.linksByID, linkID)
	delete(c.linksByEndpoint, makeLinkEndpointKey(existing))
	c.linksDirty = true
}

func (c *DeviceLinkCache) indexLinkEndpointsLocked(link domain.Link) {
	for _, id := range []uuid.UUID{link.SourceDeviceID, link.TargetDeviceID} {
		if c.linksByDevice[id] == nil {
			c.linksByDevice[id] = make(map[uuid.UUID]struct{})
		}
		c.linksByDevice[id][link.ID] = struct{}{}
	}
}

func (c *DeviceLinkCache) unindexLinkEndpointsLocked(link domain.Link) {
	for _, id := range []uuid.UUID{link.SourceDeviceID, link.TargetDeviceID} {
		delete(c.linksByDevice[id], link.ID)
		if len(c.linksByDevice[id]) == 0 {
			delete(c.linksByDevice, id)
		}
	}
}

func buildSortedDevices(devicesByID map[uuid.UUID]domain.Device) []domain.Device {
	devices := make([]domain.Device, 0, len(devicesByID))
	for _, device := range devicesByID {
		devices = append(devices, device)
	}

	sort.Slice(devices, func(i, j int) bool {
		if devices[i].Hostname != devices[j].Hostname {
			return devices[i].Hostname < devices[j].Hostname
		}
		return devices[i].ID.String() < devices[j].ID.String()
	})

	return devices
}

func buildSortedLinks(linksByID map[uuid.UUID]domain.Link) []domain.Link {
	links := make([]domain.Link, 0, len(linksByID))
	for _, link := range linksByID {
		links = append(links, link)
	}

	sort.Slice(links, func(i, j int) bool {
		if !links[i].CreatedAt.Equal(links[j].CreatedAt) {
			return links[i].CreatedAt.Before(links[j].CreatedAt)
		}
		return links[i].ID.String() < links[j].ID.String()
	})

	return links
}

func makeLinkEndpointKey(link domain.Link) linkEndpointKey {
	return linkEndpointKey{
		sourceDeviceID: link.SourceDeviceID,
		sourceIfName:   normalizeInterfaceName(link.SourceIfName),
		targetDeviceID: link.TargetDeviceID,
		targetIfName:   normalizeInterfaceName(link.TargetIfName),
	}
}

type ipIndexCandidate struct {
	match      DeviceIPMatch
	nonVirtual bool
	isPrimary  bool
	priority   int
	updatedAt  time.Time
	createdAt  time.Time
}

func (c *DeviceLinkCache) rebuildIPIndexLocked() {
	candidates := make(map[string]ipIndexCandidate, len(c.devicesByID))

	consider := func(rawIP string, device domain.Device, isPrimary bool, priority int) {
		key := normalizeCanonicalIP(rawIP)
		if key == "" {
			return
		}
		cand := ipIndexCandidate{
			match: DeviceIPMatch{
				DeviceID: device.ID,
				Hostname: device.Hostname,
				Vendor:   device.Vendor,
				IP:       key,
			},
			nonVirtual: device.DeviceType != domain.DeviceTypeVirtual,
			isPrimary:  isPrimary,
			priority:   priority,
			updatedAt:  device.UpdatedAt,
			createdAt:  device.CreatedAt,
		}
		if existing, ok := candidates[key]; !ok || ipIndexCandidatePreferred(cand, existing) {
			candidates[key] = cand
		}
	}

	for _, device := range c.devicesByID {
		for _, addr := range device.Addresses {
			consider(addr.Address, device, addr.IsPrimary, addr.Priority)
		}
		if strings.TrimSpace(device.IP) != "" {
			consider(device.IP, device, true, 0)
		}
	}

	next := make(map[string]DeviceIPMatch, len(candidates))
	for key, cand := range candidates {
		next[key] = cand.match
	}
	c.ipIndex.Store(&next)
}

// ipIndexCandidatePreferred enforces deterministic tie-breaking when multiple
// devices claim the same IP: non-virtual > primary > lower priority > newer
// UpdatedAt > newer CreatedAt > smaller DeviceID.
func ipIndexCandidatePreferred(a, b ipIndexCandidate) bool {
	if a.nonVirtual != b.nonVirtual {
		return a.nonVirtual
	}
	if a.isPrimary != b.isPrimary {
		return a.isPrimary
	}
	if a.priority != b.priority {
		return a.priority < b.priority
	}
	if !a.updatedAt.Equal(b.updatedAt) {
		return a.updatedAt.After(b.updatedAt)
	}
	if !a.createdAt.Equal(b.createdAt) {
		return a.createdAt.After(b.createdAt)
	}
	return a.match.DeviceID.String() < b.match.DeviceID.String()
}

func normalizeCanonicalIP(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if addr, err := netip.ParseAddr(trimmed); err == nil {
		return addr.Unmap().String()
	}
	return domain.NormalizeDeviceAddressValue(trimmed)
}

func normalizeSysNameLookup(sysName string) string {
	return domain.NormalizeSysNameLookup(sysName)
}

func normalizeInterfaceName(value string) string {
	return strings.ToLower(strings.TrimSpace(value))
}
