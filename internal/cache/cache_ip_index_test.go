package cache

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/lollinoo/theia/internal/domain"
)

type ipIndexDeviceRepo struct {
	domain.DeviceRepository

	mu       sync.Mutex
	devices  map[uuid.UUID]domain.Device
	changes  chan domain.DeviceChangeEvent
	entered  chan struct{}
	release  chan struct{}
	allCalls atomic.Int64
	rowCalls atomic.Int64
}

func newIPIndexDeviceRepo(devices ...domain.Device) *ipIndexDeviceRepo {
	byID := make(map[uuid.UUID]domain.Device, len(devices))
	for _, device := range devices {
		byID[device.ID] = cloneIPIndexDevice(device)
	}
	return &ipIndexDeviceRepo{
		devices: byID,
		changes: make(chan domain.DeviceChangeEvent, 64),
	}
}

func cloneIPIndexDevice(device domain.Device) domain.Device {
	cloned := device
	if device.Addresses != nil {
		cloned.Addresses = append([]domain.DeviceAddress(nil), device.Addresses...)
	}
	return cloned
}

func (r *ipIndexDeviceRepo) GetAll() ([]domain.Device, error) {
	r.allCalls.Add(1)
	r.mu.Lock()
	out := make([]domain.Device, 0, len(r.devices))
	for _, device := range r.devices {
		out = append(out, cloneIPIndexDevice(device))
	}
	r.mu.Unlock()
	return out, nil
}

func (r *ipIndexDeviceRepo) GetByID(id uuid.UUID) (*domain.Device, error) {
	r.rowCalls.Add(1)
	r.mu.Lock()
	entered, release := r.entered, r.release
	device, ok := r.devices[id]
	r.mu.Unlock()
	if entered != nil {
		close(entered)
		<-release
	}
	if !ok {
		return nil, errors.New("device not found")
	}
	cloned := cloneIPIndexDevice(device)
	return &cloned, nil
}

func (r *ipIndexDeviceRepo) setDevice(device domain.Device) {
	r.mu.Lock()
	r.devices[device.ID] = cloneIPIndexDevice(device)
	r.mu.Unlock()
}

func (r *ipIndexDeviceRepo) deleteDevice(id uuid.UUID) {
	r.mu.Lock()
	delete(r.devices, id)
	r.mu.Unlock()
}

func (r *ipIndexDeviceRepo) DeviceChanges() <-chan domain.DeviceChangeEvent { return r.changes }
func (r *ipIndexDeviceRepo) DrainDeviceRepair() bool                        { return false }

