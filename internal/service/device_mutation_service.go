package service

// This file defines device mutation service service behavior and domain orchestration rules.

import (
	"context"
	"fmt"
	"log"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/lollinoo/theia/internal/domain"
	"github.com/lollinoo/theia/internal/observability"
)

type deviceMutationService struct {
	parent          *DeviceService
	deviceRepo      domain.DeviceRepository
	linkRepo        domain.LinkRepository
	settingsRepo    domain.SettingsRepository
	discoverFunc    DiscoverFunc
	pollRescheduler *pollRescheduler
	runtimeResetter *runtimeResetter
	now             func() time.Time
	probeWg         *sync.WaitGroup
}

func newDeviceMutationService(parent *DeviceService) *deviceMutationService {
	return &deviceMutationService{
		parent:          parent,
		deviceRepo:      parent.deviceRepo,
		linkRepo:        parent.linkRepo,
		settingsRepo:    parent.settingsRepo,
		discoverFunc:    parent.discoverFunc,
		pollRescheduler: &parent.pollRescheduler,
		runtimeResetter: &parent.runtimeResetter,
		now:             parent.now,
		probeWg:         &parent.probeWg,
	}
}

func (m *deviceMutationService) AddDevice(
	ctx context.Context,
	ip, hostname string,
	deviceType domain.DeviceType,
	creds domain.SNMPCredentials,
	tags map[string]string,
	vendor string,
	metricsSource domain.MetricsSource,
	prometheusLabelName string,
	prometheusLabelValue string,
	topologyDiscoveryMode domain.TopologyDiscoveryMode,
	areaIDs []uuid.UUID,
	probePorts []int,
	addresses []domain.DeviceAddress,
	notes ...*string,
) (*domain.Device, error) {
	var deviceNotes *string
	if len(notes) > 0 {
		deviceNotes = notes[0]
	}

	return m.AddDeviceWithInput(ctx, DeviceDraftInput{
		IP:                    ip,
		Hostname:              hostname,
		DeviceType:            deviceType,
		SNMPCredentials:       creds,
		Tags:                  tags,
		Vendor:                vendor,
		MetricsSource:         metricsSource,
		PrometheusLabelName:   prometheusLabelName,
		PrometheusLabelValue:  prometheusLabelValue,
		TopologyDiscoveryMode: topologyDiscoveryMode,
		AreaIDs:               areaIDs,
		ProbePorts:            probePorts,
		Addresses:             addresses,
		Notes:                 deviceNotes,
	})
}

func (m *deviceMutationService) AddDeviceWithInput(ctx context.Context, input DeviceDraftInput) (*domain.Device, error) {
	_ = ctx
	if err := m.parent.lifecycleErr(); err != nil {
		return nil, err
	}

	device, err := m.parent.BuildDeviceDraft(input)
	if err != nil {
		return nil, err
	}
	if err := m.ensureNoDeviceAddressConflicts(*device, uuid.Nil); err != nil {
		return nil, err
	}

	m.parent.populateEffectiveTopologyDiscoveryMode(device)
	if err := m.deviceRepo.Create(device); err != nil {
		return nil, fmt.Errorf("creating device: %w", err)
	}

	if device.DeviceType == domain.DeviceTypeVirtual {
		return device, nil
	}

	if m.parent.bootstrapScheduler != nil &&
		device.TopologyBootstrapState == domain.TopologyBootstrapStatePending &&
		strings.TrimSpace(device.IP) != "" &&
		device.MetricsSource != domain.MetricsSourcePrometheus &&
		device.MetricsSource != domain.MetricsSourceNone &&
		m.parent.bootstrapScheduler.ScheduleBootstrap(*device, m.now().UTC()) {
		return device, nil
	}

	m.parent.startLifecycleProbe(device)

	return device, nil
}

