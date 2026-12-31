package snmp

// This file defines discovery SNMP collection and device-detection behavior.

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/gosnmp/gosnmp"
	"github.com/lollinoo/theia/internal/domain"
	"github.com/lollinoo/theia/internal/vendor"
)

// OIDs for Discovery
const (
	OidSysDescr    = ".1.3.6.1.2.1.1.1.0"
	OidSysObjectID = ".1.3.6.1.2.1.1.2.0"
	OidSysName     = ".1.3.6.1.2.1.1.5.0"

	OidIfTable       = ".1.3.6.1.2.1.2.2"
	OidIfIndex       = ".1.3.6.1.2.1.2.2.1.1"
	OidIfDescr       = ".1.3.6.1.2.1.2.2.1.2"
	OidIfType        = ".1.3.6.1.2.1.2.2.1.3"
	OidIfSpeed       = ".1.3.6.1.2.1.2.2.1.5"
	OidIfAdminStatus = ".1.3.6.1.2.1.2.2.1.7"
	OidIfOperStatus  = ".1.3.6.1.2.1.2.2.1.8"

	OidIfXTable      = ".1.3.6.1.2.1.31.1.1"
	OidIfName        = ".1.3.6.1.2.1.31.1.1.1.1"
	OidIfHCInOctets  = ".1.3.6.1.2.1.31.1.1.1.6"
	OidIfHCOutOctets = ".1.3.6.1.2.1.31.1.1.1.10"
	OidIfHighSpeed   = ".1.3.6.1.2.1.31.1.1.1.15"

	OidLLDPRemChassisId = ".1.0.8802.1.1.2.1.4.1.1.5"
	OidLLDPRemPortId    = ".1.0.8802.1.1.2.1.4.1.1.7"
	OidLLDPRemSysName   = ".1.0.8802.1.1.2.1.4.1.1.9"

	// OidLLDPLocPortIfIndex maps the LLDP local port number (lldpLocPortNum) to
	// the corresponding IF-MIB ifIndex. On most vendors (including MikroTik)
	// the LLDP port numbering scheme is independent from the IF-MIB ifIndex
	// numbering, so a direct lookup of lldpPortNum in ifIndexToName would fail.
	// Walking this OID builds the bridge between the two numbering schemes.
	OidLLDPLocPortIfIndex = ".1.0.8802.1.1.2.1.3.7.1.3"

	// OidLLDPLocPortId is the local port identifier string from lldpLocPortTable.
	// When lldpLocPortIdSubtype is interfaceName (7) or interfaceAlias (5), this
	// OID directly contains the interface name, making it a reliable last-resort
	// fallback for LocalIfName when the two-step ifIndex lookup fails.
	OidLLDPLocPortId = ".1.0.8802.1.1.2.1.3.7.1.4"

	OidCDPDeviceID = ".1.3.6.1.4.1.9.9.23.1.2.1.1.6"
	OidCDPPortID   = ".1.3.6.1.4.1.9.9.23.1.2.1.1.7"

	// OIDs for live device metrics (HOST-RESOURCES-MIB, ENTITY-SENSOR-MIB)
	OidSysUpTime           = ".1.3.6.1.2.1.1.3.0"
	OidHrSystemUptime      = ".1.3.6.1.2.1.25.1.1.0"
	OidHrProcessorLoad     = ".1.3.6.1.2.1.25.3.3.1.2"
	OidHrStorageType       = ".1.3.6.1.2.1.25.2.3.1.2"
	OidHrStorageAllocUnits = ".1.3.6.1.2.1.25.2.3.1.4"
	OidHrStorageSize       = ".1.3.6.1.2.1.25.2.3.1.5"
	OidHrStorageUsed       = ".1.3.6.1.2.1.25.2.3.1.6"
	OidHrStorageRam        = ".1.3.6.1.2.1.25.2.1.2" // hrStorageRam type OID
	OidEntPhySensorType    = ".1.3.6.1.2.1.99.1.1.1.1"
	OidEntPhySensorValue   = ".1.3.6.1.2.1.99.1.1.1.4"
)

// InterfaceCounter holds raw 64-bit octet counters for a single interface.
type InterfaceCounter struct {
	IfIndex   int
	IfName    string
	InOctets  uint64
	OutOctets uint64
}

// InterfaceOperStatus holds the normalized operational status label and raw
// RFC 2863 ifOperStatus integer code (1..7, or 0 when out of range).
type InterfaceOperStatus struct {
	Status string
	Code   int
}

// PollOperationalStatus collects sysUpTime and per-interface ifOperStatus
// values using vendor-resolved operational OIDs. Missing fields remain partial;
// a poll fails only when no usable uptime or interface status data is returned.
func PollOperationalStatus(client ClientInterface, operationalOIDs vendor.OperationalOIDs) (uptimeSecs *float64, statuses map[string]string, err error) {
	return PollOperationalStatusWithInterfaces(client, operationalOIDs, nil)
}

// PollOperationalStatusWithInterfaces collects operational status while using
// cached ifIndex mappings when static discovery has already populated them.
func PollOperationalStatusWithInterfaces(client ClientInterface, operationalOIDs vendor.OperationalOIDs, interfaces []domain.Interface) (uptimeSecs *float64, statuses map[string]string, err error) {
	uptimeSecs, detailed, err := PollOperationalStatusDetailedWithInterfaces(client, operationalOIDs, interfaces)
	if err != nil {
		return nil, nil, err
	}
	if len(detailed) > 0 {
		statuses = make(map[string]string, len(detailed))
		for ifName, entry := range detailed {
			statuses[ifName] = entry.Status
		}
	}
	return uptimeSecs, statuses, nil
}

// PollOperationalStatusDetailedWithInterfaces collects operational status
// including raw RFC 2863 ifOperStatus integer codes (1..7) while using cached
// ifIndex mappings when static discovery has already populated them.
func PollOperationalStatusDetailedWithInterfaces(client ClientInterface, operationalOIDs vendor.OperationalOIDs, interfaces []domain.Interface) (uptimeSecs *float64, statuses map[string]InterfaceOperStatus, err error) {
	uptimeOID := operationalOIDs.SysUpTimeOID
	if uptimeOID == "" {
		uptimeOID = OidSysUpTime
	}

	statusOID := operationalOIDs.IfOperStatusOID
	if statusOID == "" {
		statusOID = OidIfOperStatus
	}

	uptimeSecs, uptimeErr := pollUptimeSecs(client, operationalOIDs.HrSystemUptimeOID, uptimeOID)

	ifNames := interfaceNamesByIndex(interfaces)
	if len(ifNames) == 0 {
		ifNames = walkInterfaceNames(client)
	}

	statusErr := VisitBulkWalk(client, statusOID, func(pdu gosnmp.SnmpPDU) error {
		idx := lastOIDIndex(pdu.Name, statusOID)
		if idx < 0 {
			return nil
		}
		ifName := ifNames[idx]
		if ifName == "" {
			return nil
		}
		if statuses == nil {
			statuses = make(map[string]InterfaceOperStatus)
		}
		statuses[ifName] = InterfaceOperStatus{
			Status: statusString(pdu.Value),
			Code:   operStatusCodeFromPDU(pdu),
		}
		return nil
	})

	if uptimeSecs == nil && len(statuses) == 0 {
		if uptimeErr != nil {
			return nil, nil, fmt.Errorf("getting sysUpTime: %w", uptimeErr)
		}
		if statusErr != nil {
			return nil, nil, fmt.Errorf("walking ifOperStatus: %w", statusErr)
		}
	}

	return uptimeSecs, statuses, nil
}

