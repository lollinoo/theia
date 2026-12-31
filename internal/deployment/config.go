// Package deployment is the host adapter for the shared instance maintenance
// engine. It generates a self-contained Compose deployment without source tools.
package deployment

import (
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/lollinoo/theia/internal/instance"
)

const (
	ConfigVersion = 1

	// DefaultVictoriaMetricsImage is the pinned VictoriaMetrics release provisioned by managed deployments.
	DefaultVictoriaMetricsImage = "victoriametrics/victoria-metrics:v1.159.0"
	// DefaultVictoriaLogsImage is the pinned VictoriaLogs release provisioned by managed deployments.
	DefaultVictoriaLogsImage = "victoriametrics/victoria-logs:v1.57.0"
	// DefaultMonitoringRetention is the default metrics and logs retention window.
	DefaultMonitoringRetention = "90d"
	// DefaultSyslogBindAddress binds managed Docker Syslog listeners to loopback unless explicitly opened.
	DefaultSyslogBindAddress = "127.0.0.1"
	// DefaultSyslogPort is the default UDP and TCP Syslog receiver port.
	DefaultSyslogPort = 5514
	// DefaultSyslogServiceType is the default Kubernetes Service type for the Syslog receiver.
	DefaultSyslogServiceType = "ClusterIP"
)

// IntPtr returns a pointer to v for optional integer configuration fields.
func IntPtr(v int) *int { return &v }

// Config contains deployment coordinates, never passwords or private keys.
type Config struct {
	Version               int      `json:"version"`
	Project               string   `json:"project"`
	Release               string   `json:"release"`
	BackendImage          string   `json:"backend_image"`
	FrontendImage         string   `json:"frontend_image"`
	Hostname              string   `json:"hostname"`
	TLSMode               string   `json:"tls_mode"`
	HTTPPort              int      `json:"http_port"`
	HTTPSPort             int      `json:"https_port"`
	BindAddress           string   `json:"bind_address"`
	TrustedProxies        []string `json:"trusted_proxies,omitempty"`
	BundledPostgres       bool     `json:"bundled_postgres"`
	PostgresMajor         int      `json:"postgres_major"`
	DataVolume            string   `json:"data_volume,omitempty"`
	PostgresVolume        string   `json:"postgres_volume,omitempty"`
	PostgresBind          string   `json:"postgres_bind,omitempty"`
	DataBind              string   `json:"data_bind,omitempty"`
	PostgresUser          string   `json:"postgres_user,omitempty"`
	PostgresDatabase      string   `json:"postgres_database,omitempty"`
	ExistingNetworks      []string `json:"existing_networks,omitempty"`
	MonitoringDisabled    bool     `json:"monitoring_disabled,omitempty"`
	VictoriaMetricsImage  string   `json:"victoriametrics_image,omitempty"`
	VictoriaLogsImage     string   `json:"victorialogs_image,omitempty"`
	MetricsRetention      string   `json:"metrics_retention,omitempty"`
	LogsRetention         string   `json:"logs_retention,omitempty"`
	VictoriaMetricsVolume string   `json:"victoriametrics_volume,omitempty"`
	VictoriaLogsVolume    string   `json:"victorialogs_volume,omitempty"`
	SyslogBindAddr        string   `json:"syslog_bind_address,omitempty"`
	SyslogUDPPort         *int     `json:"syslog_udp_port,omitempty"`
	SyslogTCPPort         *int     `json:"syslog_tcp_port,omitempty"`
}

var releasePattern = regexp.MustCompile(`^v?[0-9]+\.[0-9]+\.[0-9]+(?:[-+][A-Za-z0-9.-]+)?$`)
var imagePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9./_:@-]*$`)
var hostnamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]*$`)
var projectPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)
var monitoringRetentionPattern = regexp.MustCompile(`^[1-9][0-9]*[hdwy]$`)

// EffectiveVictoriaMetricsImage returns the configured VictoriaMetrics image or the pinned default.
func (c Config) EffectiveVictoriaMetricsImage() string {
	if c.VictoriaMetricsImage != "" {
		return c.VictoriaMetricsImage
	}
	return DefaultVictoriaMetricsImage
}