func TestLookupDeviceByIP_PrimarySecondaryAndUnmapping(t *testing.T) {
	primaryID := uuid.New()
	ipv6MappedID := uuid.New()
	repo := newIPIndexDeviceRepo(
		domain.Device{
			ID:       primaryID,
			Hostname: "edge-rtr-01",
			Vendor:   "mikrotik",
			IP:       "192.0.2.10",
			Addresses: []domain.DeviceAddress{
				{Address: "198.51.100.20", IsPrimary: false, Priority: 2},
				{Address: "2001:0db8:0000:0000::1", IsPrimary: false, Priority: 3},
			},
		},
		domain.Device{
			ID:       ipv6MappedID,
			Hostname: "core-rtr-02",
			Vendor:   "cisco",
			IP:       "::ffff:192.0.2.11",
		},
	)
	cache := NewDeviceLinkCache(repo, &refreshLinkRepo{}, nil)

	// Unloaded cache returns miss without touching the repository.
	if _, ok := cache.LookupDeviceByIP("192.0.2.10"); ok {
		t.Fatal("expected miss before initial cache load")
	}
	if repo.allCalls.Load() != 0 || repo.rowCalls.Load() != 0 {
		t.Fatalf("LookupDeviceByIP queried repo before load: all=%d row=%d", repo.allCalls.Load(), repo.rowCalls.Load())
	}

	if _, err := cache.GetDevices(); err != nil {
		t.Fatalf("GetDevices() error = %v", err)
	}
	allBefore := repo.allCalls.Load()
	rowBefore := repo.rowCalls.Load()

	tests := []struct {
		name   string
		query  string
		wantOK bool
		want   DeviceIPMatch
	}{
		{
			name:   "primary device IP",
			query:  "192.0.2.10",
			wantOK: true,
			want:   DeviceIPMatch{DeviceID: primaryID, Hostname: "edge-rtr-01", Vendor: "mikrotik", IP: "192.0.2.10"},
		},
		{
			name:   "secondary device address",
			query:  " 198.51.100.20 ",
			wantOK: true,
			want:   DeviceIPMatch{DeviceID: primaryID, Hostname: "edge-rtr-01", Vendor: "mikrotik", IP: "198.51.100.20"},
		},
		{
			name:   "ipv4-mapped ipv6 lookup matches ipv4 device IP",
			query:  "::ffff:192.0.2.10",
			wantOK: true,
			want:   DeviceIPMatch{DeviceID: primaryID, Hostname: "edge-rtr-01", Vendor: "mikrotik", IP: "192.0.2.10"},
		},
		{
			name:   "uppercase ipv4-mapped ipv6 lookup matches ipv4 device IP",
			query:  "::FFFF:192.0.2.10",
			wantOK: true,
			want:   DeviceIPMatch{DeviceID: primaryID, Hostname: "edge-rtr-01", Vendor: "mikrotik", IP: "192.0.2.10"},
		},
		{
			name:   "ipv4 lookup matches stored ipv4-mapped ipv6 device IP",
			query:  "192.0.2.11",
			wantOK: true,
			want:   DeviceIPMatch{DeviceID: ipv6MappedID, Hostname: "core-rtr-02", Vendor: "cisco", IP: "192.0.2.11"},
		},
		{
			name:   "ipv6 canonical compression",
			query:  "2001:db8::1",
			wantOK: true,
			want:   DeviceIPMatch{DeviceID: primaryID, Hostname: "edge-rtr-01", Vendor: "mikrotik", IP: "2001:db8::1"},
		},
		{name: "blank input", query: "   ", wantOK: false},
		{name: "unknown IP", query: "203.0.113.99", wantOK: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := cache.LookupDeviceByIP(tt.query)
			if ok != tt.wantOK {
				t.Fatalf("LookupDeviceByIP(%q) ok = %v, want %v (got=%#v)", tt.query, ok, tt.wantOK, got)
			}
			if ok && got != tt.want {
				t.Fatalf("LookupDeviceByIP(%q) = %#v, want %#v", tt.query, got, tt.want)
			}
		})
	}

	if repo.allCalls.Load() != allBefore || repo.rowCalls.Load() != rowBefore {
		t.Fatalf("LookupDeviceByIP triggered repo queries: all %d->%d, row %d->%d", allBefore, repo.allCalls.Load(), rowBefore, repo.rowCalls.Load())
	}
}