func operStatusCodeFromPDU(pdu gosnmp.SnmpPDU) int {
	v, ok := signedInt64FromPDU(pdu)
	if !ok || v < 1 || v > 7 {
		return 0
	}
	return int(v)
}

// PollInterfaceCounters walks ifHCInOctets and ifHCOutOctets (64-bit counters)
// and returns raw counter values per interface. The caller is responsible for
// computing rates by comparing two successive polls.
func PollInterfaceCounters(client ClientInterface) []InterfaceCounter {
	return PollInterfaceCountersWithInterfaces(client, nil)
}

// PollInterfaceCountersWithInterfaces walks interface counters while using
// cached ifIndex mappings when static discovery has already populated them.
func PollInterfaceCountersWithInterfaces(client ClientInterface, interfaces []domain.Interface) []InterfaceCounter {
	ifNames := interfaceNamesByIndex(interfaces)
	if len(ifNames) == 0 {
		ifNames = walkInterfaceNames(client)
	}

	inOctets := make(map[int]uint64)
	_ = VisitBulkWalk(client, OidIfHCInOctets, func(pdu gosnmp.SnmpPDU) error {
		if idx := lastOIDIndex(pdu.Name, OidIfHCInOctets); idx >= 0 {
			inOctets[idx] = uint64FromPDU(pdu)
		}
		return nil
	})

	outOctets := make(map[int]uint64)
	_ = VisitBulkWalk(client, OidIfHCOutOctets, func(pdu gosnmp.SnmpPDU) error {
		if idx := lastOIDIndex(pdu.Name, OidIfHCOutOctets); idx >= 0 {
			outOctets[idx] = uint64FromPDU(pdu)
		}
		return nil
	})

	var counters []InterfaceCounter
	for idx, name := range ifNames {
		_, hasInOctets := inOctets[idx]
		_, hasOutOctets := outOctets[idx]
		if !hasInOctets && !hasOutOctets {
			continue
		}
		counters = append(counters, InterfaceCounter{
			IfIndex:   idx,
			IfName:    name,
			InOctets:  inOctets[idx],
			OutOctets: outOctets[idx],
		})
	}
	return counters
}

func walkInterfaceNames(client ClientInterface) map[int]string {
	ifNames := make(map[int]string)
	for _, pdu := range bulkWalkSafe(client, OidIfName) {
		if idx := lastOIDIndex(pdu.Name, OidIfName); idx >= 0 {
			ifNames[idx] = stringFromPDU(pdu)
		}
	}
	if len(ifNames) == 0 {
		for _, pdu := range bulkWalkSafe(client, OidIfDescr) {
			if idx := lastOIDIndex(pdu.Name, OidIfDescr); idx >= 0 {
				ifNames[idx] = stringFromPDU(pdu)
			}
		}
	}
	return ifNames
}

func interfaceNamesByIndex(interfaces []domain.Interface) map[int]string {
	if len(interfaces) == 0 {
		return nil
	}
	ifNames := make(map[int]string, len(interfaces))
	for _, iface := range interfaces {
		if iface.IfIndex <= 0 {
			continue
		}
		name := firstInterfaceName(iface)
		if name == "" {
			continue
		}
		ifNames[iface.IfIndex] = name
	}
	return ifNames
}

func firstInterfaceName(iface domain.Interface) string {
	if name := strings.TrimSpace(iface.IfName); name != "" {
		return name
	}
	return strings.TrimSpace(iface.IfDescr)
}

// DiscoveryResult holds the aggregated data from an SNMP discovery walk.
type DiscoveryResult struct {
	SysName                    string
	SysDescr                   string
	SysObjectID                string
	HardwareModel              string
	OSVersion                  string
	Vendor                     string
	DeviceType                 domain.DeviceType
	Interfaces                 []domain.Interface
	Neighbors                  []NeighborInfo
	NeighborDiscoveryProtocols []domain.DiscoveryProtocol
	NeighborDiscoveryFailures  []NeighborDiscoveryFailure
}

// NeighborInfo represents a discovered LLDP or CDP neighbor.
type NeighborInfo struct {
	RemoteChassisID string
	RemotePortID    string
	RemoteSysName   string
	LocalIfIndex    int // Note: the internal model uses LocalIfName, but discovery gathers index first. We map it later.
	LocalIfName     string
	Protocol        domain.DiscoveryProtocol
}

// NeighborDiscoveryFailure records a failed LLDP/CDP neighbor table walk while
// preserving any other inventory or partial neighbor data discovered in the
// same SNMP poll.
type NeighborDiscoveryFailure struct {
	Protocol domain.DiscoveryProtocol
	OID      string
	Critical bool
	Error    string
}

// HasCriticalNeighborDiscoveryFailure reports whether any critical neighbor
// discovery walk failed.
func HasCriticalNeighborDiscoveryFailure(failures []NeighborDiscoveryFailure) bool {
	for _, failure := range failures {
		if failure.Critical {
			return true
		}
	}
	return false
}

// NeighborDiscoveryPolicy controls whether LLDP/CDP walks are executed.
type NeighborDiscoveryPolicy struct {
	LLDP bool
	CDP  bool
}

// DiscoveryOptions controls optional discovery behavior while keeping cached
// data read-only. CachedInterfaces may help name neighbor local interfaces, but
// they are never appended to DiscoveryResult.Interfaces.
type DiscoveryOptions struct {
	NeighborPolicy   NeighborDiscoveryPolicy
	CachedInterfaces []domain.Interface
}

func NeighborDiscoveryPolicyFromMode(mode domain.TopologyDiscoveryMode) NeighborDiscoveryPolicy {
	switch mode {
	case domain.TopologyDiscoveryModeOff:
		return NeighborDiscoveryPolicy{}
	case domain.TopologyDiscoveryModeLLDP:
		return NeighborDiscoveryPolicy{LLDP: true}
	case domain.TopologyDiscoveryModeLLDPCDP,
		domain.TopologyDiscoveryModeBootstrapOnce,
		domain.TopologyDiscoveryModeInherit,
		"":
		return NeighborDiscoveryPolicy{LLDP: true, CDP: true}
	default:
		return NeighborDiscoveryPolicy{LLDP: true, CDP: true}
	}
}

// ClientInterface masks the underlying Client for easier mocking in tests.
type ClientInterface interface {
	Get(oids []string) ([]gosnmp.SnmpPDU, error)
	BulkWalk(rootOid string) ([]gosnmp.SnmpPDU, error)
}

// BulkWalkVisitor streams SNMP BULKWALK results without retaining all PDUs.
type BulkWalkVisitor interface {
	BulkWalkEach(rootOID string, visit func(gosnmp.SnmpPDU) error) error
}

// VisitBulkWalk uses a streaming walk when available and otherwise preserves
// the ClientInterface BulkWalk contract.
func VisitBulkWalk(client ClientInterface, rootOID string, visit func(gosnmp.SnmpPDU) error) error {
	if walker, ok := client.(BulkWalkVisitor); ok {
		return walker.BulkWalkEach(rootOID, visit)
	}
	pdus, err := client.BulkWalk(rootOID)
	for _, pdu := range pdus {
		if visitErr := visit(pdu); visitErr != nil {
			return visitErr
		}
	}
	return err
}

