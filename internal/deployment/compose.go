package deployment

import (
	"fmt"
	"net"
	"path/filepath"
	"strings"

	"github.com/lollinoo/theia/internal/instance"
	"gopkg.in/yaml.v3"
)

// RenderCompose produces a complete deployment. Operational secrets travel only
// through private persistent mounts, and neither the API nor PostgreSQL is published.
func RenderCompose(dir string, c Config) ([]byte, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	if strings.Contains(dir, ":") || strings.Contains(dir, "$") {
		return nil, fmt.Errorf("deployment path cannot contain ':' or '$'")
	}
	control := filepath.Join(dir, "control")
	dataSource := filepath.Join(dir, "data")
	if c.DataBind != "" {
		dataSource = c.DataBind
	}
	if c.DataVolume != "" {
		dataSource = c.DataVolume
	}
	volumes := map[string]any{}
	if c.DataVolume != "" {
		volumes[c.DataVolume] = map[string]any{"external": true, "name": c.DataVolume}
	}
	if c.PostgresVolume != "" {
		volumes[c.PostgresVolume] = map[string]any{"external": true, "name": c.PostgresVolume}
	}
	backendEnv := map[string]string{
		"THEIA_INSTANCE_STATE":      "/control/state.json",
		"THEIA_DATA_DIR":            "/data",
		"THEIA_INSTANCE_BACKUP_DIR": "/data/instance-backups",
		"THEIA_DEPLOYMENT_ENV":      "production",
		"THEIA_ALLOWED_ORIGINS":     c.Origin(),
		"THEIA_LISTEN_ADDR":         ":8080",
		"THEIA_RELEASE_TAG":         c.Release,
	}
	backend := map[string]any{
		"image": c.BackendImage, "entrypoint": []string{"theia"}, "restart": "unless-stopped", "init": true,
		"environment": backendEnv,
		"volumes":     []string{control + ":/control", dataSource + ":/data"},
		"healthcheck": map[string]any{"test": []string{"CMD", "curl", "-fsS", "http://localhost:8080/readyz"}, "interval": "5s", "timeout": "4s", "retries": 12, "start_period": "10s"},
	}
	// Existing data volumes can carry certificates too. A subpath mount avoids
	// giving the frontend access to database artifacts or encrypted credentials.
	certificateMount := map[string]any{"type": "bind", "source": filepath.Join(dataSource, "certificates"), "target": "/data"}
	if c.DataVolume != "" {
		certificateMount = map[string]any{"type": "volume", "source": c.DataVolume, "target": "/data", "volume": map[string]any{"subpath": "certificates"}}
	}
	address := strings.TrimPrefix(c.Origin(), "https://")
	tlsDirective := ""
	switch c.TLSMode {
	case "internal":
		tlsDirective = "tls internal"
	case "external":
		tlsDirective = "tls /data/external/cert.pem /data/external/key.pem"
	case "proxy":
		address = ":80"
	}
	ports := []string{net.JoinHostPort(c.BindAddress, fmt.Sprint(c.HTTPPort)) + ":80"}
	if c.TLSMode != "proxy" {
		ports = append(ports, net.JoinHostPort(c.BindAddress, fmt.Sprint(c.HTTPSPort))+":"+fmt.Sprint(c.HTTPSPort))
	}
	frontend := map[string]any{
		"image": c.FrontendImage, "restart": "unless-stopped", "ports": ports,
		"environment": map[string]string{"THEIA_SITE_ADDRESS": address, "THEIA_TLS_DIRECTIVE": tlsDirective},
		"volumes":     []any{certificateMount, control + "/public:/status:ro"},
		"depends_on":  map[string]any{"backend": map[string]string{"condition": "service_healthy"}},
	}
	if len(c.TrustedProxies) > 0 {
		frontend["environment"].(map[string]string)["THEIA_TRUSTED_PROXIES"] = strings.Join(c.TrustedProxies, " ")
	}
	services := map[string]any{"backend": backend, "frontend": frontend}
	if !c.MonitoringDisabled {
		vmVol := "victoriametrics_data"
		if c.VictoriaMetricsVolume != "" {
			vmVol = c.VictoriaMetricsVolume
			volumes[vmVol] = map[string]any{"external": true, "name": vmVol}
		} else {
			volumes[vmVol] = map[string]any{}
		}
		vlVol := "victorialogs_data"
		if c.VictoriaLogsVolume != "" {
			vlVol = c.VictoriaLogsVolume
			volumes[vlVol] = map[string]any{"external": true, "name": vlVol}
		} else {
			volumes[vlVol] = map[string]any{}
		}
		services["victoriametrics"] = map[string]any{
			"image":   c.EffectiveVictoriaMetricsImage(),
			"restart": "unless-stopped",
			"command": []string{"-storageDataPath=/victoria-metrics-data", "-retentionPeriod=" + c.EffectiveMetricsRetention()},
			"volumes": []string{vmVol + ":/victoria-metrics-data"},
			"healthcheck": map[string]any{
				"test":         []string{"CMD", "/victoria-metrics-prod", "-healthcheck"},
				"interval":     "10s",
				"timeout":      "5s",
				"retries":      12,
				"start_period": "5s",
			},
		}
		services["victorialogs"] = map[string]any{
			"image":   c.EffectiveVictoriaLogsImage(),
			"restart": "unless-stopped",
			"command": []string{"-storageDataPath=/victoria-logs-data", "-retentionPeriod=" + c.EffectiveLogsRetention()},
			"volumes": []string{vlVol + ":/victoria-logs-data"},
			"healthcheck": map[string]any{
				"test":         []string{"CMD", "/victoria-logs-prod", "-healthcheck"},
				"interval":     "10s",
				"timeout":      "5s",
				"retries":      12,
				"start_period": "5s",
			},
		}
		backendEnv["THEIA_VICTORIAMETRICS_URL"] = "http://victoriametrics:8428"
		backendEnv["THEIA_VICTORIALOGS_URL"] = "http://victorialogs:9428"
		backendEnv["THEIA_MONITORING_METRICS_RETENTION"] = c.EffectiveMetricsRetention()
		backendEnv["THEIA_MONITORING_LOGS_RETENTION"] = c.EffectiveLogsRetention()
		backendEnv["THEIA_SYSLOG_UDP_ADDR"] = ":5514"
		backendEnv["THEIA_SYSLOG_TCP_ADDR"] = ":5514"

		var backendPorts []string
		if udp := c.EffectiveSyslogUDPPort(); udp > 0 {
			backendPorts = append(backendPorts, net.JoinHostPort(c.EffectiveSyslogBindAddr(), fmt.Sprint(udp))+":5514/udp")
		}
		if tcp := c.EffectiveSyslogTCPPort(); tcp > 0 {
			backendPorts = append(backendPorts, net.JoinHostPort(c.EffectiveSyslogBindAddr(), fmt.Sprint(tcp))+":5514/tcp")
		}
		if len(backendPorts) > 0 {
			backend["ports"] = backendPorts
		}
	}
	if c.BundledPostgres {
		pgSource := filepath.Join(dir, fmt.Sprintf("postgres-%d", c.PostgresMajor))
		if c.PostgresBind != "" {
			pgSource = c.PostgresBind
		}
		if c.PostgresVolume != "" {
			pgSource = c.PostgresVolume
		}
		pgTarget := "/var/lib/postgresql"
		if c.PostgresMajor == 17 {
			pgTarget += "/data"
		}
		user, database := c.PostgresUser, c.PostgresDatabase
		if user == "" {
			user = "theia"
		}
		if database == "" {
			database = "theia"
		}
		services["postgres"] = map[string]any{"image": fmt.Sprintf("postgres:%d-bookworm", c.PostgresMajor), "restart": "unless-stopped", "environment": map[string]string{"POSTGRES_USER": user, "POSTGRES_DB": database, "POSTGRES_PASSWORD_FILE": "/run/secrets/postgres_password"}, "secrets": []string{"postgres_password"}, "volumes": []string{pgSource + ":" + pgTarget}, "healthcheck": map[string]any{"test": []string{"CMD", "pg_isready", "-U", user, "-d", database}, "interval": "3s", "timeout": "3s", "retries": 30}}
		backend["depends_on"] = map[string]any{"postgres": map[string]string{"condition": "service_healthy"}}
	}
	compose := map[string]any{"name": c.Project, "services": services}
	if len(c.ExistingNetworks) > 0 {
		networks := map[string]any{"default": map[string]any{}}
		attached := append([]string{"default"}, c.ExistingNetworks...)
		backend["networks"], frontend["networks"] = attached, attached
		for _, network := range c.ExistingNetworks {
			networks[network] = map[string]any{"external": true, "name": network}
		}
		compose["networks"] = networks
	}
	if c.BundledPostgres {
		compose["secrets"] = map[string]any{"postgres_password": map[string]string{"file": filepath.Join(control, "postgres-password.txt")}}
	}
	if len(volumes) > 0 {
		compose["volumes"] = volumes
	}
	return yaml.Marshal(compose)
}

func WriteCompose(dir string, c Config) error {
	data, err := RenderCompose(dir, c)
	if err != nil {
		return err
	}
	return instance.WritePrivateFile(filepath.Join(dir, "compose.yaml"), data)
}
