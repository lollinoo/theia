package domain

// This file defines device domain contracts and lifecycle invariants.

import (
	"errors"
	"time"

	"github.com/google/uuid"
)

// ErrDeviceAddressConflict reports an address already owned by another physical device.
var ErrDeviceAddressConflict = errors.New("device address conflict")

// ErrDeviceNotFound distinguishes an absent device from a failed repository read.
var ErrDeviceNotFound = errors.New("device not found")

// DeviceType represents the type of network device.
type DeviceType string

const (
	DeviceTypeRouter  DeviceType = "router"
	DeviceTypeSwitch  DeviceType = "switch"
	DeviceTypeAP      DeviceType = "ap"
	DeviceTypeVirtual DeviceType = "virtual"
	DeviceTypeUnknown DeviceType = "unknown"
)

// DeviceStatus represents the current operational status of a device.
type DeviceStatus string

const (
	DeviceStatusUp      DeviceStatus = "up"
	DeviceStatusDown    DeviceStatus = "down"
	DeviceStatusProbing DeviceStatus = "probing"
	DeviceStatusUnknown DeviceStatus = "unknown"
)

// MetricsSource indicates where live metrics are collected from for this device.
type MetricsSource string

const (
	MetricsSourcePrometheus             MetricsSource = "prometheus"
	MetricsSourceSNMP                   MetricsSource = "snmp"
	MetricsSourcePrometheusSNMPFallback MetricsSource = "prometheus_snmp_fallback"
	MetricsSourceNone                   MetricsSource = "none"
)

// TopologyDiscoveryMode controls whether static SNMP discovery should walk LLDP/CDP.
type TopologyDiscoveryMode string

const (
	TopologyDiscoveryModeInherit       TopologyDiscoveryMode = "inherit"
	TopologyDiscoveryModeOff           TopologyDiscoveryMode = "off"
	TopologyDiscoveryModeLLDP          TopologyDiscoveryMode = "lldp"
	TopologyDiscoveryModeLLDPCDP       TopologyDiscoveryMode = "lldp_cdp"
	TopologyDiscoveryModeBootstrapOnce TopologyDiscoveryMode = "bootstrap_once"
)

// TopologyBootstrapState tracks a one-shot discovery window for bootstrap/manual runs.
type TopologyBootstrapState string

const (
	TopologyBootstrapStateIdle              TopologyBootstrapState = "idle"
	TopologyBootstrapStatePending           TopologyBootstrapState = "pending"
	TopologyBootstrapStateFollowupScheduled TopologyBootstrapState = "followup_scheduled"
	TopologyBootstrapStateCompleted         TopologyBootstrapState = "completed"
)

// NormalizeTopologyDiscoveryMode returns a normalized topology discovery mode value for the domain model.
func NormalizeTopologyDiscoveryMode(mode TopologyDiscoveryMode, fallback TopologyDiscoveryMode) TopologyDiscoveryMode {
	switch mode {
	case TopologyDiscoveryModeInherit,
		TopologyDiscoveryModeOff,
		TopologyDiscoveryModeLLDP,
		TopologyDiscoveryModeLLDPCDP,
		TopologyDiscoveryModeBootstrapOnce:
		return mode
	case "":
		if fallback != "" {
			return fallback
		}
		return TopologyDiscoveryModeInherit
	default:
		if fallback != "" {
			return fallback
		}
		return TopologyDiscoveryModeInherit
	}
}

// NormalizeTopologyBootstrapState returns a normalized topology bootstrap state value for the domain model.
func NormalizeTopologyBootstrapState(state TopologyBootstrapState) TopologyBootstrapState {
	switch state {
	case TopologyBootstrapStateIdle,
		TopologyBootstrapStatePending,
		TopologyBootstrapStateFollowupScheduled,
		TopologyBootstrapStateCompleted:
		return state
	default:
		return TopologyBootstrapStateIdle
	}
}