// DiscoverDevice gathers all required details from a network device via SNMP.
// The vendor registry is used for device type detection, model extraction, and vendor identification.
func DiscoverDevice(client ClientInterface, registry *vendor.Registry) (*DiscoveryResult, error) {
	return DiscoverDeviceWithOptions(client, registry, DiscoveryOptions{
		NeighborPolicy: NeighborDiscoveryPolicy{LLDP: true, CDP: true},
	})
}

// DiscoverDeviceWithPolicy gathers device details while allowing neighbor walks
// to be disabled or protocol-limited.
func DiscoverDeviceWithPolicy(client ClientInterface, registry *vendor.Registry, policy NeighborDiscoveryPolicy) (*DiscoveryResult, error) {
	return DiscoverDeviceWithOptions(client, registry, DiscoveryOptions{NeighborPolicy: policy})
}

// DiscoverDeviceWithOptions gathers device details while allowing optional
// cached interface context for neighbor naming.
func DiscoverDeviceWithOptions(client ClientInterface, registry *vendor.Registry, options DiscoveryOptions) (*DiscoveryResult, error) {
	policy := options.NeighborPolicy
	res := &DiscoveryResult{
		NeighborDiscoveryProtocols: attemptedNeighborDiscoveryProtocols(policy),
	}

	// 1. Get System Info
	pduList, err := client.Get([]string{OidSysName, OidSysDescr, OidSysObjectID})
	if err != nil {
		return nil, fmt.Errorf("getting sys info: %w", err)
	}

	for _, pdu := range pduList {
		switch pdu.Name {
		case OidSysName:
			res.SysName = stringFromPDU(pdu)
		case OidSysDescr:
			res.SysDescr = stringFromPDU(pdu)
		case OidSysObjectID:
			res.SysObjectID = stringFromPDU(pdu)
		}
	}

	// Use vendor registry for detection
	res.Vendor, res.DeviceType, res.HardwareModel = DetectVendor(registry, res.SysObjectID, res.SysDescr)
	res.OSVersion = discoverSoftwareVersion(client, registry.ResolveStaticOIDs(res.Vendor))

	// 2. Walk ifTable & ifXTable to populate Interfaces
	res.Interfaces = discoverInterfaces(client)

	// Map interface index to interface name for neighbor association
	ifIndexToName := interfaceNamesByIndex(options.CachedInterfaces)
	if ifIndexToName == nil {
		ifIndexToName = make(map[int]string)
	}
	for _, intf := range res.Interfaces {
		if name := firstInterfaceName(intf); name != "" {
			ifIndexToName[intf.IfIndex] = name
		}
	}

	// 3. Walk LLDP & CDP to discover neighbors
	res.Neighbors, res.NeighborDiscoveryFailures = discoverNeighborsWithFailures(client, ifIndexToName, policy)

	return res, nil
}

func attemptedNeighborDiscoveryProtocols(policy NeighborDiscoveryPolicy) []domain.DiscoveryProtocol {
	protocols := make([]domain.DiscoveryProtocol, 0, 2)
	if policy.LLDP {
		protocols = append(protocols, domain.DiscoveryProtocolLLDP)
	}
	if policy.CDP {
		protocols = append(protocols, domain.DiscoveryProtocolCDP)
	}
	return protocols
}

func discoverSoftwareVersion(client ClientInterface, staticOIDs vendor.StaticOIDs) string {
	oid := strings.TrimSpace(staticOIDs.SoftwareVersionOID)
	if oid == "" {
		return ""
	}

	candidates := []string{oid}
	if !strings.HasSuffix(strings.TrimPrefix(oid, "."), ".0") {
		candidates = append(candidates, oid+".0")
	}

	for _, candidate := range candidates {
		pdus, err := client.Get([]string{candidate})
		if err != nil {
			continue
		}
		normalizedOID := strings.TrimPrefix(candidate, ".")
		for _, pdu := range pdus {
			if strings.TrimPrefix(pdu.Name, ".") == normalizedOID {
				return strings.TrimSpace(stringFromPDU(pdu))
			}
		}
		if len(pdus) == 1 {
			return strings.TrimSpace(stringFromPDU(pdus[0]))
		}
	}

	return ""
}

// discoverInterfaces fetches only the interface table columns Theia consumes
// and merges them by ifIndex.
func discoverInterfaces(client ClientInterface) []domain.Interface {
	ifMap := make(map[int]*domain.Interface)

	walkInterfaceColumn(client, OidIfDescr, func(index int, pdu gosnmp.SnmpPDU) {
		iface := ensureDiscoveredInterface(ifMap, index)
		iface.IfDescr = stringFromPDU(pdu)
		if iface.IfName == "" {
			iface.IfName = iface.IfDescr
		}
	})
	walkInterfaceColumn(client, OidIfType, func(index int, pdu gosnmp.SnmpPDU) {
		if v, ok := signedInt64FromPDU(pdu); ok && v > 0 {
			ensureDiscoveredInterface(ifMap, index).IfType = int(v)
		}
	})
	walkInterfaceColumn(client, OidIfSpeed, func(index int, pdu gosnmp.SnmpPDU) {
		ensureDiscoveredInterface(ifMap, index).Speed = int64FromPDU(pdu)
	})
	walkInterfaceColumn(client, OidIfAdminStatus, func(index int, pdu gosnmp.SnmpPDU) {
		ensureDiscoveredInterface(ifMap, index).AdminStatus = statusString(pdu.Value)
	})
	walkInterfaceColumn(client, OidIfOperStatus, func(index int, pdu gosnmp.SnmpPDU) {
		ensureDiscoveredInterface(ifMap, index).OperStatus = statusString(pdu.Value)
	})
	walkInterfaceColumn(client, OidIfName, func(index int, pdu gosnmp.SnmpPDU) {
		ensureDiscoveredInterface(ifMap, index).IfName = stringFromPDU(pdu)
	})
	walkInterfaceColumn(client, OidIfHighSpeed, func(index int, pdu gosnmp.SnmpPDU) {
		if val := int64FromPDU(pdu); val > 0 {
			// ifHighSpeed is in megabits/sec.
			ensureDiscoveredInterface(ifMap, index).Speed = val * 1_000_000
		}
	})

	var interfaces []domain.Interface
	for _, intf := range ifMap {
		interfaces = append(interfaces, *intf)
	}
	return interfaces
}

func walkInterfaceColumn(client ClientInterface, oid string, visit func(index int, pdu gosnmp.SnmpPDU)) {
	_ = VisitBulkWalk(client, oid, func(pdu gosnmp.SnmpPDU) error {
		if idx := lastOIDIndex(pdu.Name, oid); idx >= 0 {
			visit(idx, pdu)
		}
		return nil
	})
}

func ensureDiscoveredInterface(ifMap map[int]*domain.Interface, index int) *domain.Interface {
	if iface, ok := ifMap[index]; ok {
		return iface
	}
	iface := &domain.Interface{IfIndex: index}
	ifMap[index] = iface
	return iface
}

// discoverNeighbors fetches LLDP and CDP remote parameters.
// LLDP is treated as canonical when both protocols describe the same physical
// connection. CDP is only used to fill gaps when LLDP data is absent or
// incomplete for a given local/remote interface pair.
func discoverNeighbors(client ClientInterface, ifIndexToName map[int]string, policy NeighborDiscoveryPolicy) []NeighborInfo {
	neighbors, _ := discoverNeighborsWithFailures(client, ifIndexToName, policy)
	return neighbors
}