// UpdateDevice updates device data through the service orchestration.
type configurationDeviceRepository interface {
	GetDeviceForUpdate(uuid.UUID) (*domain.Device, error)
	UpdateConfiguration(*domain.Device, domain.DeviceConfigurationFields) error
}

func (m *deviceMutationService) UpdateDevice(ctx context.Context, id uuid.UUID, update DeviceUpdate) error {
	load := m.deviceRepo.GetByID
	configuration, targeted := m.deviceRepo.(configurationDeviceRepository)
	if targeted {
		load = configuration.GetDeviceForUpdate
	}
	device, err := load(id)
	if err != nil {
		return fmt.Errorf("getting device: %w", err)
	}
	previousIP := device.IP
	previousStatus, previousMetricsSource := device.Status, device.MetricsSource
	previousAddresses := append([]domain.DeviceAddress(nil), device.Addresses...)
	previousProbePorts := append([]int(nil), device.ProbePorts...)
	previousOverride := clonePollIntervalOverride(device.PollIntervalOverride)
	previousPollingEnabled := domain.DevicePollingEnabled(*device)
	defaultTopologyMode := m.parent.defaultTopologyDiscoveryMode()
	previousConfiguredMode := domain.NormalizeTopologyDiscoveryMode(device.TopologyDiscoveryMode, domain.TopologyDiscoveryModeInherit)
	previousEffectiveMode := domain.ResolveTopologyDiscoveryMode(device, defaultTopologyMode)
	previousBootstrapState := domain.NormalizeTopologyBootstrapState(device.TopologyBootstrapState)
	shouldTriggerTopologyProbe := false

	if update.Hostname != nil {
		device.Hostname = *update.Hostname
	}
	if update.IP != nil {
		device.IP = *update.IP
		if strings.TrimSpace(*update.IP) == "" && update.Addresses == nil {
			device.Addresses = nil
		}
	}
	if update.Addresses != nil {
		device.Addresses = append([]domain.DeviceAddress(nil), (*update.Addresses)...)
	}
	if update.ProbePorts != nil {
		probePorts, err := domain.NormalizeProbePorts(*update.ProbePorts)
		if err != nil {
			return err
		}
		device.ProbePorts = probePorts
	}
	if update.Notes != nil {
		device.Notes = domain.NormalizeDeviceNotes(*update.Notes)
	}
	if update.Tags != nil {
		device.Tags = *update.Tags
	}
	if update.SNMPCredentials != nil {
		device.SNMPCredentials = *update.SNMPCredentials
	}
	if update.Vendor != nil {
		device.Vendor = *update.Vendor
	}
	if update.MetricsSource != nil {
		device.MetricsSource = *update.MetricsSource
	}
	if update.PrometheusLabelName != nil {
		device.PrometheusLabelName = *update.PrometheusLabelName
	}
	if update.PrometheusLabelValue != nil {
		device.PrometheusLabelValue = *update.PrometheusLabelValue
	}
	if update.DynamicInterfacesEnabled != nil {
		if *update.DynamicInterfacesEnabled == nil {
			device.DynamicInterfacesEnabled = nil
		} else {
			v := **update.DynamicInterfacesEnabled
			device.DynamicInterfacesEnabled = &v
		}
	}
	if update.DynamicInterfaceRegex != nil {
		device.DynamicInterfaceRegex = strings.TrimSpace(*update.DynamicInterfaceRegex)
	}
	if update.MaxInterfaceSeries != nil {
		device.MaxInterfaceSeries = *update.MaxInterfaceSeries
	}
	if update.TopologyDiscoveryMode != nil {
		device.TopologyDiscoveryMode = *update.TopologyDiscoveryMode
		if device.TopologyDiscoveryMode == "" {
			device.TopologyDiscoveryMode = domain.TopologyDiscoveryModeInherit
		}
		if device.TopologyDiscoveryMode == domain.TopologyDiscoveryModeBootstrapOnce {
			device.TopologyBootstrapState = domain.TopologyBootstrapStatePending
		}

		newConfiguredMode := domain.NormalizeTopologyDiscoveryMode(device.TopologyDiscoveryMode, domain.TopologyDiscoveryModeInherit)
		newEffectiveMode := domain.ResolveTopologyDiscoveryMode(device, defaultTopologyMode)
		newBootstrapState := domain.NormalizeTopologyBootstrapState(device.TopologyBootstrapState)
		discoveryModeChanged :=
			newConfiguredMode != previousConfiguredMode ||
				newEffectiveMode != previousEffectiveMode ||
				newBootstrapState != previousBootstrapState
		if discoveryModeChanged &&
			newEffectiveMode != domain.TopologyDiscoveryModeOff &&
			strings.TrimSpace(device.IP) != "" &&
			device.DeviceType != domain.DeviceTypeVirtual &&
			device.MetricsSource != domain.MetricsSourcePrometheus &&
			device.MetricsSource != domain.MetricsSourceNone {
			shouldTriggerTopologyProbe = true
		}
	}
	if update.PollIntervalOverride != nil {
		device.PollIntervalOverride = *update.PollIntervalOverride
	}
	if update.PollingEnabled != nil {
		device.PollingEnabled = update.PollingEnabled
	}
	if update.AreaIDs != nil {
		device.AreaIDs = *update.AreaIDs
	}
	domain.NormalizeDevicePollingEnabled(device)
	domain.NormalizeVirtualDevice(device)
	domain.NormalizeDeviceAddresses(device)
	if !targeted || update.IP != nil || update.Addresses != nil {
		if err := m.ensureNoDeviceAddressConflicts(*device, device.ID); err != nil {
			return err
		}
	}

	persist := m.deviceRepo.Update
	if targeted {
		fields := domain.DeviceConfigurationFields{
			Hostname: update.Hostname != nil, IP: update.IP != nil || update.Addresses != nil,
			Addresses: update.IP != nil || update.Addresses != nil, ProbePorts: update.ProbePorts != nil,
			Notes: update.Notes != nil, Tags: update.Tags != nil, SNMPCredentials: update.SNMPCredentials != nil,
			Vendor: update.Vendor != nil, MetricsSource: update.MetricsSource != nil || device.MetricsSource != previousMetricsSource,
			PrometheusLabelName: update.PrometheusLabelName != nil, PrometheusLabelValue: update.PrometheusLabelValue != nil,
			DynamicInterfacesEnabled: update.DynamicInterfacesEnabled != nil,
			DynamicInterfaceRegex:    update.DynamicInterfaceRegex != nil,
			MaxInterfaceSeries:       update.MaxInterfaceSeries != nil,
			TopologyDiscoveryMode:    update.TopologyDiscoveryMode != nil,
			TopologyBootstrapState: update.TopologyDiscoveryMode != nil || device.TopologyBootstrapState != previousBootstrapState,
			PollingEnabled:         update.PollingEnabled != nil, PollIntervalOverride: update.PollIntervalOverride != nil,
			AreaIDs: update.AreaIDs != nil, Status: device.Status != previousStatus,
		}
		persist = func(device *domain.Device) error { return configuration.UpdateConfiguration(device, fields) }
	}
	if err := persist(device); err != nil {
		return err
	}

	changedAt := m.now().UTC()
	ipChanged := update.IP != nil && previousIP != device.IP
	probePortsChanged := !slices.Equal(previousProbePorts, device.ProbePorts)
	addressesChanged := update.Addresses != nil && !domain.DeviceAddressesEqual(previousAddresses, device.Addresses)
	if ipChanged || addressesChanged || probePortsChanged {
		if resetter := *m.runtimeResetter; resetter != nil {
			resetter.ResetDeviceRuntime(device.ID)
		}
	}

	if rescheduler := *m.pollRescheduler; rescheduler != nil {
		needsReconcile := update.PollingEnabled != nil && previousPollingEnabled != domain.DevicePollingEnabled(*device)
		if probePortsChanged {
			needsReconcile = true
		}
		if needsReconcile {
			rescheduler.ReconcileDeviceTasks(*device, changedAt)
		}
		pollIntervalChanged := update.PollIntervalOverride != nil && !pollIntervalOverridesEqual(previousOverride, device.PollIntervalOverride)
		if (ipChanged || addressesChanged || pollIntervalChanged || probePortsChanged) &&
			domain.DevicePollingEnabled(*device) {
			rescheduler.ReduePerformanceTask(*device, changedAt)
			rescheduler.RedueEssentialTask(*device, changedAt)
		}
	}

	if !shouldTriggerTopologyProbe {
		return nil
	}
	return m.parent.ReprobeDevice(ctx, id)
}

