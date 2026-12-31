package service

// This file defines static persistence service behavior and domain orchestration rules.

import (
	"fmt"
	"log"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/lollinoo/theia/internal/domain"
	"github.com/lollinoo/theia/internal/observability"
	"github.com/lollinoo/theia/internal/snmp"
	"github.com/lollinoo/theia/internal/topology"
)

// StaticDiscoveryInput represents static discovery input data used by the service orchestration.
type StaticDiscoveryInput struct {
	SysName                     string
	SysDescr                    string
	SysObjectID                 string
	HardwareModel               string
	OSVersion                   string
	Vendor                      string
	DeviceType                  domain.DeviceType
	Interfaces                  []domain.Interface
	Neighbors                   []snmp.NeighborInfo
	NeighborDiscoveryProtocols  []domain.DiscoveryProtocol
	NeighborDiscoveryFailures   []snmp.NeighborDiscoveryFailure
	SkipTopologyMaterialization bool
	// DeferTopologyMaterialization records fresh observations without creating
	// canonical links so a later map-scoped reconciliation can enforce ownership.
	DeferTopologyMaterialization bool
}

// StaticPersistenceResult represents static persistence result data used by the service orchestration.
type StaticPersistenceResult struct {
	TopologyChanged      bool
	TopologyMaterialized bool
	LinksCreated         int
	UnresolvedNeighbors  int
	DeviceResults        map[uuid.UUID]StaticTopologyDeviceResult
}

// StaticTopologyDeviceResult is the final map-scoped topology summary for one probed device.
type StaticTopologyDeviceResult struct {
	LinksCreated        int
	UnresolvedNeighbors int
}

type linkUpsertReporter interface {
	UpsertDetailed(link *domain.Link) (domain.LinkUpsertResult, error)
}

type staticDiscoveryDeviceRepository interface {
	GetByIDsForTopology([]uuid.UUID) ([]domain.Device, error)
	UpdateStaticDiscovery(*domain.Device) error
}

// topologyDiscoveryBatchStore commits observation and unresolved-neighbor changes together.
type topologyDiscoveryBatchStore interface {
	UpsertDiscoveryObservations([]topology.Observation) error
}

// ReconcileStoredTopology resolves discovery observations against the supplied
// map-scoped devices and materializes links only when both endpoints belong to
// that scope. It never creates devices for unknown neighbors.
func (s *DeviceService) ReconcileStoredTopology(deviceIDs []uuid.UUID) (StaticPersistenceResult, error) {
	return s.ReconcileStoredTopologyForImport(deviceIDs, deviceIDs)
}