func discoverNeighborsWithFailures(client ClientInterface, ifIndexToName map[int]string, policy NeighborDiscoveryPolicy) ([]NeighborInfo, []NeighborDiscoveryFailure) {
	var neighbors []NeighborInfo
	var failures []NeighborDiscoveryFailure
	lldpMap := make(map[string]*NeighborInfo)

	if policy.LLDP {
		// Build lldpPortNum -> IF-MIB ifIndex mapping from lldpLocPortIfIndex.
		// On MikroTik (and most vendors), LLDP local port numbers differ from
		// IF-MIB ifIndex values. This map bridges the two numbering schemes.
		lldpPortNumToIfIndex := make(map[int]int)
		lldpLocPortIfIndexPDUs := walkNeighborDiscoveryOID(client, &failures, domain.DiscoveryProtocolLLDP, OidLLDPLocPortIfIndex, false)
		for _, pdu := range lldpLocPortIfIndexPDUs {
			suffix := strings.TrimPrefix(pdu.Name, OidLLDPLocPortIfIndex+".")
			if suffix == pdu.Name {
				continue
			}
			portNum, err := strconv.Atoi(suffix)
			if err != nil {
				continue
			}
			ifIndex := int(int64FromPDU(pdu))
			if ifIndex > 0 {
				lldpPortNumToIfIndex[portNum] = ifIndex
			}
		}

		lldpPortNumToPortId := make(map[int]string)
		lldpLocPortIdPDUs := walkNeighborDiscoveryOID(client, &failures, domain.DiscoveryProtocolLLDP, OidLLDPLocPortId, false)
		for _, pdu := range lldpLocPortIdPDUs {
			suffix := strings.TrimPrefix(pdu.Name, OidLLDPLocPortId+".")
			if suffix == pdu.Name {
				continue
			}
			portNum, err := strconv.Atoi(suffix)
			if err != nil {
				continue
			}
			if s := stringFromPDU(pdu); s != "" {
				lldpPortNumToPortId[portNum] = s
			}
		}

		lldpRemChassisIdPDUs := walkNeighborDiscoveryOID(client, &failures, domain.DiscoveryProtocolLLDP, OidLLDPRemChassisId, true)
		for _, pdu := range lldpRemChassisIdPDUs {
			indexStr := extractLLDPIndex(pdu.Name, OidLLDPRemChassisId)
			if indexStr == pdu.Name {
				continue
			}
			if _, ok := lldpMap[indexStr]; !ok {
				lldpMap[indexStr] = &NeighborInfo{Protocol: domain.DiscoveryProtocolLLDP}
			}
			lldpMap[indexStr].RemoteChassisID = stringFromPDU(pdu)
			parts := strings.Split(indexStr, ".")
			if len(parts) >= 2 {
				if localPortNum, err := strconv.Atoi(parts[1]); err == nil {
					lldpMap[indexStr].LocalIfIndex = localPortNum
					if ifIdx, ok := lldpPortNumToIfIndex[localPortNum]; ok {
						lldpMap[indexStr].LocalIfIndex = ifIdx
						lldpMap[indexStr].LocalIfName = ifIndexToName[ifIdx]
					} else {
						lldpMap[indexStr].LocalIfName = ifIndexToName[localPortNum]
					}
					if lldpMap[indexStr].LocalIfName == "" {
						if portIdStr, ok := lldpPortNumToPortId[localPortNum]; ok {
							lldpMap[indexStr].LocalIfName = portIdStr
						}
					}
				}
			}
		}

		lldpRemPortIdPDUs := walkNeighborDiscoveryOID(client, &failures, domain.DiscoveryProtocolLLDP, OidLLDPRemPortId, false)
		for _, pdu := range lldpRemPortIdPDUs {
			indexStr := extractLLDPIndex(pdu.Name, OidLLDPRemPortId)
			if indexStr == pdu.Name {
				continue
			}
			if n, ok := lldpMap[indexStr]; ok {
				n.RemotePortID = stringFromPDU(pdu)
			}
		}

		lldpRemSysNamePDUs := walkNeighborDiscoveryOID(client, &failures, domain.DiscoveryProtocolLLDP, OidLLDPRemSysName, false)
		for _, pdu := range lldpRemSysNamePDUs {
			indexStr := extractLLDPIndex(pdu.Name, OidLLDPRemSysName)
			if indexStr == pdu.Name {
				continue
			}
			if n, ok := lldpMap[indexStr]; ok {
				n.RemoteSysName = stringFromPDU(pdu)
			}
		}
	}

	// CDP discovery could go here analogously, utilizing OidCDPDeviceID and OidCDPPortID
	// Simplified CDP tracking:
	cdpMap := make(map[string]*NeighborInfo)
	if policy.CDP {
		cdpDeviceIDPDUs := walkNeighborDiscoveryOID(client, &failures, domain.DiscoveryProtocolCDP, OidCDPDeviceID, true)
		for _, pdu := range cdpDeviceIDPDUs {
			indexStr := extractCDPIndex(pdu.Name, OidCDPDeviceID)
			if indexStr == pdu.Name {
				continue
			}
			if _, ok := cdpMap[indexStr]; !ok {
				cdpMap[indexStr] = &NeighborInfo{Protocol: domain.DiscoveryProtocolCDP}
			}
			cdpMap[indexStr].RemoteSysName = stringFromPDU(pdu)
			parts := strings.Split(indexStr, ".")
			if len(parts) >= 1 {
				if localIfIndex, err := strconv.Atoi(parts[0]); err == nil {
					cdpMap[indexStr].LocalIfIndex = localIfIndex
					cdpMap[indexStr].LocalIfName = ifIndexToName[localIfIndex]
				}
			}
		}

		cdpPortIDPDUs := walkNeighborDiscoveryOID(client, &failures, domain.DiscoveryProtocolCDP, OidCDPPortID, false)
		for _, pdu := range cdpPortIDPDUs {
			indexStr := extractCDPIndex(pdu.Name, OidCDPPortID)
			if n, ok := cdpMap[indexStr]; ok {
				n.RemotePortID = stringFromPDU(pdu)
			}
		}
	}

	lldpByKey := make(map[string]*NeighborInfo, len(lldpMap))
	lldpByLocalIf := make(map[string][]*NeighborInfo, len(lldpMap))
	for _, n := range lldpMap {
		key := neighborMergeKey(*n)
		lldpByKey[key] = n
		localKey := strings.ToLower(strings.TrimSpace(n.LocalIfName))
		lldpByLocalIf[localKey] = append(lldpByLocalIf[localKey], n)
	}

	for _, n := range cdpMap {
		key := neighborMergeKey(*n)
		if existing, ok := lldpByKey[key]; ok {
			mergeCDPIntoLLDP(existing, *n)
			continue
		}
		if existing := findLLDPGapFillCandidate(lldpByLocalIf, *n); existing != nil {
			mergeCDPIntoLLDP(existing, *n)
			continue
		}
		neighbors = append(neighbors, *n)
	}

	for _, n := range lldpMap {
		neighbors = append(neighbors, *n)
	}

	return dedupePreferredNeighbors(neighbors), failures
}

func walkNeighborDiscoveryOID(client ClientInterface, failures *[]NeighborDiscoveryFailure, protocol domain.DiscoveryProtocol, oid string, critical bool) []gosnmp.SnmpPDU {
	pdus, err := client.BulkWalk(oid)
	if err != nil {
		*failures = append(*failures, NeighborDiscoveryFailure{
			Protocol: protocol,
			OID:      oid,
			Critical: critical,
			Error:    err.Error(),
		})
	}
	return pdus
}

