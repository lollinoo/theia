package service

import (
	"testing"

	"github.com/google/uuid"
	"github.com/lollinoo/theia/internal/domain"
)

func TestApplyStaticDiscoveryPersistsIfTypeOnExistingDevice(t *testing.T) {
	deviceRepo := newMockDeviceRepo()
	deviceID := uuid.New()
	existing := &domain.Device{
		ID:            deviceID,
		IP:            "192.0.2.10",
		Hostname:      "edge-r1",
		SysName:       "edge-r1",
		SysDescr:      "RouterOS 7.16",
		SysObjectID:   ".1.3.6.1.4.1.14988.1",
		HardwareModel: "CCR2004",
		OSVersion:     "7.16",
		Vendor:        "mikrotik",
		DeviceType:    domain.DeviceTypeRouter,
		PollClass:     domain.ClassifyPollClass(domain.DeviceTypeRouter),
		Interfaces: []domain.Interface{{
			IfIndex:     1,
			IfName:      "ether1",
			IfDescr:     "ether1",
			IfType:      0,
			Speed:       1000000000,
			AdminStatus: "up",
			OperStatus:  "up",
		}},
	}
	if err := deviceRepo.Create(existing); err != nil {
		t.Fatalf("seed device: %v", err)
	}

	svc := NewDeviceService(deviceRepo, newMockLinkRepo(), nil, nil, nil)

	input := StaticDiscoveryInput{
		SysName:       existing.SysName,
		SysDescr:      existing.SysDescr,
		SysObjectID:   existing.SysObjectID,
		HardwareModel: existing.HardwareModel,
		OSVersion:     existing.OSVersion,
		Vendor:        existing.Vendor,
		DeviceType:    existing.DeviceType,
		Interfaces: []domain.Interface{{
			IfIndex:     1,
			IfName:      "ether1",
			IfDescr:     "ether1",
			IfType:      6, // ethernetCsmacd
			Speed:       1000000000,
			AdminStatus: "up",
			OperStatus:  "up",
		}},
	}

	if _, err := svc.ApplyStaticDiscovery(deviceID, input); err != nil {
		t.Fatalf("ApplyStaticDiscovery(ifType=6): %v", err)
	}

	if got := deviceRepo.updateStaticCalls; got != 1 {
		t.Fatalf("expected 1 static discovery update when IfType changes 0 -> 6, got %d", got)
	}
	persisted, err := deviceRepo.GetByID(deviceID)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if len(persisted.Interfaces) != 1 || persisted.Interfaces[0].IfType != 6 {
		t.Fatalf("persisted interfaces = %+v, want single interface with IfType=6", persisted.Interfaces)
	}

	// Re-applying with identical IfType=6 should not trigger another DB update.
	if _, err := svc.ApplyStaticDiscovery(deviceID, input); err != nil {
		t.Fatalf("ApplyStaticDiscovery(repeat ifType=6): %v", err)
	}
	if got := deviceRepo.updateStaticCalls; got != 1 {
		t.Fatalf("expected no additional static discovery update when unchanged, got %d", got)
	}

	// Observing IfType=0 later (e.g. ifType walk omitted) must preserve existing IfType=6.
	input.Interfaces[0].IfType = 0
	if _, err := svc.ApplyStaticDiscovery(deviceID, input); err != nil {
		t.Fatalf("ApplyStaticDiscovery(ifType=0): %v", err)
	}
	persisted, err = deviceRepo.GetByID(deviceID)
	if err != nil {
		t.Fatalf("GetByID after zero ifType: %v", err)
	}
	if persisted.Interfaces[0].IfType != 6 {
		t.Fatalf("persisted IfType = %d, want preserved 6", persisted.Interfaces[0].IfType)
	}
	if got := deviceRepo.updateStaticCalls; got != 1 {
		t.Fatalf("expected no static discovery update when observed IfType=0 preserves existing IfType=6, got %d", got)
	}
}