// ReconcileStoredTopologyForImport resolves observations emitted by imported devices against the
// complete destination-map scope. Existing map devices may be link targets, but unrelated stored
// observations are not materialized or reported as part of this one-time import.
func (s *DeviceService) ReconcileStoredTopologyForImport(
	scopeDeviceIDs []uuid.UUID,
	importedDeviceIDs []uuid.UUID,
) (StaticPersistenceResult, error) {
	result := StaticPersistenceResult{
		TopologyMaterialized: true,
		DeviceResults:        make(map[uuid.UUID]StaticTopologyDeviceResult),
	}
	if s == nil || s.topologyStore == nil || len(scopeDeviceIDs) == 0 || len(importedDeviceIDs) == 0 {
		return result, nil
	}

	devices, err := s.topologyDevicesByIDs(scopeDeviceIDs)
	if err != nil {
		return StaticPersistenceResult{}, fmt.Errorf("loading topology reconciliation scope: %w", err)
	}
	allowed := make(map[uuid.UUID]struct{}, len(devices))
	identities := make(map[string]uuid.UUID, len(devices)*3)
	ambiguous := make(map[string]struct{})
	for _, device := range devices {
		allowed[device.ID] = struct{}{}
		for _, identity := range []string{device.SysName, device.Hostname, device.IP} {
			normalized := topology.NormalizeRemoteIdentity(identity)
			if normalized == "" {
				continue
			}
			if existing, ok := identities[normalized]; ok && existing != device.ID {
				delete(identities, normalized)
				ambiguous[normalized] = struct{}{}
				continue
			}
			if _, duplicate := ambiguous[normalized]; !duplicate {
				identities[normalized] = device.ID
			}
		}
	}
	imported := make(map[uuid.UUID]struct{}, len(importedDeviceIDs))
	for _, deviceID := range importedDeviceIDs {
		if _, inScope := allowed[deviceID]; !inScope {
			continue
		}
		imported[deviceID] = struct{}{}
		result.DeviceResults[deviceID] = StaticTopologyDeviceResult{}
	}
	if len(imported) == 0 {
		return result, nil
	}

	observations, err := s.topologyStore.ListObservationsForDevices(importedDeviceIDs)
	if err != nil {
		return StaticPersistenceResult{}, fmt.Errorf("listing stored topology observations: %w", err)
	}
	scopedSupportObservations := make([]topology.Observation, 0, len(observations))
	for _, observation := range observations {
		if _, localInScope := allowed[observation.LocalDeviceID]; !localInScope {
			continue
		}
		support := observation
		if support.RemoteDeviceID == uuid.Nil {
			remoteID, matched := identities[topology.NormalizeRemoteIdentity(support.RemoteIdentity)]
			if !matched || remoteID == support.LocalDeviceID {
				continue
			}
			support.RemoteDeviceID = remoteID
			support.SelfNeighbor = false
		}
		if _, remoteInScope := allowed[support.RemoteDeviceID]; !remoteInScope {
			continue
		}
		scopedSupportObservations = append(scopedSupportObservations, support)
	}
	cleanupObservationsByDevice := make(map[uuid.UUID][]topology.Observation, len(imported))
	for _, observation := range scopedSupportObservations {
		if _, localImported := imported[observation.LocalDeviceID]; localImported {
			cleanupObservationsByDevice[observation.LocalDeviceID] = append(
				cleanupObservationsByDevice[observation.LocalDeviceID],
				observation,
			)
		}
		if _, remoteImported := imported[observation.RemoteDeviceID]; remoteImported {
			cleanupObservationsByDevice[observation.RemoteDeviceID] = append(
				cleanupObservationsByDevice[observation.RemoteDeviceID],
				observation,
			)
		}
	}
	for _, observation := range observations {
		if _, localImported := imported[observation.LocalDeviceID]; localImported && observation.RemoteDeviceID == uuid.Nil {
			cleanupObservationsByDevice[observation.LocalDeviceID] = append(
				cleanupObservationsByDevice[observation.LocalDeviceID],
				observation,
			)
		}
	}

	now := time.Now().UTC()
	materializable := make([]topology.Observation, 0, len(observations))
	batchStore, batched := s.topologyStore.(topologyDiscoveryBatchStore)
	resolvedObservations := make([]topology.Observation, 0)

	for index := range observations {
		observation := &observations[index]
		if _, ok := imported[observation.LocalDeviceID]; !ok {
			continue
		}

		if observation.RemoteDeviceID == uuid.Nil {
			normalized := topology.NormalizeRemoteIdentity(observation.RemoteIdentity)
			remoteID, matched := identities[normalized]
			if !matched || remoteID == observation.LocalDeviceID {
				result.UnresolvedNeighbors++
				deviceResult := result.DeviceResults[observation.LocalDeviceID]
				deviceResult.UnresolvedNeighbors++
				result.DeviceResults[observation.LocalDeviceID] = deviceResult
				continue
			}
			observation.RemoteDeviceID = remoteID
			observation.SelfNeighbor = false
			observation.LastObservedAt = now
			if batched {
				resolvedObservations = append(resolvedObservations, *observation)
			} else {
				if err := s.topologyStore.UpsertObservation(observation); err != nil {
					return StaticPersistenceResult{}, fmt.Errorf("updating resolved topology observation: %w", err)
				}
				if err := s.topologyStore.ResolveUnresolvedNeighbor(
					observation.LocalDeviceID,
					observation.RemoteIdentity,
					observation.Protocol,
					now,
				); err != nil {
					return StaticPersistenceResult{}, fmt.Errorf("resolving stored topology neighbor: %w", err)
				}
			}
		}

		if _, ok := allowed[observation.RemoteDeviceID]; !ok {
			result.UnresolvedNeighbors++
			deviceResult := result.DeviceResults[observation.LocalDeviceID]
			deviceResult.UnresolvedNeighbors++
			result.DeviceResults[observation.LocalDeviceID] = deviceResult
			continue
		}
		materializable = append(materializable, *observation)
	}

	if batched && len(resolvedObservations) > 0 {
		if err := batchStore.UpsertDiscoveryObservations(resolvedObservations); err != nil {
			return StaticPersistenceResult{}, fmt.Errorf("updating resolved topology observations: %w", err)
		}
	}

	applied, err := topology.ApplyObservations(
		materializableTopologyObservations(materializable),
		linkWriterAdapter{repo: s.linkRepo},
	)
	if err != nil {
		return StaticPersistenceResult{}, fmt.Errorf("materializing reconciled topology links: %w", err)
	}
	result.TopologyChanged = applied.TopologyChanged
	countedLinks := make(map[string]struct{}, len(applied.Events))
	for _, event := range applied.Events {
		if _, ok := imported[event.Link.SourceDeviceID]; !ok {
			continue
		}
		linkKey := event.Link.ID.String()
		if event.Link.ID == uuid.Nil {
			linkKey = physicalLinkKey(event.Link)
		}
		if _, counted := countedLinks[linkKey]; counted {
			continue
		}
		countedLinks[linkKey] = struct{}{}
		deviceResult := result.DeviceResults[event.Link.SourceDeviceID]
		deviceResult.LinksCreated++
		result.DeviceResults[event.Link.SourceDeviceID] = deviceResult
		result.LinksCreated++
	}
	importedIDs := make([]uuid.UUID, 0, len(imported))
	for deviceID := range imported {
		importedIDs = append(importedIDs, deviceID)
	}
	sort.Slice(importedIDs, func(i, j int) bool {
		return importedIDs[i].String() < importedIDs[j].String()
	})
	for _, deviceID := range importedIDs {
		cleanupObservations := cleanupObservationsByDevice[deviceID]
		reconciledProtocols := pruneSafeNeighborDiscoveryProtocols(
			[]domain.DiscoveryProtocol{domain.DiscoveryProtocolLLDP, domain.DiscoveryProtocolCDP},
			cleanupObservations,
		)
		deleted, deleteErr := s.deleteStaleAutoDiscoveredLinks(
			deviceID,
			reconciledProtocols,
			applied.Events,
			cleanupObservations,
		)
		if deleteErr != nil {
			return StaticPersistenceResult{}, deleteErr
		}
		if deleted > 0 {
			result.TopologyChanged = true
		}
	}
	if result.TopologyChanged {
		s.NotifyTopologyChanged()
	}
	return result, nil
}

func (s *DeviceService) topologyDevicesByIDs(deviceIDs []uuid.UUID) ([]domain.Device, error) {
	if repo, ok := s.deviceRepo.(staticDiscoveryDeviceRepository); ok {
		return repo.GetByIDsForTopology(deviceIDs)
	}

	devices := make([]domain.Device, 0, len(deviceIDs))
	for _, deviceID := range deviceIDs {
		device, err := s.deviceRepo.GetByID(deviceID)
		if err != nil {
			return nil, err
		}
		if device != nil {
			devices = append(devices, *device)
		}
	}
	return devices, nil
}