func findLLDPGapFillCandidate(lldpByLocalIf map[string][]*NeighborInfo, cdp NeighborInfo) *NeighborInfo {
	localKey := strings.ToLower(strings.TrimSpace(cdp.LocalIfName))
	candidates := lldpByLocalIf[localKey]
	for _, candidate := range candidates {
		if candidate == nil {
			continue
		}
		if candidate.RemotePortID == "" || candidate.RemoteSysName == "" {
			return candidate
		}
	}
	return nil
}

func neighborMergeKey(neighbor NeighborInfo) string {
	return strings.ToLower(strings.TrimSpace(fmt.Sprintf("%s|%s", neighbor.LocalIfName, neighbor.RemotePortID)))
}

func mergeCDPIntoLLDP(existing *NeighborInfo, cdp NeighborInfo) {
	if existing == nil {
		return
	}
	if existing.RemoteSysName == "" {
		existing.RemoteSysName = cdp.RemoteSysName
	}
	if existing.RemotePortID == "" {
		existing.RemotePortID = cdp.RemotePortID
	}
	if existing.LocalIfName == "" {
		existing.LocalIfName = cdp.LocalIfName
	}
	if existing.LocalIfIndex == 0 {
		existing.LocalIfIndex = cdp.LocalIfIndex
	}
	if existing.RemoteChassisID == "" {
		existing.RemoteChassisID = cdp.RemoteChassisID
	}
}

func dedupePreferredNeighbors(neighbors []NeighborInfo) []NeighborInfo {
	result := make([]NeighborInfo, 0, len(neighbors))
	for _, candidate := range neighbors {
		if shouldDropPreferredNeighbor(candidate, neighbors) {
			continue
		}
		result = append(result, candidate)
	}
	return result
}

func shouldDropPreferredNeighbor(candidate NeighborInfo, neighbors []NeighborInfo) bool {
	candidateRemote := normalizeNeighborIdentity(candidate.RemoteSysName)
	if candidateRemote == "" {
		candidateRemote = normalizeNeighborIdentity(candidate.RemoteChassisID)
	}
	if candidateRemote == "" {
		return false
	}

	candidateIsCompletePhysical := isCompletePhysicalNeighbor(candidate)
	candidateHasPhysicalRemotePort := isLikelyPhysicalInterface(candidate.RemotePortID)
	for _, other := range neighbors {
		otherRemote := normalizeNeighborIdentity(other.RemoteSysName)
		if otherRemote == "" {
			otherRemote = normalizeNeighborIdentity(other.RemoteChassisID)
		}
		if otherRemote != candidateRemote {
			continue
		}
		if compareNeighborPreference(other, candidate) <= 0 {
			continue
		}
		if isCompletePhysicalNeighbor(other) {
			if candidateIsCompletePhysical {
				continue
			}
			return true
		}
		if candidateHasPhysicalRemotePort {
			continue
		}
		if isLikelyPhysicalInterface(other.RemotePortID) {
			return true
		}
	}
	return false
}

func isCompletePhysicalNeighbor(neighbor NeighborInfo) bool {
	return physicalInterfaceAnchor(neighbor.LocalIfName) != "" && physicalInterfaceAnchor(neighbor.RemotePortID) != ""
}

func compareNeighborPreference(candidate, existing NeighborInfo) int {
	candidateScore := neighborPreferenceScore(candidate)
	existingScore := neighborPreferenceScore(existing)
	if candidateScore > existingScore {
		return 1
	}
	if candidateScore < existingScore {
		return -1
	}
	return 0
}

func neighborPreferenceScore(neighbor NeighborInfo) int {
	score := 0
	if strings.EqualFold(string(neighbor.Protocol), string(domain.DiscoveryProtocolLLDP)) {
		score += 100
	}
	if isLikelyPhysicalInterface(neighbor.LocalIfName) {
		score += 50
	}
	if isLikelyPhysicalInterface(neighbor.RemotePortID) {
		score += 40
	}
	if neighbor.LocalIfName != "" {
		score += 20
	}
	if neighbor.RemotePortID != "" {
		score += 20
	}
	if neighbor.RemoteSysName != "" {
		score += 10
	}
	if neighbor.RemoteChassisID != "" {
		score += 5
	}
	return score
}

func physicalInterfaceAnchor(name string) string {
	return domain.PhysicalInterfaceAnchor(name)
}

func isLikelyPhysicalInterface(name string) bool {
	return domain.PhysicalInterfaceAnchor(name) != ""
}

func normalizeNeighborIdentity(value string) string {
	return strings.ToLower(strings.TrimSpace(value))
}

// --- Helpers ---

// matchOIDColumn checks if a full OID belongs to a given column OID prefix.
// It ensures the prefix is followed by a dot (instance separator), preventing
// ambiguous matches like .1.3.6.1.2.1.31.1.1.1.1 matching .1.3.6.1.2.1.31.1.1.1.15.
func matchOIDColumn(fullOID, columnOID string) bool {
	return strings.HasPrefix(fullOID, columnOID+".")
}

func stringFromPDU(pdu gosnmp.SnmpPDU) string {
	switch pdu.Type {
	case gosnmp.OctetString:
		if bytes, ok := pdu.Value.([]byte); ok {
			// Handle some devices returning null-terminated strings
			return strings.TrimRight(string(bytes), "\x00")
		}
	case gosnmp.ObjectIdentifier:
		if str, ok := pdu.Value.(string); ok {
			return str
		}
	}
	return fmt.Sprintf("%v", pdu.Value)
}

func statusString(val interface{}) string {
	// IF-MIB specifies 1=up, 2=down, 3=testing
	switch v := val.(type) {
	case int:
		switch v {
		case 1:
			return "up"
		case 2:
			return "down"
		case 3:
			return "testing"
		}
	case uint:
		switch v {
		case 1:
			return "up"
		case 2:
			return "down"
		case 3:
			return "testing"
		}
	}
	return "unknown"
}

func extractLLDPIndex(oid, prefix string) string {
	return strings.TrimPrefix(oid, prefix+".")
}

func extractCDPIndex(oid, prefix string) string {
	return strings.TrimPrefix(oid, prefix+".")
}

// PollDeviceMetrics collects live CPU, memory, uptime, and temperature metrics
// directly from a device via SNMP. Uses vendor-resolved performance OIDs for
// temperature OID and scale. Returns nil pointers for metrics that are
// not available on the target device.
func PollDeviceMetrics(client ClientInterface, perfOIDs vendor.PerformanceOIDs) (cpuPercent, memPercent, uptimeSecs, tempCelsius *float64) {
	// Uptime — sysUpTime is in hundredths of seconds (TimeTicks)
	if pdus, err := client.Get([]string{OidSysUpTime}); err == nil {
		for _, pdu := range pdus {
			if pdu.Name == OidSysUpTime {
				if v := uint32FromPDU(pdu); v > 0 {
					secs := float64(v) / 100.0
					uptimeSecs = &secs
				}
			}
		}
	}

	cpuPercent, memPercent, tempCelsius = PollDeviceHealthMetrics(client, perfOIDs)

	return
}

// DeviceHealthMetrics holds detailed hardware health metrics from one SNMP poll.
type DeviceHealthMetrics struct {
	CPUPercent   *float64
	MemPercent   *float64
	TempCelsius  *float64
	VoltageVolts *float64
	Sensors      []domain.DeviceSensor
}