func TestLookupDeviceByIP_DeterministicTieBreaking(t *testing.T) {
	const sharedIP = "192.0.2.50"
	older := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	newer := older.Add(time.Hour)
	idLow := uuid.MustParse("00000000-0000-0000-0000-000000000001")
	idHigh := uuid.MustParse("00000000-0000-0000-0000-000000000002")

	tests := []struct {
		name   string
		winner domain.Device
		loser  domain.Device
	}{
		{
			name: "non-virtual beats virtual even when virtual is primary lower priority and newer",
			winner: domain.Device{
				ID:         idHigh,
				Hostname:   "physical-rtr",
				DeviceType: domain.DeviceTypeRouter,
				Addresses:  []domain.DeviceAddress{{Address: sharedIP, IsPrimary: false, Priority: 50}},
				UpdatedAt:  older,
			},
			loser: domain.Device{
				ID:         idLow,
				Hostname:   "virtual-node",
				DeviceType: domain.DeviceTypeVirtual,
				IP:         sharedIP,
				Addresses:  []domain.DeviceAddress{{Address: sharedIP, IsPrimary: true, Priority: 0}},
				UpdatedAt:  newer,
			},
		},
		{
			name: "primary beats non-primary even when non-primary has lower priority and newer UpdatedAt",
			winner: domain.Device{
				ID:         idHigh,
				Hostname:   "primary-owner",
				DeviceType: domain.DeviceTypeRouter,
				Addresses:  []domain.DeviceAddress{{Address: sharedIP, IsPrimary: true, Priority: 10}},
				UpdatedAt:  older,
			},
			loser: domain.Device{
				ID:         idLow,
				Hostname:   "secondary-owner",
				DeviceType: domain.DeviceTypeRouter,
				Addresses:  []domain.DeviceAddress{{Address: sharedIP, IsPrimary: false, Priority: 0}},
				UpdatedAt:  newer,
			},
		},
		{
			name: "lower priority wins when type and primary match",
			winner: domain.Device{
				ID:         idHigh,
				Hostname:   "low-prio-val",
				DeviceType: domain.DeviceTypeRouter,
				Addresses:  []domain.DeviceAddress{{Address: sharedIP, IsPrimary: false, Priority: 1}},
				UpdatedAt:  older,
			},
			loser: domain.Device{
				ID:         idLow,
				Hostname:   "high-prio-val",
				DeviceType: domain.DeviceTypeRouter,
				Addresses:  []domain.DeviceAddress{{Address: sharedIP, IsPrimary: false, Priority: 5}},
				UpdatedAt:  newer,
			},
		},
		{
			name: "newer UpdatedAt wins when type primary and priority match",
			winner: domain.Device{
				ID:         idHigh,
				Hostname:   "newer-updated",
				DeviceType: domain.DeviceTypeRouter,
				Addresses:  []domain.DeviceAddress{{Address: sharedIP, IsPrimary: false, Priority: 2}},
				UpdatedAt:  newer,
			},
			loser: domain.Device{
				ID:         idLow,
				Hostname:   "older-updated",
				DeviceType: domain.DeviceTypeRouter,
				Addresses:  []domain.DeviceAddress{{Address: sharedIP, IsPrimary: false, Priority: 2}},
				UpdatedAt:  older,
			},
		},
		{
			name: "newer CreatedAt wins when UpdatedAt ties",
			winner: domain.Device{
				ID:         idHigh,
				Hostname:   "newer-created",
				DeviceType: domain.DeviceTypeRouter,
				Addresses:  []domain.DeviceAddress{{Address: sharedIP, IsPrimary: false, Priority: 2}},
				UpdatedAt:  older,
				CreatedAt:  newer,
			},
			loser: domain.Device{
				ID:         idLow,
				Hostname:   "older-created",
				DeviceType: domain.DeviceTypeRouter,
				Addresses:  []domain.DeviceAddress{{Address: sharedIP, IsPrimary: false, Priority: 2}},
				UpdatedAt:  older,
				CreatedAt:  older,
			},
		},
		{
			name: "smaller DeviceID wins when all metadata ties",
			winner: domain.Device{
				ID:         idLow,
				Hostname:   "id-low",
				DeviceType: domain.DeviceTypeRouter,
				Addresses:  []domain.DeviceAddress{{Address: sharedIP, IsPrimary: false, Priority: 2}},
				UpdatedAt:  older,
				CreatedAt:  older,
			},
			loser: domain.Device{
				ID:         idHigh,
				Hostname:   "id-high",
				DeviceType: domain.DeviceTypeRouter,
				Addresses:  []domain.DeviceAddress{{Address: sharedIP, IsPrimary: false, Priority: 2}},
				UpdatedAt:  older,
				CreatedAt:  older,
			},
		},
	}

	for _, tt := range tests {
		for _, order := range []struct {
			label   string
			devices []domain.Device
		}{
			{label: "winner_first", devices: []domain.Device{tt.winner, tt.loser}},
			{label: "loser_first", devices: []domain.Device{tt.loser, tt.winner}},
		} {
			t.Run(tt.name+"/"+order.label, func(t *testing.T) {
				repo := newIPIndexDeviceRepo(order.devices...)
				cache := NewDeviceLinkCache(repo, &refreshLinkRepo{}, nil)
				if _, err := cache.GetDevices(); err != nil {
					t.Fatalf("GetDevices() error = %v", err)
				}
				got, ok := cache.LookupDeviceByIP(sharedIP)
				if !ok {
					t.Fatalf("expected match for %s", sharedIP)
				}
				if got.DeviceID != tt.winner.ID || got.Hostname != tt.winner.Hostname {
					t.Fatalf("LookupDeviceByIP(%s) = %#v, want id=%s hostname=%q", sharedIP, got, tt.winner.ID, tt.winner.Hostname)
				}
			})
		}
	}
}