func (s *DeviceService) ApplyStaticDiscovery(deviceID uuid.UUID, input StaticDiscoveryInput) (result StaticPersistenceResult, err error) {
	fresh, staticRepo, err := s.getDeviceForStaticDiscovery(deviceID)
	if err != nil {
		return StaticPersistenceResult{}, fmt.Errorf("re-fetch device: %w", err)
	}
	previousStatic := cloneStaticPersistenceDevice(*fresh)

	mergedInterfaces := mergeStaticInterfaces(fresh.Interfaces, input.Interfaces)
	interfaceChanged := staticInterfaceSetChanged(fresh.Interfaces, mergedInterfaces)

	fresh.SysName = input.SysName
	if shouldPromoteDiscoveredHostname(fresh.Hostname, fresh.IP, input.SysName) {
		fresh.Hostname = strings.TrimSpace(input.SysName)
	}
	fresh.SysDescr = input.SysDescr
	fresh.SysObjectID = input.SysObjectID
	fresh.HardwareModel = input.HardwareModel
	if input.OSVersion != "" {
		fresh.OSVersion = input.OSVersion
	}
	if fresh.Vendor == "" || fresh.Vendor == "default" {
		fresh.Vendor = input.Vendor
	}
	fresh.DeviceType = input.DeviceType
	fresh.Interfaces = mergedInterfaces
	if fresh.PollIntervalOverride == nil {
		fresh.PollClass = domain.ClassifyPollClass(fresh.DeviceType)
	}

	if staticPersistenceDeviceChanged(previousStatic, *fresh) {
		if err := s.updateStaticDiscoveryDevice(staticRepo, fresh); err != nil {
			return StaticPersistenceResult{}, fmt.Errorf("update device: %w", err)
		}
	}

	neighbors := dedupePreferredDiscoveredNeighbors(input.Neighbors)
	observability.Default().SetDiscoveryNeighborCounts(fresh.ID, countNeighborsByProtocol(neighbors))

	result = StaticPersistenceResult{TopologyChanged: interfaceChanged}
	unknownNeighbors := make(map[unknownNeighborKey]int)
	unknownByProtocol := make(map[domain.DiscoveryProtocol]int)
	if s.topologyStore != nil {
		if !input.SkipTopologyMaterialization {
			startedAt := time.Now()
			materialized, currentUnknowns, currentTotals, materializeErr := s.applyDiscoveryViaObservationStore(
				*fresh,
				neighbors,
				input.NeighborDiscoveryProtocols,
				input.NeighborDiscoveryFailures,
				!input.DeferTopologyMaterialization,
			)
			observability.Default().ObserveTopologyMaterialization(time.Since(startedAt), materializeErr == nil)
			if materializeErr != nil {
				return StaticPersistenceResult{}, materializeErr
			}
			result.TopologyChanged = result.TopologyChanged || materialized.TopologyChanged
			result.TopologyMaterialized = materialized.TopologyMaterialized
			result.LinksCreated += materialized.LinksCreated
			result.UnresolvedNeighbors = materialized.UnresolvedNeighbors
			unknownNeighbors = currentUnknowns
			unknownByProtocol = currentTotals
		}
	} else {
		startedAt := time.Now()
		result.TopologyMaterialized = true
		for _, neighbor := range neighbors {
			normalizedIdentity := discoveredNeighborRemoteIdentity(neighbor)
			if normalizedIdentity == "" {
				continue
			}

			var remoteDevice *domain.Device
			if strings.TrimSpace(neighbor.RemoteSysName) != "" {
				var lookupErr error
				remoteDevice, lookupErr = s.deviceRepo.GetBySysName(neighbor.RemoteSysName)
				if lookupErr != nil {
					log.Printf("Error looking up neighbor %s: %v", neighbor.RemoteSysName, lookupErr)
					continue
				}
			}
			if remoteDevice == nil {
				unknownNeighbors[unknownNeighborKey{
					RemoteIdentity: unknownNeighborIdentity(neighbor, normalizedIdentity),
					Protocol:       neighbor.Protocol,
				}]++
				unknownByProtocol[neighbor.Protocol]++
				continue
			}

			link := &domain.Link{
				SourceDeviceID:    fresh.ID,
				SourceIfName:      neighbor.LocalIfName,
				TargetDeviceID:    remoteDevice.ID,
				TargetIfName:      neighbor.RemotePortID,
				DiscoveryProtocol: neighbor.Protocol,
			}
			upsertResult, upsertErr := upsertLinkDetailed(s.linkRepo, link)
			if upsertErr != nil {
				log.Printf("Failed to upsert link %s:%s <-> %s:%s: %v",
					fresh.SysName, neighbor.LocalIfName,
					neighbor.RemoteSysName, neighbor.RemotePortID, upsertErr)
				continue
			}
			if upsertResult.Created {
				result.LinksCreated++
			}
			if upsertResult.Changed {
				result.TopologyChanged = true
			}
			if shouldLogAutoLink(upsertResult, fresh.ID == remoteDevice.ID) {
				log.Printf("Auto-linked %s:%s <-> %s:%s via %s (%s)",
					fresh.SysName, neighbor.LocalIfName,
					neighbor.RemoteSysName, neighbor.RemotePortID,
					string(neighbor.Protocol), upsertResult.Kind)
			}
		}
		observability.Default().ObserveTopologyMaterialization(time.Since(startedAt), true)
	}
	logUnknownNeighborSummary(fresh.ID, fresh.SysName, unknownNeighbors, unknownByProtocol)
	if result.UnresolvedNeighbors == 0 {
		result.UnresolvedNeighbors = countUnknownNeighbors(unknownNeighbors)
	}
	if domain.ResolveTopologyDiscoveryMode(fresh, s.defaultTopologyDiscoveryMode()) != domain.TopologyDiscoveryModeOff {
		s.syncTopologyDiscoveryMetadata(fresh.ID, len(neighbors), false, snmp.HasCriticalNeighborDiscoveryFailure(input.NeighborDiscoveryFailures))
	}
	s.reconcileResolvedBootstrapPeers(fresh.ID)

	return result, nil
}