// InterfaceVendorStats holds optional vendor-specific per-interface counters
// (for example MikroTik mtxrInterfaceStatsTable).
type InterfaceVendorStats struct {
	IfName     string
	LinkDowns  *uint64
	RxFCSError *uint64
	TxFCSError *uint64
}

// PollDeviceHealthMetrics collects low-priority CPU, memory, and temperature
// metrics. Static polling owns these table walks so the fast performance lane
// can focus on uptime and interface counters.
func PollDeviceHealthMetrics(client ClientInterface, perfOIDs vendor.PerformanceOIDs) (cpuPercent, memPercent, tempCelsius *float64) {
	health := PollDeviceHealthMetricsDetailed(client, perfOIDs)
	return health.CPUPercent, health.MemPercent, health.TempCelsius
}

// PollDeviceHealthMetricsDetailed collects CPU, memory, scalar temperature and
// voltage (RouterOS v6), mtxrGaugeTable sensors (RouterOS v7), and
// ENTITY-SENSOR-MIB fallback temperature readings.
func PollDeviceHealthMetricsDetailed(client ClientInterface, perfOIDs vendor.PerformanceOIDs) DeviceHealthMetrics {
	var health DeviceHealthMetrics

	// CPU — average of all hrProcessorLoad entries (one per CPU core)
	cpuOID := strings.TrimSpace(perfOIDs.CPUOID)
	if cpuOID == "" {
		cpuOID = OidHrProcessorLoad
	}
	if pdus, _ := client.BulkWalk(cpuOID); len(pdus) > 0 {
		var sum float64
		count := 0
		for _, pdu := range pdus {
			if matchOIDColumn(pdu.Name, cpuOID) {
				if v, ok := signedInt64FromPDU(pdu); ok && v >= 0 {
					sum += float64(v)
					count++
				}
			}
		}
		if count > 0 {
			avg := sum / float64(count)
			health.CPUPercent = &avg
		}
	}

	health.MemPercent = pollMemoryPercent(client)

	if tempOID := strings.TrimSpace(perfOIDs.TemperatureOID); tempOID != "" {
		if pdus, err := client.Get([]string{tempOID}); err == nil {
			for _, pdu := range pdus {
				if !sameOID(pdu.Name, tempOID) {
					continue
				}
				if v, ok := signedInt64FromPDU(pdu); ok {
					c := float64(v)
					if perfOIDs.TemperatureScale > 0 {
						c *= perfOIDs.TemperatureScale
					}
					health.TempCelsius = &c
					break
				}
			}
		}
	}

	if voltageOID := strings.TrimSpace(perfOIDs.VoltageOID); voltageOID != "" {
		if pdus, err := client.Get([]string{voltageOID}); err == nil {
			for _, pdu := range pdus {
				if !sameOID(pdu.Name, voltageOID) {
					continue
				}
				if v, ok := signedInt64FromPDU(pdu); ok && v > 0 {
					volts := float64(v)
					if perfOIDs.VoltageScale > 0 {
						volts *= perfOIDs.VoltageScale
					}
					health.VoltageVolts = &volts
					break
				}
			}
		}
	}

	gaugeNameOID := strings.TrimSpace(perfOIDs.GaugeTableNameOID)
	gaugeValueOID := strings.TrimSpace(perfOIDs.GaugeTableValueOID)
	gaugeUnitOID := strings.TrimSpace(perfOIDs.GaugeTableUnitOID)
	if (health.TempCelsius == nil || health.VoltageVolts == nil) && gaugeNameOID != "" && gaugeValueOID != "" && gaugeUnitOID != "" {
		health.Sensors = pollGaugeTableSensors(client, gaugeNameOID, gaugeValueOID, gaugeUnitOID)
		if health.TempCelsius == nil {
			health.TempCelsius = maxCelsiusSensor(health.Sensors)
		}
		if health.VoltageVolts == nil {
			health.VoltageVolts = preferredVoltageSensor(health.Sensors)
		}
	}

	if health.TempCelsius == nil {
		health.TempCelsius = pollEntitySensorTemp(client)
	}

	return health
}

func pollGaugeTableSensors(client ClientInterface, nameOID, valueOID, unitOID string) []domain.DeviceSensor {
	names := make(map[int]string)
	_ = VisitBulkWalk(client, nameOID, func(pdu gosnmp.SnmpPDU) error {
		if isAbsentPDUType(pdu.Type) {
			return nil
		}
		if idx := lastOIDIndex(pdu.Name, nameOID); idx >= 0 {
			if name := strings.TrimSpace(stringFromPDU(pdu)); name != "" {
				names[idx] = name
			}
		}
		return nil
	})
	if len(names) == 0 {
		return nil
	}

	vals := make(map[int]int64, len(names))
	_ = VisitBulkWalk(client, valueOID, func(pdu gosnmp.SnmpPDU) error {
		if idx := lastOIDIndex(pdu.Name, valueOID); idx >= 0 {
			if v, ok := signedInt64FromPDU(pdu); ok {
				vals[idx] = v
			}
		}
		return nil
	})

	units := make(map[int]int64, len(names))
	_ = VisitBulkWalk(client, unitOID, func(pdu gosnmp.SnmpPDU) error {
		if idx := lastOIDIndex(pdu.Name, unitOID); idx >= 0 {
			if u, ok := signedInt64FromPDU(pdu); ok {
				units[idx] = u
			}
		}
		return nil
	})

	indices := make([]int, 0, len(names))
	for idx := range names {
		indices = append(indices, idx)
	}
	sort.Ints(indices)

	sensors := make([]domain.DeviceSensor, 0, len(indices))
	for _, idx := range indices {
		rawVal, hasVal := vals[idx]
		unitCode, hasUnit := units[idx]
		if !hasVal || !hasUnit {
			continue
		}
		unitName, scale, ok := mapGaugeSensorUnit(unitCode)
		if !ok {
			continue
		}
		sensors = append(sensors, domain.DeviceSensor{
			Name:  names[idx],
			Unit:  unitName,
			Value: float64(rawVal) * scale,
		})
	}
	if len(sensors) == 0 {
		return nil
	}
	return sensors
}

func mapGaugeSensorUnit(code int64) (string, float64, bool) {
	switch code {
	case 1:
		return "celsius", 1.0, true
	case 2:
		return "rpm", 1.0, true
	case 3:
		return "volts", 0.1, true
	case 4:
		return "amps", 0.1, true
	case 5:
		return "watts", 0.1, true
	case 6:
		return "status", 1.0, true
	default:
		return "", 0, false
	}
}

func maxCelsiusSensor(sensors []domain.DeviceSensor) *float64 {
	var maxTemp *float64
	for _, sensor := range sensors {
		if sensor.Unit != "celsius" {
			continue
		}
		v := sensor.Value
		if maxTemp == nil || v > *maxTemp {
			maxTemp = &v
		}
	}
	return maxTemp
}

func preferredVoltageSensor(sensors []domain.DeviceSensor) *float64 {
	var named *float64
	var maxVolts *float64
	for _, sensor := range sensors {
		if sensor.Unit != "volts" || sensor.Value <= 0 {
			continue
		}
		v := sensor.Value
		if strings.EqualFold(strings.TrimSpace(sensor.Name), "voltage") {
			named = &v
			break
		}
		if maxVolts == nil || v > *maxVolts {
			maxVolts = &v
		}
	}
	if named != nil {
		return named
	}
	return maxVolts
}