func (m *deviceMutationService) ensureNoPhysicalVirtualIPConflict(candidate domain.Device, excludeID uuid.UUID) error {
	address := strings.TrimSpace(candidate.IP)
	if address == "" {
		return nil
	}

	conflict, err := m.deviceRepo.FindPhysicalVirtualIPConflict(address, candidate.DeviceType, excludeID)
	if err != nil {
		return fmt.Errorf("checking device IP conflict: %w", err)
	}
	if conflict != nil {
		return fmt.Errorf("device IP conflict: %s is already used by a %s device", address, conflict.DeviceType)
	}
	return nil
}

func (m *deviceMutationService) ensureNoDeviceAddressConflicts(candidate domain.Device, excludeID uuid.UUID) error {
	if err := m.ensureNoPhysicalVirtualIPConflict(candidate, excludeID); err != nil {
		return err
	}

	seen := make(map[string]struct{}, len(candidate.Addresses)+1)
	for _, address := range domain.DeviceAddressValues(candidate) {
		normalized := domain.NormalizeDeviceAddressValue(address)
		if normalized == "" {
			continue
		}
		if _, exists := seen[normalized]; exists {
			continue
		}
		seen[normalized] = struct{}{}

		conflict, err := m.deviceRepo.FindAddressConflict(address, candidate.DeviceType, excludeID)
		if err != nil {
			return fmt.Errorf("checking device address conflict: %w", err)
		}
		if conflict != nil {
			return fmt.Errorf("device address conflict: %s is already used by device %s", strings.TrimSpace(address), conflict.ID)
		}
	}
	return nil
}