func (s *DeviceService) getDeviceForStaticDiscovery(deviceID uuid.UUID) (*domain.Device, staticDiscoveryDeviceRepository, error) {
	if repo, ok := s.deviceRepo.(staticDiscoveryDeviceRepository); ok {
		devices, err := repo.GetByIDsForTopology([]uuid.UUID{deviceID})
		if err != nil {
			return nil, nil, err
		}
		if len(devices) == 0 {
			return nil, nil, fmt.Errorf("device not found: %s", deviceID)
		}
		return &devices[0], repo, nil
	}

	fresh, err := s.deviceRepo.GetByID(deviceID)
	if err != nil {
		return nil, nil, err
	}
	return fresh, nil, nil
}

func (s *DeviceService) updateStaticDiscoveryDevice(repo staticDiscoveryDeviceRepository, device *domain.Device) error {
	if repo != nil {
		return repo.UpdateStaticDiscovery(device)
	}
	return s.deviceRepo.Update(device)
}

func shouldPromoteDiscoveredHostname(currentHostname string, deviceIP string, discoveredSysName string) bool {
	discovered := strings.TrimSpace(discoveredSysName)
	if discovered == "" {
		return false
	}
	current := strings.TrimSpace(currentHostname)
	if current == "" {
		return true
	}
	return current == strings.TrimSpace(deviceIP)
}

func (s *DeviceService) applyDiscoveryViaObservationStore(
	fresh domain.Device,
	neighbors []snmp.NeighborInfo,
	attemptedProtocols []domain.DiscoveryProtocol,
	failures []snmp.NeighborDiscoveryFailure,
	materialize bool,
) (StaticPersistenceResult, map[unknownNeighborKey]int, map[domain.DiscoveryProtocol]int, error) {
	if s.topologyStore == nil {
		return StaticPersistenceResult{}, nil, nil, nil
	}

	now := time.Now().UTC()
	reconciledProtocols := reconciledNeighborDiscoveryProtocols(attemptedProtocols, neighbors, failures)
	affectedDeviceIDs := map[uuid.UUID]struct{}{
		fresh.ID: {},
	}
	unknownNeighbors := make(map[unknownNeighborKey]int)
	unknownByProtocol := make(map[domain.DiscoveryProtocol]int)
	currentObservations := make([]topology.Observation, 0, len(neighbors))

	identities := make(map[string]uuid.UUID)
	names := make([]string, 0, len(neighbors))
	seenNames := make(map[string]struct{})
	for _, neighbor := range neighbors {
		name := neighbor.RemoteSysName
		if strings.TrimSpace(name) == "" {
			continue
		}
		if _, ok := seenNames[name]; !ok {
			seenNames[name] = struct{}{}
			names = append(names, name)
		}
	}
	if lookup, ok := s.deviceRepo.(interface {
		LookupDeviceIDsBySysNames([]string) (map[string]uuid.UUID, error)
	}); ok {
		var err error
		identities, err = lookup.LookupDeviceIDsBySysNames(names)
		if err != nil {
			return StaticPersistenceResult{}, nil, nil, fmt.Errorf("looking up topology identities: %w", err)
		}
	} else {
		for _, name := range names {
			device, err := s.deviceRepo.GetBySysName(name)
			if err != nil {
				return StaticPersistenceResult{}, nil, nil, fmt.Errorf("looking up neighbor %s: %w", name, err)
			}
			if device != nil {
				identities[name] = device.ID
			}
		}
	}
	batchStore, batched := s.topologyStore.(topologyDiscoveryBatchStore)

	for _, neighbor := range neighbors {
		normalizedIdentity := discoveredNeighborRemoteIdentity(neighbor)
		if normalizedIdentity == "" {
			continue
		}

		var remoteDevice *domain.Device
		if id, ok := identities[neighbor.RemoteSysName]; ok {
			remoteDevice = &domain.Device{ID: id}
		}

		observation := &topology.Observation{
			LocalDeviceID:  fresh.ID,
			RemoteIdentity: normalizedIdentity,
			LocalPort:      neighbor.LocalIfName,
			RemotePort:     neighbor.RemotePortID,
			Protocol:       neighbor.Protocol,
			LastObservedAt: now,
			SelfNeighbor:   remoteDevice != nil && remoteDevice.ID == fresh.ID,
		}
		if remoteDevice != nil {
			observation.RemoteDeviceID = remoteDevice.ID
		}
		if !batched {
			if err := s.topologyStore.UpsertObservation(observation); err != nil {
				return StaticPersistenceResult{}, nil, nil, fmt.Errorf("upserting topology observation: %w", err)
			}
		}
		currentObservations = append(currentObservations, *observation)

		if remoteDevice == nil {
			unknownNeighbors[unknownNeighborKey{
				RemoteIdentity: unknownNeighborIdentity(neighbor, normalizedIdentity),
				Protocol:       neighbor.Protocol,
			}]++
			unknownByProtocol[neighbor.Protocol]++
			if !batched {
				if err := s.topologyStore.UpsertUnresolvedNeighbor(&topology.UnresolvedNeighbor{
					LocalDeviceID:   fresh.ID,
					RemoteIdentity:  normalizedIdentity,
					Protocol:        neighbor.Protocol,
					Occurrences:     1,
					LastObservedAt:  now,
					FirstObservedAt: now,
				}); err != nil {
					return StaticPersistenceResult{}, nil, nil, fmt.Errorf("upserting unresolved neighbor: %w", err)
				}
			}
			continue
		}

		affectedDeviceIDs[remoteDevice.ID] = struct{}{}
		if !batched {
			if err := s.topologyStore.ResolveUnresolvedNeighbor(fresh.ID, normalizedIdentity, neighbor.Protocol, now); err != nil {
				return StaticPersistenceResult{}, nil, nil, fmt.Errorf("resolving unresolved neighbor: %w", err)
			}
		}
	}

	if batched {
		if err := batchStore.UpsertDiscoveryObservations(currentObservations); err != nil {
			return StaticPersistenceResult{}, nil, nil, fmt.Errorf("upserting discovery observations: %w", err)
		}
	}

	pruneProtocols := pruneSafeNeighborDiscoveryProtocols(reconciledProtocols, currentObservations)

	prunedObservations := 0
	if len(pruneProtocols) > 0 {
		var pruneErr error
		prunedObservations, pruneErr = s.topologyStore.PruneLocalObservations(
			fresh.ID,
			pruneProtocols,
			currentObservations,
		)
		if pruneErr != nil {
			return StaticPersistenceResult{}, nil, nil, fmt.Errorf("pruning stale topology observations: %w", pruneErr)
		}
	}
	if !materialize {
		return StaticPersistenceResult{
			UnresolvedNeighbors: countUnknownNeighbors(unknownNeighbors),
		}, unknownNeighbors, unknownByProtocol, nil
	}

	deviceIDs := make([]uuid.UUID, 0, len(affectedDeviceIDs))
	for deviceID := range affectedDeviceIDs {
		deviceIDs = append(deviceIDs, deviceID)
	}

	observations, err := s.topologyStore.ListObservationsForDevices(deviceIDs)
	if err != nil {
		return StaticPersistenceResult{}, nil, nil, fmt.Errorf("listing topology observations: %w", err)
	}

	applied, err := topology.ApplyObservations(
		materializableTopologyObservations(observations),
		linkWriterAdapter{repo: s.linkRepo},
	)
	if err != nil {
		return StaticPersistenceResult{}, nil, nil, fmt.Errorf("materializing canonical links: %w", err)
	}

	deletedStaleLinks, err := s.deleteStaleAutoDiscoveredLinks(
		fresh.ID,
		pruneProtocols,
		applied.Events,
		currentObservations,
	)
	if err != nil {
		return StaticPersistenceResult{}, nil, nil, err
	}

	nameCache := map[uuid.UUID]string{
		fresh.ID: fresh.SysName,
	}
	for _, event := range applied.Events {
		if !shouldLogAutoLink(event.Result, event.Link.SourceDeviceID == event.Link.TargetDeviceID) {
			continue
		}
		sourceName := s.lookupDeviceLabel(event.Link.SourceDeviceID, nameCache)
		targetName := s.lookupDeviceLabel(event.Link.TargetDeviceID, nameCache)
		log.Printf("Auto-linked %s:%s <-> %s:%s via %s (%s)",
			sourceName, event.Link.SourceIfName,
			targetName, event.Link.TargetIfName,
			string(event.Link.DiscoveryProtocol), event.Result.Kind)
	}

	return StaticPersistenceResult{
		TopologyChanged:      applied.TopologyChanged || prunedObservations > 0 || deletedStaleLinks > 0,
		TopologyMaterialized: true,
		LinksCreated:         applied.LinksCreated,
		UnresolvedNeighbors:  countUnknownNeighbors(unknownNeighbors),
	}, unknownNeighbors, unknownByProtocol, nil
}