// PollVendorInterfaceStats walks vendor-specific interface statistics tables
// (such as MikroTik mtxrInterfaceStatsTable), exiting early when the name
// column is empty.
func PollVendorInterfaceStats(client ClientInterface, perfOIDs vendor.PerformanceOIDs) []InterfaceVendorStats {
	nameOID := strings.TrimSpace(perfOIDs.InterfaceStatsNameOID)
	linkDownsOID := strings.TrimSpace(perfOIDs.InterfaceStatsLinkDownsOID)
	rxFCSOID := strings.TrimSpace(perfOIDs.InterfaceStatsRxFCSErrorOID)
	txFCSOID := strings.TrimSpace(perfOIDs.InterfaceStatsTxFCSErrorOID)
	if nameOID == "" || (linkDownsOID == "" && rxFCSOID == "" && txFCSOID == "") {
		return nil
	}

	rowNames := make(map[int]string)
	_ = VisitBulkWalk(client, nameOID, func(pdu gosnmp.SnmpPDU) error {
		if isAbsentPDUType(pdu.Type) {
			return nil
		}
		if idx := lastOIDIndex(pdu.Name, nameOID); idx >= 0 {
			if name := strings.TrimSpace(stringFromPDU(pdu)); name != "" {
				rowNames[idx] = name
			}
		}
		return nil
	})
	if len(rowNames) == 0 {
		return nil
	}

	linkDowns := walkOptionalUint64Column(client, linkDownsOID)
	rxFCS := walkOptionalUint64Column(client, rxFCSOID)
	txFCS := walkOptionalUint64Column(client, txFCSOID)

	indices := make([]int, 0, len(rowNames))
	for idx := range rowNames {
		indices = append(indices, idx)
	}
	sort.Ints(indices)

	stats := make([]InterfaceVendorStats, 0, len(indices))
	for _, idx := range indices {
		entry := InterfaceVendorStats{IfName: rowNames[idx]}
		if v, ok := linkDowns[idx]; ok {
			val := v
			entry.LinkDowns = &val
		}
		if v, ok := rxFCS[idx]; ok {
			val := v
			entry.RxFCSError = &val
		}
		if v, ok := txFCS[idx]; ok {
			val := v
			entry.TxFCSError = &val
		}
		if entry.LinkDowns != nil || entry.RxFCSError != nil || entry.TxFCSError != nil {
			stats = append(stats, entry)
		}
	}
	if len(stats) == 0 {
		return nil
	}
	return stats
}

func walkOptionalUint64Column(client ClientInterface, columnOID string) map[int]uint64 {
	if columnOID == "" {
		return nil
	}
	values := make(map[int]uint64)
	_ = VisitBulkWalk(client, columnOID, func(pdu gosnmp.SnmpPDU) error {
		if idx := lastOIDIndex(pdu.Name, columnOID); idx >= 0 {
			if v, ok := uint64FromPDUStrict(pdu); ok {
				values[idx] = v
			}
		}
		return nil
	})
	return values
}

// pollUptimeSecs batches hrSystemUptime and sysUpTime in a single SNMP GET
// when both are distinct, retrying sysUpTime alone on legacy SNMPv1 noSuchName
// errors (never retrying timeouts), and prefers hrSystemUptime over sysUpTime.
func pollUptimeSecs(client ClientInterface, hrOID, sysOID string) (*float64, error) {
	hrOID = strings.TrimSpace(hrOID)
	sysOID = strings.TrimSpace(sysOID)
	if sysOID == "" {
		sysOID = OidSysUpTime
	}

	oids := []string{sysOID}
	if hrOID != "" && !sameOID(hrOID, sysOID) {
		oids = []string{hrOID, sysOID}
	}

	pdus, err := client.Get(oids)
	if err != nil && len(oids) == 2 && strings.Contains(strings.ToLower(err.Error()), "nosuchname") {
		pdus, err = client.Get([]string{sysOID})
	}
	if err != nil {
		return nil, err
	}

	var hrSecs *float64
	var sysSecs *float64
	for _, pdu := range pdus {
		v, ok := uint64FromPDUStrict(pdu)
		if !ok || v == 0 {
			continue
		}
		secs := float64(v) / 100.0
		if hrOID != "" && sameOID(pdu.Name, hrOID) {
			hrSecs = &secs
		} else if sameOID(pdu.Name, sysOID) {
			sysSecs = &secs
		}
	}
	if hrSecs != nil {
		return hrSecs, nil
	}
	return sysSecs, nil
}

// EssentialMetricField represents essential metric field data used by the SNMP integration.
type EssentialMetricField struct {
	Value *float64
	State string
	Error string
}

// EssentialMetricsResult represents essential metrics result data used by the SNMP integration.
type EssentialMetricsResult struct {
	Uptime *EssentialMetricField
	CPU    *EssentialMetricField
	Memory *EssentialMetricField
}

// PollEssentialMetrics collects the small SNMP field set needed by the
// essential scheduler lane. It deliberately avoids table walks, counters, and
// temperature probes so the poll stays cheap under degraded conditions.
func PollEssentialMetrics(client ClientInterface, perfOIDs vendor.PerformanceOIDs) EssentialMetricsResult {
	result := EssentialMetricsResult{
		Uptime: &EssentialMetricField{State: "missing"},
		CPU:    &EssentialMetricField{State: "missing"},
		Memory: &EssentialMetricField{State: "missing"},
	}

	if uptimeSecs, err := pollUptimeSecs(client, OidHrSystemUptime, OidSysUpTime); err == nil {
		if uptimeSecs != nil {
			result.Uptime = &EssentialMetricField{Value: uptimeSecs, State: "ok"}
		}
	} else {
		result.Uptime = &EssentialMetricField{State: "error", Error: err.Error()}
	}

	if cpuOID := strings.TrimSpace(perfOIDs.CPUOID); isEssentialScalarOID(cpuOID) {
		if pdus, err := client.Get([]string{cpuOID}); err == nil {
			for _, pdu := range pdus {
				if pdu.Name == cpuOID {
					if value := float64FromPDU(pdu); value != nil {
						result.CPU = &EssentialMetricField{Value: value, State: "ok"}
					}
				}
			}
		} else {
			result.CPU = &EssentialMetricField{State: "error", Error: err.Error()}
		}
	}

	usedOID := strings.TrimSpace(perfOIDs.MemoryUsedOID)
	totalOID := strings.TrimSpace(perfOIDs.MemoryTotalOID)
	if isEssentialScalarOID(usedOID) && isEssentialScalarOID(totalOID) {
		used, total, err := readMemoryPair(client, usedOID, totalOID)
		if err != nil {
			result.Memory = &EssentialMetricField{State: "error", Error: err.Error()}
			return result
		}
		if used != nil && total != nil && *total > 0 {
			percent := (*used / *total) * 100
			result.Memory = &EssentialMetricField{Value: &percent, State: "ok"}
		}
	}

	return result
}

func isEssentialScalarOID(oid string) bool {
	switch strings.TrimSpace(oid) {
	case "", OidHrProcessorLoad, OidHrStorageUsed, OidHrStorageSize:
		return false
	default:
		return true
	}
}