func ResolveTopologyDiscoveryMode(device *Device, defaultMode TopologyDiscoveryMode) TopologyDiscoveryMode {
	defaultMode = NormalizeTopologyDiscoveryMode(defaultMode, TopologyDiscoveryModeLLDPCDP)
	if device == nil {
		return defaultMode
	}
	switch NormalizeTopologyBootstrapState(device.TopologyBootstrapState) {
	case TopologyBootstrapStatePending, TopologyBootstrapStateFollowupScheduled:
		return TopologyDiscoveryModeBootstrapOnce
	}

	mode := NormalizeTopologyDiscoveryMode(device.TopologyDiscoveryMode, TopologyDiscoveryModeInherit)
	if mode == TopologyDiscoveryModeInherit {
		mode = defaultMode
	}
	if mode == TopologyDiscoveryModeBootstrapOnce &&
		NormalizeTopologyBootstrapState(device.TopologyBootstrapState) == TopologyBootstrapStateCompleted {
		return TopologyDiscoveryModeOff
	}
	return mode
}

// SNMPVersion indicates which SNMP version is configured.
type SNMPVersion string

const (
	SNMPVersionV2c SNMPVersion = "2c"
	SNMPVersionV3  SNMPVersion = "3"
)

// SNMPv2cCredentials holds SNMP v2c authentication data.
type SNMPv2cCredentials struct {
	Community string `json:"community" yaml:"community"`
}

// SNMPv3Credentials holds SNMP v3 authentication and privacy data.
type SNMPv3Credentials struct {
	Username      string `json:"username" yaml:"username"`
	AuthProtocol  string `json:"auth_protocol" yaml:"auth_protocol"` // MD5, SHA
	AuthPassword  string `json:"auth_password" yaml:"auth_password"`
	PrivProtocol  string `json:"priv_protocol" yaml:"priv_protocol"` // DES, AES
	PrivPassword  string `json:"priv_password" yaml:"priv_password"`
	SecurityLevel string `json:"security_level" yaml:"security_level"` // noAuthNoPriv, authNoPriv, authPriv
}

// SNMPCredentials wraps both v2c and v3 credential options.
type SNMPCredentials struct {
	Version SNMPVersion         `json:"version" yaml:"version"`
	V2c     *SNMPv2cCredentials `json:"v2c,omitempty" yaml:"v2c,omitempty"`
	V3      *SNMPv3Credentials  `json:"v3,omitempty" yaml:"v3,omitempty"`
}