func reconciledNeighborDiscoveryProtocols(
	attemptedProtocols []domain.DiscoveryProtocol,
	neighbors []snmp.NeighborInfo,
	failures []snmp.NeighborDiscoveryFailure,
) []domain.DiscoveryProtocol {
	attempted := make(map[domain.DiscoveryProtocol]struct{})
	for _, protocol := range attemptedProtocols {
		if isReconcilableDiscoveryProtocol(protocol) {
			attempted[protocol] = struct{}{}
		}
	}
	if len(attempted) == 0 {
		for _, neighbor := range neighbors {
			if isReconcilableDiscoveryProtocol(neighbor.Protocol) {
				attempted[neighbor.Protocol] = struct{}{}
			}
		}
	}

	failed := make(map[domain.DiscoveryProtocol]struct{})
	for _, failure := range failures {
		if isReconcilableDiscoveryProtocol(failure.Protocol) {
			failed[failure.Protocol] = struct{}{}
		}
	}

	protocols := make([]domain.DiscoveryProtocol, 0, 2)
	for _, protocol := range []domain.DiscoveryProtocol{domain.DiscoveryProtocolLLDP, domain.DiscoveryProtocolCDP} {
		if _, ok := attempted[protocol]; !ok {
			continue
		}
		if _, ok := failed[protocol]; ok {
			continue
		}
		protocols = append(protocols, protocol)
	}
	return protocols
}

func pruneSafeNeighborDiscoveryProtocols(
	protocols []domain.DiscoveryProtocol,
	currentObservations []topology.Observation,
) []domain.DiscoveryProtocol {
	unsafe := make(map[domain.DiscoveryProtocol]struct{})
	for _, observation := range currentObservations {
		if !isAmbiguousResolvedDiscoveryObservation(observation) {
			continue
		}
		unsafe[observation.Protocol] = struct{}{}
	}
	if len(unsafe) == 0 {
		return protocols
	}

	filtered := make([]domain.DiscoveryProtocol, 0, len(protocols))
	for _, protocol := range protocols {
		if _, ok := unsafe[protocol]; ok {
			continue
		}
		filtered = append(filtered, protocol)
	}
	return filtered
}

func materializableTopologyObservations(observations []topology.Observation) []topology.Observation {
	filtered := make([]topology.Observation, 0, len(observations))
	for _, observation := range observations {
		if isAmbiguousResolvedDiscoveryObservation(observation) {
			continue
		}
		filtered = append(filtered, observation)
	}
	return filtered
}

func isAmbiguousResolvedDiscoveryObservation(observation topology.Observation) bool {
	return observation.RemoteDeviceID != uuid.Nil &&
		isReconcilableDiscoveryProtocol(observation.Protocol) &&
		strings.TrimSpace(observation.LocalPort) == "" &&
		strings.TrimSpace(observation.RemotePort) == ""
}

func isReconcilableDiscoveryProtocol(protocol domain.DiscoveryProtocol) bool {
	return protocol == domain.DiscoveryProtocolLLDP || protocol == domain.DiscoveryProtocolCDP
}