// EffectiveVictoriaLogsImage returns the configured VictoriaLogs image or the pinned default.
func (c Config) EffectiveVictoriaLogsImage() string {
	if c.VictoriaLogsImage != "" {
		return c.VictoriaLogsImage
	}
	return DefaultVictoriaLogsImage
}

// EffectiveMetricsRetention returns the configured metrics retention or the default window.
func (c Config) EffectiveMetricsRetention() string {
	if c.MetricsRetention != "" {
		return c.MetricsRetention
	}
	return DefaultMonitoringRetention
}

// EffectiveLogsRetention returns the configured logs retention or the default window.
func (c Config) EffectiveLogsRetention() string {
	if c.LogsRetention != "" {
		return c.LogsRetention
	}
	return DefaultMonitoringRetention
}

// EffectiveSyslogBindAddr returns the configured Syslog bind address or loopback by default.
func (c Config) EffectiveSyslogBindAddr() string {
	if c.SyslogBindAddr != "" {
		return c.SyslogBindAddr
	}
	return DefaultSyslogBindAddress
}

// EffectiveSyslogUDPPort returns the configured Syslog UDP port, defaulting to 5514 when omitted.
func (c Config) EffectiveSyslogUDPPort() int {
	if c.SyslogUDPPort != nil {
		return *c.SyslogUDPPort
	}
	return DefaultSyslogPort
}

// EffectiveSyslogTCPPort returns the configured Syslog TCP port, defaulting to 5514 when omitted.
func (c Config) EffectiveSyslogTCPPort() int {
	if c.SyslogTCPPort != nil {
		return *c.SyslogTCPPort
	}
	return DefaultSyslogPort
}

func validatePinnedImage(image string) error {
	parts := strings.Split(image, "/")
	last := parts[len(parts)-1]
	if !imagePattern.MatchString(image) || !strings.Contains(last, ":") || strings.HasSuffix(image, ":") ||
		strings.HasSuffix(image, ":latest") || strings.HasSuffix(image, ":master") || strings.HasSuffix(image, ":main") {
		return fmt.Errorf("deployment images must have explicit release tags or digests")
	}
	return nil
}

func validateMonitoringRetention(value string) error {
	if value == "" {
		return nil
	}
	if !monitoringRetentionPattern.MatchString(value) {
		return fmt.Errorf("monitoring retention must be a positive duration of at least 1d (such as 24h, 30d, 90d, 12w or 1y)")
	}
	if strings.HasSuffix(value, "h") {
		hours, err := strconv.Atoi(strings.TrimSuffix(value, "h"))
		if err != nil || hours < 24 {
			return fmt.Errorf("monitoring retention must be a positive duration of at least 1d (such as 24h, 30d, 90d, 12w or 1y)")
		}
	}
	return nil
}

func validateOptionalPort(port *int) error {
	if port != nil && (*port < 0 || *port > 65535) {
		return fmt.Errorf("port must be between 0 and 65535")
	}
	return nil
}