func TestLookupDeviceByIP_IncrementalAddUpdateDelete(t *testing.T) {
	idA := uuid.New()
	idB := uuid.New()
	idFallback := uuid.New()
	repo := newIPIndexDeviceRepo(
		domain.Device{
			ID:       idA,
			Hostname: "rtr-a",
			Vendor:   "mikrotik",
			IP:       "192.0.2.1",
		},
		domain.Device{
			ID:        idFallback,
			Hostname:  "rtr-fallback",
			Vendor:    "ubiquiti",
			Addresses: []domain.DeviceAddress{{Address: "192.0.2.2", IsPrimary: false, Priority: 5}},
		},
	)
	cache := NewDeviceLinkCache(repo, &refreshLinkRepo{}, nil)
	if _, err := cache.GetDevices(); err != nil {
		t.Fatalf("initial GetDevices() error = %v", err)
	}
	if got, ok := cache.LookupDeviceByIP("192.0.2.1"); !ok || got.DeviceID != idA {
		t.Fatalf("initial lookup 192.0.2.1 = (%#v, %v), want %s", got, ok, idA)
	}

	// Incremental add claims 192.0.2.2 as primary, beating idFallback.
	repo.setDevice(domain.Device{
		ID:       idB,
		Hostname: "rtr-b",
		Vendor:   "mikrotik",
		IP:       "192.0.2.2",
	})
	repo.changes <- domain.DeviceChangeEvent{Kind: domain.ChangeKindCreated, DeviceID: idB}
	if _, err := cache.GetDevices(); err != nil {
		t.Fatalf("add GetDevices() error = %v", err)
	}
	if got, ok := cache.LookupDeviceByIP("192.0.2.2"); !ok || got.DeviceID != idB || got.Hostname != "rtr-b" {
		t.Fatalf("after add lookup 192.0.2.2 = (%#v, %v), want %s", got, ok, idB)
	}

	// Incremental update moves idA to a new primary and secondary IP.
	repo.setDevice(domain.Device{
		ID:        idA,
		Hostname:  "rtr-a-renamed",
		Vendor:    "cisco",
		IP:        "192.0.2.10",
		Addresses: []domain.DeviceAddress{{Address: "198.51.100.10", IsPrimary: false, Priority: 1}},
	})
	repo.changes <- domain.DeviceChangeEvent{Kind: domain.ChangeKindUpdated, DeviceID: idA}
	if _, err := cache.GetDevices(); err != nil {
		t.Fatalf("update GetDevices() error = %v", err)
	}
	if _, ok := cache.LookupDeviceByIP("192.0.2.1"); ok {
		t.Fatal("stale IP 192.0.2.1 remained indexed after update")
	}
	if got, ok := cache.LookupDeviceByIP("192.0.2.10"); !ok || got.DeviceID != idA || got.Hostname != "rtr-a-renamed" || got.Vendor != "cisco" {
		t.Fatalf("after update lookup 192.0.2.10 = (%#v, %v)", got, ok)
	}
	if got, ok := cache.LookupDeviceByIP("198.51.100.10"); !ok || got.DeviceID != idA {
		t.Fatalf("after update secondary lookup 198.51.100.10 = (%#v, %v)", got, ok)
	}

	// Incremental delete removes idB and restores idFallback for 192.0.2.2.
	repo.deleteDevice(idB)
	repo.changes <- domain.DeviceChangeEvent{Kind: domain.ChangeKindDeleted, DeviceID: idB}
	if _, err := cache.GetDevices(); err != nil {
		t.Fatalf("delete GetDevices() error = %v", err)
	}
	if got, ok := cache.LookupDeviceByIP("192.0.2.2"); !ok || got.DeviceID != idFallback {
		t.Fatalf("after delete lookup 192.0.2.2 = (%#v, %v), want fallback %s", got, ok, idFallback)
	}

	// Delete idA too and confirm both of its IPs vanish.
	repo.deleteDevice(idA)
	repo.changes <- domain.DeviceChangeEvent{Kind: domain.ChangeKindDeleted, DeviceID: idA}
	if _, err := cache.GetDevices(); err != nil {
		t.Fatalf("second delete GetDevices() error = %v", err)
	}
	for _, removedIP := range []string{"192.0.2.10", "198.51.100.10"} {
		if _, ok := cache.LookupDeviceByIP(removedIP); ok {
			t.Fatalf("deleted device IP %s remained indexed", removedIP)
		}
	}
}