func (s *DeviceService) deleteStaleAutoDiscoveredLinks(
	localDeviceID uuid.UUID,
	reconciledProtocols []domain.DiscoveryProtocol,
	materializedEvents []topology.ApplyEvent,
	currentObservations []topology.Observation,
) (int, error) {
	if s.linkRepo == nil || len(reconciledProtocols) == 0 {
		return 0, nil
	}

	protocolSet := make(map[domain.DiscoveryProtocol]struct{}, len(reconciledProtocols))
	for _, protocol := range reconciledProtocols {
		if isReconcilableDiscoveryProtocol(protocol) {
			protocolSet[protocol] = struct{}{}
		}
	}
	if len(protocolSet) == 0 {
		return 0, nil
	}

	supportedLinkIDs := make(map[uuid.UUID]struct{})
	supportedLinks := make(map[string]struct{})
	for _, event := range materializedEvents {
		link := event.Link
		if !isReconcilableDiscoveryProtocol(link.DiscoveryProtocol) {
			continue
		}
		if link.ID != uuid.Nil {
			supportedLinkIDs[link.ID] = struct{}{}
		}
		supportedLinks[physicalLinkKey(link)] = struct{}{}
	}

	links, err := s.linkRepo.GetByDeviceID(localDeviceID)
	if err != nil {
		return 0, fmt.Errorf("listing links for stale discovery reconciliation: %w", err)
	}

	deleted := 0
	for _, link := range links {
		if link.DiscoveryProtocol == domain.DiscoveryProtocolManual {
			continue
		}
		if _, ok := protocolSet[link.DiscoveryProtocol]; !ok {
			continue
		}
		if _, ok := supportedLinkIDs[link.ID]; ok {
			continue
		}
		if _, ok := supportedLinks[physicalLinkKey(link)]; ok {
			continue
		}
		if currentResolvedObservationSupportsLink(link, currentObservations) {
			continue
		}
		if currentUnresolvedObservationSupportsLink(localDeviceID, link, currentObservations) {
			continue
		}
		if err := s.linkRepo.Delete(link.ID); err != nil {
			return deleted, fmt.Errorf("deleting stale auto-discovered link %s: %w", link.ID, err)
		}
		deleted++
	}
	return deleted, nil
}

func currentResolvedObservationSupportsLink(
	link domain.Link,
	currentObservations []topology.Observation,
) bool {
	for _, observation := range currentObservations {
		if observation.RemoteDeviceID == uuid.Nil || observation.Protocol != link.DiscoveryProtocol {
			continue
		}
		switch {
		case observation.LocalDeviceID == link.SourceDeviceID &&
			observation.RemoteDeviceID == link.TargetDeviceID:
			if discoveryPortsSupportLink(
				observation.LocalPort,
				observation.RemotePort,
				link.SourceIfName,
				link.TargetIfName,
			) {
				return true
			}
		case observation.LocalDeviceID == link.TargetDeviceID &&
			observation.RemoteDeviceID == link.SourceDeviceID:
			if discoveryPortsSupportLink(
				observation.LocalPort,
				observation.RemotePort,
				link.TargetIfName,
				link.SourceIfName,
			) {
				return true
			}
		}
	}
	return false
}

func discoveryPortsSupportLink(
	observedLocal, observedRemote, linkLocal, linkRemote string,
) bool {
	localSupported := strings.TrimSpace(observedLocal) == "" ||
		strings.TrimSpace(linkLocal) == "" ||
		sameDiscoveryPort(observedLocal, linkLocal)
	remoteSupported := strings.TrimSpace(observedRemote) == "" ||
		strings.TrimSpace(linkRemote) == "" ||
		sameDiscoveryPort(observedRemote, linkRemote)
	return localSupported && remoteSupported
}

func currentUnresolvedObservationSupportsLink(
	localDeviceID uuid.UUID,
	link domain.Link,
	currentObservations []topology.Observation,
) bool {
	localPort, remotePort, ok := linkPortsForLocalEndpoint(localDeviceID, link)
	if !ok || (strings.TrimSpace(localPort) == "" && strings.TrimSpace(remotePort) == "") {
		return false
	}

	for _, observation := range currentObservations {
		if observation.LocalDeviceID != localDeviceID {
			continue
		}
		if observation.RemoteDeviceID != uuid.Nil {
			continue
		}
		if observation.Protocol != link.DiscoveryProtocol {
			continue
		}
		if strings.TrimSpace(observation.LocalPort) != "" {
			if strings.TrimSpace(localPort) == "" || !sameDiscoveryPort(observation.LocalPort, localPort) {
				continue
			}
			if strings.TrimSpace(observation.RemotePort) == "" {
				return true
			}
			if sameDiscoveryPort(observation.RemotePort, remotePort) {
				return true
			}
			continue
		}
		if strings.TrimSpace(observation.RemotePort) != "" &&
			strings.TrimSpace(remotePort) != "" &&
			sameDiscoveryPort(observation.RemotePort, remotePort) {
			return true
		}
	}
	return false
}

func linkPortsForLocalEndpoint(localDeviceID uuid.UUID, link domain.Link) (string, string, bool) {
	if link.SourceDeviceID == localDeviceID {
		return link.SourceIfName, link.TargetIfName, true
	}
	if link.TargetDeviceID == localDeviceID {
		return link.TargetIfName, link.SourceIfName, true
	}
	return "", "", false
}

func sameDiscoveryPort(left, right string) bool {
	return strings.EqualFold(strings.TrimSpace(left), strings.TrimSpace(right))
}

func physicalLinkKey(link domain.Link) string {
	source := physicalEndpointKey(link.SourceDeviceID, link.SourceIfName)
	target := physicalEndpointKey(link.TargetDeviceID, link.TargetIfName)
	if target < source {
		source, target = target, source
	}
	return source + "<->" + target
}

func physicalEndpointKey(deviceID uuid.UUID, port string) string {
	return deviceID.String() + "|" + strings.ToLower(strings.TrimSpace(port))
}