func initialPollIntervalOverride(settingsRepo domain.SettingsRepository, deviceType domain.DeviceType) *int {
	if deviceType == domain.DeviceTypeVirtual {
		return nil
	}
	seconds := configuredPollingIntervalSeconds(settingsRepo)
	return &seconds
}

func configuredPollingIntervalSeconds(settingsRepo domain.SettingsRepository) int {
	const fallback = 60
	if settingsRepo == nil {
		return fallback
	}
	value, err := settingsRepo.Get(domain.SettingPollingInterval)
	if err != nil {
		return fallback
	}
	seconds, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil || seconds <= 0 {
		return fallback
	}
	return seconds
}

// DeleteDevice deletes device data through the service orchestration.
func (m *deviceMutationService) DeleteDevice(ctx context.Context, id uuid.UUID) error {
	_ = ctx
	links, err := m.linkRepo.GetByDeviceID(id)
	if err != nil {
		return fmt.Errorf("getting links for device: %w", err)
	}
	for _, link := range links {
		if err := m.linkRepo.Delete(link.ID); err != nil {
			log.Printf("Warning: failed to delete link %s: %v", link.ID, err)
		}
	}

	if err := m.deviceRepo.Delete(id); err != nil {
		return err
	}
	observability.Default().ForgetDevice(id)
	if resetter := *m.runtimeResetter; resetter != nil {
		resetter.ResetDeviceRuntime(id)
	}
	return nil
}