func (c Config) Validate() error {
	if c.Version != ConfigVersion || !projectPattern.MatchString(c.Project) {
		return fmt.Errorf("invalid deployment identity or version")
	}
	if !releasePattern.MatchString(c.Release) {
		return fmt.Errorf("an explicit versioned release is required, for example v1.8.0")
	}
	for _, image := range []string{c.BackendImage, c.FrontendImage} {
		if err := validatePinnedImage(image); err != nil {
			return err
		}
	}
	for _, image := range []string{c.VictoriaMetricsImage, c.VictoriaLogsImage} {
		if image != "" {
			if err := validatePinnedImage(image); err != nil {
				return err
			}
		}
	}
	if err := validateMonitoringRetention(c.MetricsRetention); err != nil {
		return err
	}
	if err := validateMonitoringRetention(c.LogsRetention); err != nil {
		return err
	}
	if c.SyslogBindAddr != "" && net.ParseIP(c.SyslogBindAddr) == nil {
		return fmt.Errorf("syslog bind address must be an IP address")
	}
	if err := validateOptionalPort(c.SyslogUDPPort); err != nil {
		return err
	}
	if err := validateOptionalPort(c.SyslogTCPPort); err != nil {
		return err
	}
	if !hostnamePattern.MatchString(c.Hostname) && net.ParseIP(c.Hostname) == nil {
		return fmt.Errorf("hostname must be a DNS name or IP address")
	}
	if c.HTTPPort < 1 || c.HTTPPort > 65535 || c.HTTPSPort < 1 || c.HTTPSPort > 65535 || c.HTTPPort == c.HTTPSPort {
		return fmt.Errorf("HTTP and HTTPS ports must be distinct valid ports")
	}
	if net.ParseIP(c.BindAddress) == nil {
		return fmt.Errorf("bind address must be an IP address")
	}
	switch c.TLSMode {
	case "auto", "internal", "external", "proxy":
	default:
		return fmt.Errorf("TLS mode must be auto, internal, external or proxy")
	}
	for _, cidr := range c.TrustedProxies {
		if _, _, err := net.ParseCIDR(cidr); err != nil {
			return fmt.Errorf("trusted proxy must be an explicit CIDR")
		}
	}
	if c.PostgresMajor != 17 && c.PostgresMajor != 18 {
		return fmt.Errorf("supported PostgreSQL versions are 17 and 18")
	}
	effectiveVolumes := []string{c.DataVolume, c.PostgresVolume, c.VictoriaMetricsVolume, c.VictoriaLogsVolume}
	for _, volume := range effectiveVolumes {
		if volume != "" && !projectPattern.MatchString(volume) {
			return fmt.Errorf("invalid existing volume name")
		}
	}
	if !c.MonitoringDisabled {
		if effectiveVolumes[2] == "" {
			effectiveVolumes[2] = "victoriametrics_data"
		}
		if effectiveVolumes[3] == "" {
			effectiveVolumes[3] = "victorialogs_data"
		}
	}
	seenVolumes := map[string]struct{}{}
	for _, volume := range effectiveVolumes {
		if volume == "" {
			continue
		}
		if _, exists := seenVolumes[volume]; exists {
			return fmt.Errorf("existing volume names must be distinct")
		}
		seenVolumes[volume] = struct{}{}
	}
	for _, network := range c.ExistingNetworks {
		if !projectPattern.MatchString(network) {
			return fmt.Errorf("invalid original network name")
		}
	}
	for _, source := range []string{c.PostgresBind, c.DataBind} {
		if source != "" && (!filepath.IsAbs(source) || strings.ContainsAny(source, "\r\n:$")) {
			return fmt.Errorf("existing bind sources must be absolute, mountable paths")
		}
	}
	if c.PostgresVolume != "" && c.PostgresBind != "" || c.DataVolume != "" && c.DataBind != "" {
		return fmt.Errorf("specify either a volume or bind source")
	}
	for _, name := range []string{c.PostgresUser, c.PostgresDatabase} {
		if len(name) > 63 || strings.ContainsAny(name, "\r\n\x00") {
			return fmt.Errorf("invalid PostgreSQL user or database name")
		}
	}
	return nil
}

func (c Config) Origin() string {
	host := c.Hostname
	if c.HTTPSPort != 443 {
		host = net.JoinHostPort(host, fmt.Sprint(c.HTTPSPort))
	} else if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return (&url.URL{Scheme: "https", Host: host}).String()
}

func configPath(dir string) string { return filepath.Join(dir, "control", "deployment.json") }
func StatePath(dir string) string  { return filepath.Join(dir, "control", "state.json") }

func SaveConfig(dir string, c Config) error {
	if err := c.Validate(); err != nil {
		return err
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return instance.WritePrivateFile(configPath(dir), append(data, '\n'))
}

func LoadConfig(dir string) (*Config, error) {
	f, err := os.Open(configPath(dir))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var c Config
	d := json.NewDecoder(f)
	d.DisallowUnknownFields()
	if err := d.Decode(&c); err != nil {
		return nil, fmt.Errorf("invalid deployment configuration")
	}
	return &c, c.Validate()
}

func selectTLS(hostname, mode string) string {
	if mode != "" {
		return mode
	}
	if net.ParseIP(hostname) != nil || !strings.Contains(hostname, ".") || strings.HasSuffix(hostname, ".local") || strings.HasSuffix(hostname, ".lan") || strings.HasSuffix(hostname, ".internal") {
		return "internal"
	}
	return "auto"
}