func (s *DeviceService) lookupDeviceLabel(deviceID uuid.UUID, cache map[uuid.UUID]string) string {
	if value := strings.TrimSpace(cache[deviceID]); value != "" {
		return value
	}
	if repo, ok := s.deviceRepo.(staticDiscoveryDeviceRepository); ok {
		devices, err := repo.GetByIDsForTopology([]uuid.UUID{deviceID})
		if err != nil || len(devices) == 0 {
			return deviceID.String()
		}
		label := staticDiscoveryDeviceLabel(devices[0], deviceID)
		cache[deviceID] = label
		return label
	}
	device, err := s.deviceRepo.GetByID(deviceID)
	if err != nil || device == nil {
		return deviceID.String()
	}
	label := staticDiscoveryDeviceLabel(*device, deviceID)
	cache[deviceID] = label
	return label
}

func staticDiscoveryDeviceLabel(device domain.Device, fallbackID uuid.UUID) string {
	label := strings.TrimSpace(device.SysName)
	if label == "" {
		label = strings.TrimSpace(device.Hostname)
	}
	if label == "" {
		label = fallbackID.String()
	}
	return label
}

type linkWriterAdapter struct {
	repo domain.LinkRepository
}

func (a linkWriterAdapter) UpsertDetailed(link *domain.Link) (domain.LinkUpsertResult, error) {
	return upsertLinkDetailed(a.repo, link)
}

func upsertLinkDetailed(repo domain.LinkRepository, link *domain.Link) (domain.LinkUpsertResult, error) {
	if reporter, ok := repo.(linkUpsertReporter); ok {
		return reporter.UpsertDetailed(link)
	}

	created, err := repo.Upsert(link)
	kind := domain.LinkUpsertKindNoop
	if created {
		kind = domain.LinkUpsertKindCreated
	}
	return domain.LinkUpsertResult{Created: created, Changed: created, Kind: kind}, err
}

type unknownNeighborKey struct {
	RemoteIdentity string
	Protocol       domain.DiscoveryProtocol
}

func countNeighborsByProtocol(neighbors []snmp.NeighborInfo) map[domain.DiscoveryProtocol]int {
	counts := make(map[domain.DiscoveryProtocol]int)
	for _, neighbor := range neighbors {
		if discoveredNeighborRemoteIdentity(neighbor) == "" {
			continue
		}
		counts[neighbor.Protocol]++
	}
	return counts
}

func countUnknownNeighbors(unknowns map[unknownNeighborKey]int) int {
	total := 0
	for _, count := range unknowns {
		total += count
	}
	return total
}

func discoveredNeighborRemoteIdentity(neighbor snmp.NeighborInfo) string {
	if strings.TrimSpace(neighbor.RemoteSysName) != "" {
		return topology.NormalizeRemoteIdentity(neighbor.RemoteSysName)
	}
	return strings.ToLower(strings.TrimSpace(neighbor.RemoteChassisID))
}

func unknownNeighborIdentity(neighbor snmp.NeighborInfo, normalizedIdentity string) string {
	if strings.TrimSpace(neighbor.RemoteSysName) != "" {
		return neighbor.RemoteSysName
	}
	return normalizedIdentity
}

func shouldLogAutoLink(result domain.LinkUpsertResult, selfLink bool) bool {
	switch result.Kind {
	case domain.LinkUpsertKindCreated, domain.LinkUpsertKindEnriched, domain.LinkUpsertKindReoriented:
		return true
	case domain.LinkUpsertKindUpdated:
		return selfLink
	default:
		return false
	}
}

func logUnknownNeighborSummary(deviceID uuid.UUID, localSysName string, unknowns map[unknownNeighborKey]int, totals map[domain.DiscoveryProtocol]int) {
	if len(unknowns) == 0 {
		return
	}

	var protocolTotals []string
	for protocol, count := range totals {
		observability.Default().AddUnknownNeighbors(deviceID, protocol, count)
		protocolTotals = append(protocolTotals, fmt.Sprintf("%s=%d", protocol, count))
	}
	sort.Strings(protocolTotals)

	type detail struct {
		key   unknownNeighborKey
		count int
	}
	var details []detail
	for key, count := range unknowns {
		details = append(details, detail{key: key, count: count})
	}
	sort.Slice(details, func(i, j int) bool {
		if details[i].key.Protocol != details[j].key.Protocol {
			return details[i].key.Protocol < details[j].key.Protocol
		}
		return details[i].key.RemoteIdentity < details[j].key.RemoteIdentity
	})

	parts := make([]string, 0, len(details))
	for index, item := range details {
		if index == 5 {
			parts = append(parts, fmt.Sprintf("... +%d more", len(details)-index))
			break
		}
		parts = append(parts, fmt.Sprintf("%s(%s)x%d", item.key.RemoteIdentity, item.key.Protocol, item.count))
	}

	log.Printf("Static discovery for %s observed off-map neighbors [%s]: %s",
		localSysName, strings.Join(protocolTotals, ", "), strings.Join(parts, ", "))
}

type interfaceMaterialSignature struct {
	IfName  string
	IfDescr string
	Speed   int64
}

type interfacePersistenceSignature struct {
	IfIndex     int
	IfName      string
	IfDescr     string
	IfType      int
	Speed       int64
	AdminStatus string
	OperStatus  string
}

func cloneStaticPersistenceDevice(device domain.Device) domain.Device {
	device.Interfaces = append([]domain.Interface(nil), device.Interfaces...)
	return device
}

func staticPersistenceDeviceChanged(before, after domain.Device) bool {
	if before.Hostname != after.Hostname ||
		before.SysName != after.SysName ||
		before.SysDescr != after.SysDescr ||
		before.SysObjectID != after.SysObjectID ||
		before.HardwareModel != after.HardwareModel ||
		before.OSVersion != after.OSVersion ||
		before.Vendor != after.Vendor ||
		before.DeviceType != after.DeviceType ||
		before.PollClass != after.PollClass {
		return true
	}

	return interfacePersistenceSetChanged(before.Interfaces, after.Interfaces)
}

