package domain

// This file defines metrics domain contracts and lifecycle invariants.

import (
	"time"

	"github.com/google/uuid"
)

// DeviceSensor holds one named hardware sensor reading (e.g. RouterOS v7 mtxrGaugeTable).
type DeviceSensor struct {
	Name  string  `json:"name"`
	Unit  string  `json:"unit"` // "celsius", "volts", "rpm", "amps", "watts", "status"
	Value float64 `json:"value"`
}

// DeviceMetrics contains the latest metrics collected for a device.
type DeviceMetrics struct {
	DeviceID     uuid.UUID      `json:"device_id"`
	CPUPercent   *float64       `json:"cpu_percent"`
	MemPercent   *float64       `json:"mem_percent"`
	TempCelsius  *float64       `json:"temp_celsius"`
	VoltageVolts *float64       `json:"voltage_volts,omitempty"`
	UptimeSecs   *float64       `json:"uptime_secs"`
	Sensors      []DeviceSensor `json:"sensors,omitempty"`
	CollectedAt  time.Time      `json:"collected_at"`
}

// LinkMetrics contains interface throughput and utilization information.
type LinkMetrics struct {
	LinkID      string    `json:"link_id"`
	DeviceID    uuid.UUID `json:"device_id"`
	IfName      string    `json:"if_name"`
	TxBps       *float64  `json:"tx_bps"`
	RxBps       *float64  `json:"rx_bps"`
	Utilization *float64  `json:"utilization"`
	CollectedAt time.Time `json:"collected_at"`
}

// AlertState models a Prometheus alert affecting a device or link.
type AlertState struct {
	DeviceID  uuid.UUID `json:"device_id"`
	Instance  string    `json:"instance,omitempty"`
	Severity  string    `json:"severity"`
	AlertName string    `json:"alert_name"`
	State     string    `json:"state"`
	Summary   string    `json:"summary"`
}

// AlertStatus is the normalized alert severity shown in the UI.
type AlertStatus string

const (
	AlertStatusNormal   AlertStatus = "normal"
	AlertStatusDegraded AlertStatus = "degraded"
	AlertStatusDown     AlertStatus = "down"
)