// GetDevice retrieves device data from the service orchestration.
func (m *deviceMutationService) GetDevice(ctx context.Context, id uuid.UUID) (*domain.Device, error) {
	_ = ctx
	device, err := m.deviceRepo.GetByID(id)
	if err != nil {
		return nil, err
	}
	domain.NormalizeDevicePollingEnabled(device)
	domain.NormalizeVirtualDevice(device)
	m.parent.populateEffectiveTopologyDiscoveryMode(device)
	return device, nil
}

// GetAllDevices retrieves all devices data from the service orchestration.
func (m *deviceMutationService) GetAllDevices(ctx context.Context) ([]domain.Device, error) {
	_ = ctx
	devices, err := m.deviceRepo.GetAll()
	if err != nil {
		return nil, err
	}
	m.normalizeTopologyDevices(devices)
	return devices, nil
}

type orphanDeviceRepository interface {
	GetOrphans() ([]domain.Device, error)
}

// GetOrphanDevices retrieves orphan devices data from the service orchestration.
func (m *deviceMutationService) GetOrphanDevices(ctx context.Context) ([]domain.Device, error) {
	_ = ctx
	orphanRepo, ok := m.deviceRepo.(orphanDeviceRepository)
	if !ok {
		return nil, fmt.Errorf("device repository does not support orphan device listing")
	}
	devices, err := orphanRepo.GetOrphans()
	if err != nil {
		return nil, err
	}
	m.normalizeTopologyDevices(devices)
	return devices, nil
}

// GetDevicesByIDs retrieves devices by ids data from the service orchestration.
func (m *deviceMutationService) GetDevicesByIDs(ctx context.Context, ids []uuid.UUID) ([]domain.Device, error) {
	_ = ctx
	if len(ids) == 0 {
		return []domain.Device{}, nil
	}

	type deviceBatchRepository interface {
		GetByIDs([]uuid.UUID) ([]domain.Device, error)
	}

	batchRepo, ok := m.deviceRepo.(deviceBatchRepository)
	var devices []domain.Device
	var err error
	if ok {
		devices, err = batchRepo.GetByIDs(ids)
	} else {
		devices, err = m.deviceRepo.GetAll()
		if err == nil {
			requested := make(map[uuid.UUID]struct{}, len(ids))
			for _, id := range ids {
				requested[id] = struct{}{}
			}
			filtered := devices[:0]
			for _, device := range devices {
				if _, include := requested[device.ID]; include {
					filtered = append(filtered, device)
				}
			}
			devices = filtered
		}
	}
	if err != nil {
		return nil, err
	}

	m.normalizeTopologyDevices(devices)
	return devices, nil
}

// GetTopologyDevicesByIDs retrieves topology devices by ids data from the service orchestration.
func (m *deviceMutationService) GetTopologyDevicesByIDs(ctx context.Context, ids []uuid.UUID) ([]domain.Device, error) {
	_ = ctx
	if len(ids) == 0 {
		return []domain.Device{}, nil
	}

	type topologyDeviceBatchRepository interface {
		GetByIDsForTopology([]uuid.UUID) ([]domain.Device, error)
	}

	if topologyRepo, ok := m.deviceRepo.(topologyDeviceBatchRepository); ok {
		devices, err := topologyRepo.GetByIDsForTopology(ids)
		if err != nil {
			return nil, err
		}
		m.normalizeTopologyDevices(devices)
		return devices, nil
	}

	devices, err := m.GetDevicesByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	for i := range devices {
		devices[i].SNMPCredentials = domain.SNMPCredentials{}
	}
	return devices, nil
}

func (m *deviceMutationService) normalizeTopologyDevices(devices []domain.Device) {
	if len(devices) == 0 {
		return
	}
	defaultMode := m.parent.defaultTopologyDiscoveryMode()
	for i := range devices {
		domain.NormalizeDevicePollingEnabled(&devices[i])
		domain.NormalizeVirtualDevice(&devices[i])
		m.parent.populateEffectiveTopologyDiscoveryModeWithDefault(&devices[i], defaultMode)
	}
}