func interfacePersistenceSetChanged(before, after []domain.Interface) bool {
	if len(before) != len(after) {
		return true
	}

	beforeSignatures := interfacePersistenceSignatures(before)
	afterSignatures := interfacePersistenceSignatures(after)
	for i := range beforeSignatures {
		if beforeSignatures[i] != afterSignatures[i] {
			return true
		}
	}
	return false
}

func interfacePersistenceSignatures(interfaces []domain.Interface) []interfacePersistenceSignature {
	signatures := make([]interfacePersistenceSignature, 0, len(interfaces))
	for _, iface := range interfaces {
		signatures = append(signatures, interfacePersistenceSignature{
			IfIndex:     iface.IfIndex,
			IfName:      iface.IfName,
			IfDescr:     iface.IfDescr,
			IfType:      iface.IfType,
			Speed:       iface.Speed,
			AdminStatus: iface.AdminStatus,
			OperStatus:  iface.OperStatus,
		})
	}
	sort.Slice(signatures, func(i, j int) bool {
		if signatures[i].IfIndex != signatures[j].IfIndex {
			return signatures[i].IfIndex < signatures[j].IfIndex
		}
		if signatures[i].IfName != signatures[j].IfName {
			return signatures[i].IfName < signatures[j].IfName
		}
		if signatures[i].IfDescr != signatures[j].IfDescr {
			return signatures[i].IfDescr < signatures[j].IfDescr
		}
		if signatures[i].IfType != signatures[j].IfType {
			return signatures[i].IfType < signatures[j].IfType
		}
		if signatures[i].Speed != signatures[j].Speed {
			return signatures[i].Speed < signatures[j].Speed
		}
		if signatures[i].AdminStatus != signatures[j].AdminStatus {
			return signatures[i].AdminStatus < signatures[j].AdminStatus
		}
		return signatures[i].OperStatus < signatures[j].OperStatus
	})
	return signatures
}

func mergeStaticInterfaces(existing, observed []domain.Interface) []domain.Interface {
	if len(existing) == 0 {
		return append([]domain.Interface(nil), observed...)
	}
	if len(observed) == 0 {
		return append([]domain.Interface(nil), existing...)
	}

	merged := append([]domain.Interface(nil), existing...)
	indexByKey := make(map[string]int, len(existing)*3)
	for index, iface := range merged {
		for _, key := range staticInterfaceIdentityKeys(iface) {
			if _, exists := indexByKey[key]; !exists {
				indexByKey[key] = index
			}
		}
	}

	for _, iface := range observed {
		matchIndex := -1
		for _, key := range staticInterfaceIdentityKeys(iface) {
			if index, ok := indexByKey[key]; ok {
				matchIndex = index
				break
			}
		}

		if matchIndex >= 0 {
			merged[matchIndex] = mergeStaticInterface(merged[matchIndex], iface)
			for _, key := range staticInterfaceIdentityKeys(merged[matchIndex]) {
				if _, exists := indexByKey[key]; !exists {
					indexByKey[key] = matchIndex
				}
			}
			continue
		}

		merged = append(merged, iface)
		newIndex := len(merged) - 1
		for _, key := range staticInterfaceIdentityKeys(iface) {
			if _, exists := indexByKey[key]; !exists {
				indexByKey[key] = newIndex
			}
		}
	}

	return merged
}

func mergeStaticInterface(existing, observed domain.Interface) domain.Interface {
	merged := existing
	if observed.IfIndex != 0 {
		merged.IfIndex = observed.IfIndex
	}
	if strings.TrimSpace(observed.IfName) != "" {
		merged.IfName = observed.IfName
	}
	if strings.TrimSpace(observed.IfDescr) != "" {
		merged.IfDescr = observed.IfDescr
	}
	if observed.IfType > 0 {
		merged.IfType = observed.IfType
	}
	if observed.Speed > 0 {
		merged.Speed = observed.Speed
	}
	if strings.TrimSpace(observed.AdminStatus) != "" {
		merged.AdminStatus = observed.AdminStatus
	}
	if strings.TrimSpace(observed.OperStatus) != "" {
		merged.OperStatus = observed.OperStatus
	}
	if !observed.UpdatedAt.IsZero() {
		merged.UpdatedAt = observed.UpdatedAt
	}
	return merged
}

func staticInterfaceIdentityKeys(iface domain.Interface) []string {
	keys := make([]string, 0, 3)
	if iface.IfIndex > 0 {
		keys = append(keys, fmt.Sprintf("index:%d", iface.IfIndex))
	}
	if key := normalizedStaticInterfaceName(iface.IfName); key != "" {
		keys = append(keys, "name:"+key)
	}
	if key := normalizedStaticInterfaceName(iface.IfDescr); key != "" {
		keys = append(keys, "name:"+key)
	}
	return keys
}

func normalizedStaticInterfaceName(name string) string {
	return strings.ToLower(strings.TrimSpace(name))
}

func staticInterfaceSetChanged(before, after []domain.Interface) bool {
	if len(before) != len(after) {
		return true
	}

	beforeSignatures := materialInterfaceSignatures(before)
	afterSignatures := materialInterfaceSignatures(after)
	for i := range beforeSignatures {
		if beforeSignatures[i] != afterSignatures[i] {
			return true
		}
	}
	return false
}

func materialInterfaceSignatures(interfaces []domain.Interface) []interfaceMaterialSignature {
	signatures := make([]interfaceMaterialSignature, 0, len(interfaces))
	for _, iface := range interfaces {
		signatures = append(signatures, interfaceMaterialSignature{
			IfName:  iface.IfName,
			IfDescr: iface.IfDescr,
			Speed:   iface.Speed,
		})
	}
	sort.Slice(signatures, func(i, j int) bool {
		if signatures[i].IfName != signatures[j].IfName {
			return signatures[i].IfName < signatures[j].IfName
		}
		if signatures[i].IfDescr != signatures[j].IfDescr {
			return signatures[i].IfDescr < signatures[j].IfDescr
		}
		return signatures[i].Speed < signatures[j].Speed
	})
	return signatures
}