// Interface represents a network interface on a device.
type Interface struct {
	ID          uuid.UUID `json:"id"`
	DeviceID    uuid.UUID `json:"device_id"`
	IfIndex     int       `json:"if_index"`
	IfName      string    `json:"if_name"`
	IfDescr     string    `json:"if_descr"`
	IfType      int       `json:"if_type"`
	Speed       int64     `json:"speed"` // bits per second
	AdminStatus string    `json:"admin_status"`
	OperStatus  string    `json:"oper_status"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// DeviceAddressRole classifies how a device address should be used.
type DeviceAddressRole string

const (
	DeviceAddressRolePrimary    DeviceAddressRole = "primary"
	DeviceAddressRoleManagement DeviceAddressRole = "management"
	DeviceAddressRoleBackup     DeviceAddressRole = "backup"
	DeviceAddressRoleMonitoring DeviceAddressRole = "monitoring"
	DeviceAddressRoleOther      DeviceAddressRole = "other"
)

// DeviceAddress is one reachable address associated with a device.
type DeviceAddress struct {
	ID         uuid.UUID         `json:"id"`
	DeviceID   uuid.UUID         `json:"device_id"`
	Address    string            `json:"address"`
	Label      string            `json:"label"`
	Role       DeviceAddressRole `json:"role"`
	IsPrimary  bool              `json:"is_primary"`
	Priority   int               `json:"priority"`
	ProbePorts []int             `json:"probe_ports"`
	CreatedAt  time.Time         `json:"created_at"`
	UpdatedAt  time.Time         `json:"updated_at"`
}

// Device represents a managed or discovered network device.
type Device struct {
	ID                             uuid.UUID              `json:"id"`
	Hostname                       string                 `json:"hostname"`
	IP                             string                 `json:"ip"`
	Notes                          *string                `json:"notes"`
	SNMPCredentials                SNMPCredentials        `json:"snmp_credentials"`
	DeviceType                     DeviceType             `json:"device_type"`
	PollClass                      PollClass              `json:"poll_class"`
	PollIntervalOverride           *int                   `json:"poll_interval_override"`
	PollingEnabled                 *bool                  `json:"polling_enabled"`
	Status                         DeviceStatus           `json:"status"`
	SysName                        string                 `json:"sys_name"`
	SysDescr                       string                 `json:"sys_descr"`
	SysObjectID                    string                 `json:"sys_object_id"`
	HardwareModel                  string                 `json:"hardware_model"`
	OSVersion                      string                 `json:"os_version"`
	Vendor                         string                 `json:"vendor"`  // vendor name from vendor registry (e.g. "mikrotik", "default")
	Managed                        bool                   `json:"managed"` // true=user-added, false=discovered placeholder
	Tags                           map[string]string      `json:"tags"`
	Interfaces                     []Interface            `json:"interfaces"`
	Addresses                      []DeviceAddress        `json:"addresses"`
	ProbePorts                     []int                  `json:"probe_ports"`
	AreaIDs                        []uuid.UUID            `json:"area_ids"`
	MetricsSource                  MetricsSource          `json:"metrics_source"`
	PrometheusLabelName            string                 `json:"prometheus_label_name"`
	PrometheusLabelValue           string                 `json:"prometheus_label_value"`
	DynamicInterfacesEnabled       *bool                  `json:"dynamic_interfaces_enabled"`
	DynamicInterfaceRegex          string                 `json:"dynamic_interface_regex"`
	MaxInterfaceSeries             int                    `json:"max_interface_series"`
	TopologyDiscoveryMode          TopologyDiscoveryMode  `json:"topology_discovery_mode"`
	EffectiveTopologyDiscoveryMode TopologyDiscoveryMode  `json:"effective_topology_discovery_mode"`
	TopologyBootstrapState         TopologyBootstrapState `json:"topology_bootstrap_state"`
	LastTopologyDiscoveryAt        *time.Time             `json:"last_topology_discovery_at"`
	LastTopologyDiscoveryResult    string                 `json:"last_topology_discovery_result"`
	CreatedAt                      time.Time              `json:"created_at"`
	UpdatedAt                      time.Time              `json:"updated_at"`
}

func DevicePollingEnabled(device Device) bool {
	return device.PollingEnabled == nil || *device.PollingEnabled
}

// NormalizeDevicePollingEnabled returns a normalized device polling enabled value for the domain model.
func NormalizeDevicePollingEnabled(device *Device) {
	if device == nil || device.PollingEnabled != nil {
		return
	}
	enabled := true
	device.PollingEnabled = &enabled
}

// DeviceRepository defines persistence operations for devices.
type DeviceRepository interface {
	Create(device *Device) error
	GetByID(id uuid.UUID) (*Device, error)
	GetByIP(ip string) (*Device, error)
	GetByAddress(address string) (*Device, error)
	GetDeviceAddresses(deviceID uuid.UUID) ([]DeviceAddress, error)
	ReplaceDeviceAddresses(deviceID uuid.UUID, addresses []DeviceAddress) error
	FindAddressConflict(address string, deviceType DeviceType, excludeID uuid.UUID) (*Device, error)
	// FindPhysicalVirtualIPConflict returns a device with the same address and
	// opposite virtualness, excluding the supplied device ID when non-zero.
	FindPhysicalVirtualIPConflict(ip string, deviceType DeviceType, excludeID uuid.UUID) (*Device, error)
	GetBySysName(sysName string) (*Device, error)
	GetAll() ([]Device, error)
	Update(device *Device) error
	// UpdateStatus changes runtime status without rewriting configuration or relationships.
	// A successful Prometheus probe also refreshes the derived poll class when no override is set.
	UpdateStatus(id uuid.UUID, status DeviceStatus) error
	Delete(id uuid.UUID) error
}
