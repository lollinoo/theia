package worker

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/lollinoo/theia/internal/collector"
	"github.com/lollinoo/theia/internal/domain"
	"github.com/lollinoo/theia/internal/service"
)

type spyStaticTopologyService struct {
	calls []service.StaticDiscoveryInput
}

func (s *spyStaticTopologyService) ApplyStaticDiscovery(_ uuid.UUID, input service.StaticDiscoveryInput) (service.StaticPersistenceResult, error) {
	s.calls = append(s.calls, input)
	return service.StaticPersistenceResult{TopologyMaterialized: true}, nil
}

func TestPersistStaticDiscoveryDoesNotSkipWhenIfTypeChangesFromZero(t *testing.T) {
	spy := &spyStaticTopologyService{}
	pipeline := &PipelineOrchestrator{
		topologyService:        spy,
		staticPersistenceCache: make(map[uuid.UUID]staticPersistenceCacheEntry),
		staticPersistenceNow:   func() time.Time { return time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC) },
	}
	runner := &pipelineTaskRunner{pipeline: pipeline}

	deviceID := uuid.New()
	device := domain.Device{
		ID:            deviceID,
		IP:            "192.0.2.20",
		Hostname:      "core-sw1",
		SysName:       "core-sw1",
		Vendor:        "mikrotik",
		DeviceType:    domain.DeviceTypeSwitch,
		Interfaces: []domain.Interface{{
			IfIndex:     1,
			IfName:      "sfp-sfpplus1",
			IfDescr:     "sfp-sfpplus1",
			IfType:      0,
			Speed:       10000000000,
			AdminStatus: "up",
			OperStatus:  "up",
		}},
	}

	initialResult := collector.StaticResult{
		SysName:    device.SysName,
		Vendor:     device.Vendor,
		DeviceType: device.DeviceType,
		Interfaces: []domain.Interface{{
			IfIndex:     1,
			IfName:      "sfp-sfpplus1",
			IfDescr:     "sfp-sfpplus1",
			IfType:      0,
			Speed:       10000000000,
			AdminStatus: "up",
			OperStatus:  "up",
		}},
	}

	if _, err := runner.persistStaticDiscoveryWithPolicy(device, initialResult, false, false); err != nil {
		t.Fatalf("initial persistStaticDiscoveryWithPolicy: %v", err)
	}
	if len(spy.calls) != 1 {
		t.Fatalf("initial persistence calls = %d, want 1", len(spy.calls))
	}

	upgradedResult := initialResult
	upgradedResult.Interfaces = []domain.Interface{{
		IfIndex:     1,
		IfName:      "sfp-sfpplus1",
		IfDescr:     "sfp-sfpplus1",
		IfType:      6, // ethernetCsmacd
		Speed:       10000000000,
		AdminStatus: "up",
		OperStatus:  "up",
	}}

	if _, err := runner.persistStaticDiscoveryWithPolicy(device, upgradedResult, false, false); err != nil {
		t.Fatalf("upgraded persistStaticDiscoveryWithPolicy: %v", err)
	}
	if len(spy.calls) != 2 {
		t.Fatalf("persistence calls after IfType 0 -> 6 = %d, want 2 (must not skip as unchanged)", len(spy.calls))
	}
	if got := spy.calls[1].Interfaces[0].IfType; got != 6 {
		t.Fatalf("forwarded Interfaces[0].IfType = %d, want 6", got)
	}

	// Repeating the same IfType=6 result after caching should skip as unchanged.
	device.Interfaces[0].IfType = 6
	if _, err := runner.persistStaticDiscoveryWithPolicy(device, upgradedResult, false, false); err != nil {
		t.Fatalf("repeat persistStaticDiscoveryWithPolicy: %v", err)
	}
	if len(spy.calls) != 2 {
		t.Fatalf("persistence calls after unchanged IfType=6 = %d, want 2", len(spy.calls))
	}
}