func readMemoryPair(client ClientInterface, usedOID string, totalOID string) (*float64, *float64, error) {
	pdus, err := client.Get([]string{usedOID, totalOID})
	if err != nil {
		return nil, nil, err
	}
	var used *float64
	var total *float64
	for _, pdu := range pdus {
		value := float64FromPDU(pdu)
		switch pdu.Name {
		case usedOID:
			used = value
		case totalOID:
			total = value
		}
	}
	return used, total, nil
}

// pollMemoryPercent looks up the hrStorageRam entry and returns used/total*100.
func pollMemoryPercent(client ClientInterface) *float64 {
	types := make(map[int]string)
	units := make(map[int]int64)
	sizes := make(map[int]int64)
	used := make(map[int]int64)

	for _, pdu := range bulkWalkSafe(client, OidHrStorageType) {
		if idx := lastOIDIndex(pdu.Name, OidHrStorageType); idx >= 0 {
			types[idx] = stringFromPDU(pdu)
		}
	}
	if !hasRAMStorageType(types) {
		return nil
	}
	for _, pdu := range bulkWalkSafe(client, OidHrStorageAllocUnits) {
		if idx := lastOIDIndex(pdu.Name, OidHrStorageAllocUnits); idx >= 0 {
			units[idx] = int64FromPDU(pdu)
		}
	}
	for _, pdu := range bulkWalkSafe(client, OidHrStorageSize) {
		if idx := lastOIDIndex(pdu.Name, OidHrStorageSize); idx >= 0 {
			sizes[idx] = int64FromPDU(pdu)
		}
	}
	for _, pdu := range bulkWalkSafe(client, OidHrStorageUsed) {
		if idx := lastOIDIndex(pdu.Name, OidHrStorageUsed); idx >= 0 {
			used[idx] = int64FromPDU(pdu)
		}
	}

	for idx, typeOID := range types {
		// hrStorageRam OID, may appear with or without leading dot
		if typeOID != OidHrStorageRam && typeOID != strings.TrimPrefix(OidHrStorageRam, ".") {
			continue
		}
		allocUnits := units[idx]
		total := sizes[idx]
		usedVal := used[idx]
		if allocUnits <= 0 || total <= 0 {
			continue
		}
		pct := float64(usedVal) / float64(total) * 100.0
		return &pct
	}
	return nil
}

func hasRAMStorageType(types map[int]string) bool {
	for _, typeOID := range types {
		if typeOID == OidHrStorageRam || typeOID == strings.TrimPrefix(OidHrStorageRam, ".") {
			return true
		}
	}
	return false
}

// pollEntitySensorTemp returns the highest Celsius reading from ENTITY-SENSOR-MIB.
func pollEntitySensorTemp(client ClientInterface) *float64 {
	sensorTypes := make(map[int]int64)
	for _, pdu := range bulkWalkSafe(client, OidEntPhySensorType) {
		if idx := lastOIDIndex(pdu.Name, OidEntPhySensorType); idx >= 0 {
			if v, ok := signedInt64FromPDU(pdu); ok {
				sensorTypes[idx] = v
			}
		}
	}
	if len(sensorTypes) == 0 {
		return nil
	}

	var maxTemp *float64
	for _, pdu := range bulkWalkSafe(client, OidEntPhySensorValue) {
		idx := lastOIDIndex(pdu.Name, OidEntPhySensorValue)
		if idx < 0 {
			continue
		}
		if sensorTypes[idx] != 8 { // 8 = celsius
			continue
		}
		v, ok := signedInt64FromPDU(pdu)
		if !ok {
			continue
		}
		c := float64(v)
		if maxTemp == nil || c > *maxTemp {
			maxTemp = &c
		}
	}
	return maxTemp
}

// --- Numeric helpers ---

func sameOID(a, b string) bool {
	return strings.TrimPrefix(strings.TrimSpace(a), ".") == strings.TrimPrefix(strings.TrimSpace(b), ".")
}

func isAbsentPDUType(t gosnmp.Asn1BER) bool {
	switch t {
	case gosnmp.NoSuchObject, gosnmp.NoSuchInstance, gosnmp.EndOfMibView, gosnmp.Null:
		return true
	default:
		return false
	}
}

func signedInt64FromPDU(pdu gosnmp.SnmpPDU) (int64, bool) {
	if isAbsentPDUType(pdu.Type) {
		return 0, false
	}
	switch v := pdu.Value.(type) {
	case int:
		return int64(v), true
	case int8:
		return int64(v), true
	case int16:
		return int64(v), true
	case int32:
		return int64(v), true
	case int64:
		return v, true
	case uint:
		return int64(v), true
	case uint8:
		return int64(v), true
	case uint16:
		return int64(v), true
	case uint32:
		return int64(v), true
	case uint64:
		return int64(v), true
	default:
		return 0, false
	}
}

func uint64FromPDUStrict(pdu gosnmp.SnmpPDU) (uint64, bool) {
	if isAbsentPDUType(pdu.Type) {
		return 0, false
	}
	switch v := pdu.Value.(type) {
	case uint64:
		return v, true
	case uint:
		return uint64(v), true
	case uint32:
		return uint64(v), true
	case int:
		if v >= 0 {
			return uint64(v), true
		}
	case int32:
		if v >= 0 {
			return uint64(v), true
		}
	case int64:
		if v >= 0 {
			return uint64(v), true
		}
	}
	return 0, false
}

func bulkWalkSafe(client ClientInterface, oid string) []gosnmp.SnmpPDU {
	pdus, _ := client.BulkWalk(oid)
	return pdus
}

func lastOIDIndex(oid, prefix string) int {
	normOID := strings.TrimPrefix(oid, ".")
	normPrefix := strings.TrimPrefix(prefix, ".")
	suffix := strings.TrimPrefix(normOID, normPrefix+".")
	if suffix == normOID {
		return -1
	}
	// Only accept simple integer indices (no dots)
	if strings.Contains(suffix, ".") {
		return -1
	}
	idx, err := strconv.Atoi(suffix)
	if err != nil {
		return -1
	}
	return idx
}

func uint32FromPDU(pdu gosnmp.SnmpPDU) uint32 {
	switch v := pdu.Value.(type) {
	case uint32:
		return v
	case uint:
		return uint32(v)
	case int:
		if v >= 0 {
			return uint32(v)
		}
	case int32:
		if v >= 0 {
			return uint32(v)
		}
	}
	return 0
}

func int64FromPDU(pdu gosnmp.SnmpPDU) int64 {
	switch v := pdu.Value.(type) {
	case int:
		return int64(v)
	case int32:
		return int64(v)
	case int64:
		return v
	case uint:
		return int64(v)
	case uint32:
		return int64(v)
	case uint64:
		return int64(v)
	}
	return 0
}

func uint64FromPDU(pdu gosnmp.SnmpPDU) uint64 {
	switch v := pdu.Value.(type) {
	case uint64:
		return v
	case uint:
		return uint64(v)
	case uint32:
		return uint64(v)
	case int:
		if v >= 0 {
			return uint64(v)
		}
	case int64:
		if v >= 0 {
			return uint64(v)
		}
	}
	return 0
}

func float64FromPDU(pdu gosnmp.SnmpPDU) *float64 {
	switch v := pdu.Value.(type) {
	case float64:
		return &v
	case float32:
		value := float64(v)
		return &value
	case int:
		value := float64(v)
		return &value
	case int32:
		value := float64(v)
		return &value
	case int64:
		value := float64(v)
		return &value
	case uint:
		value := float64(v)
		return &value
	case uint32:
		value := float64(v)
		return &value
	case uint64:
		value := float64(v)
		return &value
	}
	return nil
}