func TestLookupDeviceByIP_ConcurrentReadsAndUpdatesZeroDBQueries(t *testing.T) {
	id := uuid.New()
	repo := newIPIndexDeviceRepo(domain.Device{
		ID:       id,
		Hostname: "initial",
		Vendor:   "mikrotik",
		IP:       "192.0.2.100",
	})
	cache := NewDeviceLinkCache(repo, &refreshLinkRepo{}, nil)
	if _, err := cache.GetDevices(); err != nil {
		t.Fatalf("initial GetDevices() error = %v", err)
	}

	// First verify LookupDeviceByIP never blocks on or triggers DB I/O during an active refresh.
	repo.entered = make(chan struct{})
	repo.release = make(chan struct{})
	repo.setDevice(domain.Device{ID: id, Hostname: "reloading", Vendor: "mikrotik", IP: "192.0.2.101"})
	repo.changes <- domain.DeviceChangeEvent{Kind: domain.ChangeKindUpdated, DeviceID: id}
	refreshDone := make(chan error, 1)
	go func() {
		_, err := cache.GetDevices()
		refreshDone <- err
	}()
	<-repo.entered
	rowCallsDuringRefresh := repo.rowCalls.Load()
	allCallsDuringRefresh := repo.allCalls.Load()

	lookupDone := make(chan DeviceIPMatch, 1)
	go func() {
		match, ok := cache.LookupDeviceByIP("::ffff:192.0.2.100")
		if ok {
			lookupDone <- match
		}
	}()
	select {
	case match := <-lookupDone:
		if match.DeviceID != id || match.Hostname != "initial" || match.IP != "192.0.2.100" {
			t.Fatalf("lookup during refresh = %#v, want old coherent snapshot", match)
		}
	case <-time.After(time.Second):
		close(repo.release)
		t.Fatal("LookupDeviceByIP blocked on active DB refresh")
	}
	if repo.rowCalls.Load() != rowCallsDuringRefresh || repo.allCalls.Load() != allCallsDuringRefresh {
		close(repo.release)
		t.Fatal("LookupDeviceByIP issued a DB query during active refresh")
	}
	repo.mu.Lock()
	repo.entered = nil
	repo.mu.Unlock()
	close(repo.release)
	if err := <-refreshDone; err != nil {
		t.Fatalf("refresh GetDevices() error = %v", err)
	}

	// Stress concurrent lock-free readers against steady-state incremental updates under -race.
	const readers = 8
	const updates = 40
	stopReaders := make(chan struct{})
	var readerCalls atomic.Int64
	var readersReady sync.WaitGroup
	readersReady.Add(readers)
	var wg sync.WaitGroup
	for range readers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ready := false
			for {
				readerCalls.Add(1)
				if match, ok := cache.LookupDeviceByIP("192.0.2.101"); ok && match.DeviceID != id {
					t.Errorf("unexpected device match %#v, want id %s", match, id)
				}
				_, _ = cache.LookupDeviceByIP("::ffff:192.0.2.102")
				if !ready {
					ready = true
					readersReady.Done()
				}
				select {
				case <-stopReaders:
					return
				default:
				}
			}
		}()
	}
	readersReady.Wait()

	for i := range updates {
		ip := "192.0.2.101"
		if i%2 == 1 {
			ip = "192.0.2.102"
		}
		repo.setDevice(domain.Device{ID: id, Hostname: "edge", Vendor: "mikrotik", IP: ip})
		repo.changes <- domain.DeviceChangeEvent{Kind: domain.ChangeKindUpdated, DeviceID: id}
		if _, err := cache.GetDevices(); err != nil {
			close(stopReaders)
			wg.Wait()
			t.Fatalf("update %d GetDevices() error = %v", i, err)
		}
	}
	close(stopReaders)
	wg.Wait()

	// After updates settle, pure LookupDeviceByIP traffic must generate zero DB queries.
	allAfter := repo.allCalls.Load()
	rowAfter := repo.rowCalls.Load()
	for range 500 {
		_, _ = cache.LookupDeviceByIP("192.0.2.102")
	}
	if repo.allCalls.Load() != allAfter || repo.rowCalls.Load() != rowAfter {
		t.Fatalf("steady-state LookupDeviceByIP queried repo: all %d->%d, row %d->%d", allAfter, repo.allCalls.Load(), rowAfter, repo.rowCalls.Load())
	}
	if readerCalls.Load() == 0 {
		t.Fatal("expected concurrent reader iterations > 0")
	}
}
