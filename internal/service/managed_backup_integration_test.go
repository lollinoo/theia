package service

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"filippo.io/age"
	"github.com/google/uuid"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/lollinoo/theia/internal/crypto"
	"github.com/lollinoo/theia/internal/domain"
	"github.com/lollinoo/theia/internal/instance"
	"github.com/lollinoo/theia/internal/repository/postgres"
)

type monitoringBackupFixture struct {
	snmpProfileID        string
	deviceID             string
	interfaceID          string
	savedLogQueryID      string
	datasourceID         string
	datasourceSecret     string
	dashboardID          string
	channelID            string
	channelSecret        string
	alertRuleID          string
	alertSilenceID       string
	alertInstanceID      string
	alertHistoryID       string
}

func seedMonitoringBackupFixture(ctx context.Context, db *sql.DB, keys *crypto.Keyring) (monitoringBackupFixture, error) {
	f := monitoringBackupFixture{
		snmpProfileID:    uuid.NewString(),
		deviceID:         uuid.NewString(),
		interfaceID:      uuid.NewString(),
		savedLogQueryID:  uuid.NewString(),
		datasourceID:     uuid.NewString(),
		datasourceSecret: `{"bearer_token":"ds-secret-token-123"}`,
		dashboardID:      uuid.NewString(),
		channelID:        uuid.NewString(),
		channelSecret:    `{"webhook_auth_header":"Bearer hook-secret-456"}`,
		alertRuleID:      uuid.NewString(),
		alertSilenceID:   uuid.NewString(),
		alertInstanceID:  uuid.NewString(),
		alertHistoryID:   uuid.NewString(),
	}

	// 000030: snmp_profiles, devices, interfaces monitoring columns.
	if _, err := db.ExecContext(ctx, `
		INSERT INTO snmp_profiles (
			id, name, description, credentials_json,
			dynamic_interfaces_enabled, dynamic_interface_regex, max_interface_series,
			created_at, updated_at
		) VALUES ($1, $2, 'backup test profile', '{}', TRUE, '^pppoe-.*', 128, now(), now())`,
		f.snmpProfileID, "mon-backup-profile-"+f.snmpProfileID[:8],
	); err != nil {
		return f, fmt.Errorf("seed snmp_profiles: %w", err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO devices (
			id, hostname, ip, vendor,
			dynamic_interfaces_enabled, dynamic_interface_regex, max_interface_series,
			created_at, updated_at
		) VALUES ($1, 'core-backup-1', '10.99.0.1', 'mikrotik', TRUE, '^vlan-.*', 256, now(), now())`,
		f.deviceID,
	); err != nil {
		return f, fmt.Errorf("seed devices: %w", err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO interfaces (
			id, device_id, if_index, if_name, if_descr, if_type,
			created_at, updated_at
		) VALUES ($1, $2, 1, 'ether1', 'Uplink 1', 6, now(), now())`,
		f.interfaceID, f.deviceID,
	); err != nil {
		return f, fmt.Errorf("seed interfaces: %w", err)
	}

	// 000031: verify all 6 monitoring permissions exist + seed monitoring_saved_log_queries.
	var permCount int
	if err := db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM permissions WHERE key IN (
			'monitoring:read', 'logs:read', 'dashboards:write',
			'alerts:manage', 'datasources:manage', 'monitoring:system:read'
		)`).Scan(&permCount); err != nil {
		return f, fmt.Errorf("count monitoring permissions: %w", err)
	}
	if permCount != 6 {
		return f, fmt.Errorf("monitoring permissions count = %d, want 6", permCount)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO monitoring_saved_log_queries (
			id, name, description, filters_json, is_shared, created_at, updated_at
		) VALUES ($1, 'RouterOS Errors', 'Backup test query', '{"severities":["error"]}'::jsonb, TRUE, now(), now())`,
		f.savedLogQueryID,
	); err != nil {
		return f, fmt.Errorf("seed monitoring_saved_log_queries: %w", err)
	}

	// 000032: monitoring_datasources with encrypted secret.
	encDS, err := keys.EncryptString(f.datasourceSecret)
	if err != nil {
		return f, fmt.Errorf("encrypt datasource secret: %w", err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO monitoring_datasources (
			id, uid, name, kind, type, url, is_system, is_default,
			auth_type, encrypted_secret, created_at, updated_at
		) VALUES ($1, 'custom-vm-backup', 'Custom VM Backup', 'metrics', 'victoriametrics', 'http://vm.internal:8428', FALSE, FALSE, 'bearer', $2, now(), now())`,
		f.datasourceID, encDS,
	); err != nil {
		return f, fmt.Errorf("seed monitoring_datasources: %w", err)
	}

	// 000033: custom monitoring_dashboards row.
	if _, err := db.ExecContext(ctx, `
		INSERT INTO monitoring_dashboards (
			id, uid, title, description, folder, tags_json, is_builtin, builtin_version,
			schema_version, spec_json, created_at, updated_at
		) VALUES ($1, 'custom-backup-dash', 'Custom Backup Dashboard', 'Persisted across restore', 'NOC', '["backup"]'::jsonb, FALSE, 0, 1, '{"panels":[]}'::jsonb, now(), now())`,
		f.dashboardID,
	); err != nil {
		return f, fmt.Errorf("seed monitoring_dashboards: %w", err)
	}

	// 000034: monitoring_notification_channels (encrypted secret) + rules/silences/instances/history.
	encChan, err := keys.EncryptString(f.channelSecret)
	if err != nil {
		return f, fmt.Errorf("encrypt notification channel secret: %w", err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO monitoring_notification_channels (
			id, name, type, enabled, config_json, encrypted_secret, created_at, updated_at
		) VALUES ($1, 'NOC Webhook Backup', 'webhook', TRUE, '{"url":"https://hooks.example.test/theia"}'::jsonb, $2, now(), now())`,
		f.channelID, encChan,
	); err != nil {
		return f, fmt.Errorf("seed monitoring_notification_channels: %w", err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO monitoring_alert_rules (
			id, uid, name, description, rule_group, kind, datasource_id, query_expr,
			condition_json, severity, channel_ids_json, is_builtin, builtin_version, created_at, updated_at
		) VALUES ($1, 'custom-cpu-backup', 'High CPU Backup Rule', 'Backup test rule', 'custom', 'metric', $2, 'theia_device_cpu_utilization_percent', '{"op":"gt","threshold":90}'::jsonb, 'critical', $3::jsonb, FALSE, 0, now(), now())`,
		f.alertRuleID, f.datasourceID, fmt.Sprintf("[%q]", f.channelID),
	); err != nil {
		return f, fmt.Errorf("seed monitoring_alert_rules: %w", err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO monitoring_alert_silences (
			id, comment, rule_id, device_id, matchers_json, starts_at, ends_at, created_at, updated_at
		) VALUES ($1, 'Planned maintenance window', $2, $3, '[{"name":"severity","op":"=","value":"critical"}]'::jsonb, now(), now() + interval '2 hours', now(), now())`,
		f.alertSilenceID, f.alertRuleID, f.deviceID,
	); err != nil {
		return f, fmt.Errorf("seed monitoring_alert_silences: %w", err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO monitoring_alert_instances (
			id, rule_id, fingerprint, state, severity, device_id, summary, value, firing_since, last_eval_at, updated_at
		) VALUES ($1, $2, 'fp-core-backup-1', 'firing', 'critical', $3, 'CPU above 90%', 94.5, now(), now(), now())`,
		f.alertInstanceID, f.alertRuleID, f.deviceID,
	); err != nil {
		return f, fmt.Errorf("seed monitoring_alert_instances: %w", err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO monitoring_alert_history (
			id, rule_id, rule_uid, rule_name, fingerprint, event_type, previous_state, state, severity, device_id, summary, value, created_at
		) VALUES ($1, $2, 'custom-cpu-backup', 'High CPU Backup Rule', 'fp-core-backup-1', 'firing', 'pending', 'firing', 'critical', $3, 'CPU above 90%', 94.5, now())`,
		f.alertHistoryID, f.alertRuleID, f.deviceID,
	); err != nil {
		return f, fmt.Errorf("seed monitoring_alert_history: %w", err)
	}

	return f, nil
}

func assertMonitoringBackupRestored(ctx context.Context, db *sql.DB, keys *crypto.Keyring, f monitoringBackupFixture) error {
	var (
		dynEnabled bool
		dynRegex   string
		maxSeries  int
		ifType     int
	)
	if err := db.QueryRowContext(ctx, `SELECT dynamic_interfaces_enabled, dynamic_interface_regex, max_interface_series FROM snmp_profiles WHERE id = $1`, f.snmpProfileID).
		Scan(&dynEnabled, &dynRegex, &maxSeries); err != nil {
		return fmt.Errorf("verify snmp_profiles: %w", err)
	}
	if !dynEnabled || dynRegex != "^pppoe-.*" || maxSeries != 128 {
		return fmt.Errorf("snmp_profiles monitoring fields mismatch: %v %q %d", dynEnabled, dynRegex, maxSeries)
	}
	if err := db.QueryRowContext(ctx, `SELECT dynamic_interfaces_enabled, dynamic_interface_regex, max_interface_series FROM devices WHERE id = $1`, f.deviceID).
		Scan(&dynEnabled, &dynRegex, &maxSeries); err != nil {
		return fmt.Errorf("verify devices: %w", err)
	}
	if !dynEnabled || dynRegex != "^vlan-.*" || maxSeries != 256 {
		return fmt.Errorf("devices monitoring fields mismatch: %v %q %d", dynEnabled, dynRegex, maxSeries)
	}
	if err := db.QueryRowContext(ctx, `SELECT if_type FROM interfaces WHERE id = $1`, f.interfaceID).Scan(&ifType); err != nil {
		return fmt.Errorf("verify interfaces: %w", err)
	}
	if ifType != 6 {
		return fmt.Errorf("interfaces.if_type = %d, want 6", ifType)
	}

	var savedQueryName string
	if err := db.QueryRowContext(ctx, `SELECT name FROM monitoring_saved_log_queries WHERE id = $1`, f.savedLogQueryID).Scan(&savedQueryName); err != nil {
		return fmt.Errorf("verify monitoring_saved_log_queries: %w", err)
	}
	if savedQueryName != "RouterOS Errors" {
		return fmt.Errorf("monitoring_saved_log_queries.name = %q, want RouterOS Errors", savedQueryName)
	}

	var encDS string
	if err := db.QueryRowContext(ctx, `SELECT encrypted_secret FROM monitoring_datasources WHERE id = $1`, f.datasourceID).Scan(&encDS); err != nil {
		return fmt.Errorf("verify monitoring_datasources: %w", err)
	}
	plainDS, err := keys.DecryptString(encDS)
	if err != nil || plainDS != f.datasourceSecret {
		return fmt.Errorf("monitoring_datasources secret mismatch: got %q err=%v", plainDS, err)
	}

	var dashUID string
	if err := db.QueryRowContext(ctx, `SELECT uid FROM monitoring_dashboards WHERE id = $1`, f.dashboardID).Scan(&dashUID); err != nil {
		return fmt.Errorf("verify monitoring_dashboards: %w", err)
	}
	if dashUID != "custom-backup-dash" {
		return fmt.Errorf("monitoring_dashboards.uid = %q, want custom-backup-dash", dashUID)
	}

	var encChan string
	if err := db.QueryRowContext(ctx, `SELECT encrypted_secret FROM monitoring_notification_channels WHERE id = $1`, f.channelID).Scan(&encChan); err != nil {
		return fmt.Errorf("verify monitoring_notification_channels: %w", err)
	}
	plainChan, err := keys.DecryptString(encChan)
	if err != nil || plainChan != f.channelSecret {
		return fmt.Errorf("monitoring_notification_channels secret mismatch: got %q err=%v", plainChan, err)
	}

	for table, id := range map[string]string{
		"monitoring_alert_rules":     f.alertRuleID,
		"monitoring_alert_silences":  f.alertSilenceID,
		"monitoring_alert_instances": f.alertInstanceID,
		"monitoring_alert_history":   f.alertHistoryID,
	} {
		var count int
		if err := db.QueryRowContext(ctx, fmt.Sprintf("SELECT COUNT(*) FROM %s WHERE id = $1", table), id).Scan(&count); err != nil {
			return fmt.Errorf("verify %s: %w", table, err)
		}
		if count != 1 {
			return fmt.Errorf("%s row %s missing after restore", table, id)
		}
	}
	return nil
}

// This test uses real PostgreSQL 18 binaries in the production backend image.
// No host database, live project volume, or external credentials are required.
func TestManagedBackupIntegration(t *testing.T) {
	if os.Getenv("THEIA_MAINTENANCE_INTEGRATION") != "1" {
		t.Skip("run make maintenance-test for isolated PostgreSQL integration")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err := withIsolatedPostgres(ctx, func(dsn string) error {
		db, err := postgres.OpenPrimaryDB(dsn)
		if err != nil {
			return err
		}
		defer db.Close()
		state, err := instance.Generate(time.Now())
		if err != nil {
			return err
		}
		identity, err := age.GenerateX25519Identity()
		if err != nil {
			return err
		}
		state.RecoveryRecipient = identity.Recipient().String()
		keys, err := state.Keyring()
		if err != nil {
			return err
		}
		if err := postgres.RunMigrations(db, keys); err != nil {
			return err
		}
		encrypted, err := keys.EncryptString("original-device-password")
		if err != nil {
			return err
		}
		if _, err := db.ExecContext(ctx, "INSERT INTO credential_profiles(id, name, encrypted_secret, created_at, updated_at) VALUES($1, $2, $3, now(), now())", uuid.NewString(), "recovery-test", encrypted); err != nil {
			return err
		}
		monitoringFixture, err := seedMonitoringBackupFixture(ctx, db, keys)
		if err != nil {
			return err
		}
		root := t.TempDir()
		caDir := filepath.Join(root, "certificates", "caddy", "pki", "authorities", "local")
		if err := os.MkdirAll(caDir, 0700); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(caDir, "root.key"), []byte("original-private-ca-key"), 0600); err != nil {
			return err
		}
		deviceDir := filepath.Join(root, "devices")
		if err := os.Mkdir(deviceDir, 0700); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(deviceDir, "device.cfg"), []byte("device-configuration"), 0600); err != nil {
			return err
		}
		// Seed synthetic VictoriaMetrics / VictoriaLogs data directories inside root; they must stay excluded from Instance Backup.
		for _, rel := range []string{filepath.Join("victoriametrics", "tsdb.bin"), filepath.Join("victorialogs", "logs.bin")} {
			full := filepath.Join(root, rel)
			if err := os.MkdirAll(filepath.Dir(full), 0700); err != nil {
				return err
			}
			if err := os.WriteFile(full, []byte("synthetic-tsdb-or-logs-data"), 0600); err != nil {
				return err
			}
		}
		store := instance.Store{Path: filepath.Join(root, "control", "secrets.json")}
		if err := store.Create(state); err != nil {
			return err
		}
		repo := postgres.NewInstanceBackupRepo(db)
		svc := NewInstanceBackupService(db, repo, postgres.NewSettingsRepo(db), filepath.Join(root, "archives"), deviceDir, filepath.Join(root, "known_hosts"), root, dsn, keys)
		svc.SetManagedState(store.Path)
		first, err := svc.Create(ctx)
		if err != nil {
			return err
		}
		if first.Status != domain.InstanceBackupStatusSuccess {
			t.Fatal("verified managed backup not successful")
		}
		if first.SizeBytes >= DefaultRestoreArchiveLimits.MaxCompressedBytes {
			return fmt.Errorf("managed backup size %d unexpectedly approached compressed limit %d", first.SizeBytes, DefaultRestoreArchiveLimits.MaxCompressedBytes)
		}
		if err := store.Update(func(s *instance.State) error {
			_, err := s.RotateCredentials(time.Now().Add(instance.CredentialRotationInterval), false)
			return err
		}); err != nil {
			return err
		}
		rotated, err := store.Load()
		if err != nil {
			return err
		}
		rotatedKeys, err := rotated.Keyring()
		if err != nil {
			return err
		}
		if err := postgres.RunMigrations(db, rotatedKeys); err != nil {
			return err
		}
		if err := VerifyStoredCredentials(ctx, db, rotatedKeys, true); err != nil {
			return err
		}
		// Verify both monitoring encrypted secrets were re-encrypted under rotated.ActiveKeyID and decrypt cleanly.
		for table, want := range map[string]struct {
			id    string
			plain string
		}{
			"monitoring_datasources":           {id: monitoringFixture.datasourceID, plain: monitoringFixture.datasourceSecret},
			"monitoring_notification_channels": {id: monitoringFixture.channelID, plain: monitoringFixture.channelSecret},
		} {
			var rotatedCipher string
			if err := db.QueryRowContext(ctx, fmt.Sprintf("SELECT encrypted_secret FROM %s WHERE id = $1", table), want.id).Scan(&rotatedCipher); err != nil {
				return fmt.Errorf("query rotated %s secret: %w", table, err)
			}
			if !strings.Contains(rotatedCipher, rotated.ActiveKeyID) {
				return fmt.Errorf("%s secret was not re-encrypted under active key %s", table, rotated.ActiveKeyID)
			}
			plain, err := rotatedKeys.DecryptString(rotatedCipher)
			if err != nil || plain != want.plain {
				return fmt.Errorf("rotated %s secret decrypt mismatch: got %q err=%v", table, plain, err)
			}
		}
		// Recover an archive made before rotation into a replacement isolated host DB.
		staging := t.TempDir()
		recovered, err := ExtractProtectedInstanceBackup(ctx, first.FilePath, staging, DefaultRestoreArchiveLimits, identity)
		if err != nil {
			return err
		}
		if err := filepath.Walk(staging, func(path string, _ os.FileInfo, err error) error {
			if err != nil {
				return err
			}
			if strings.Contains(path, "victoriametrics") || strings.Contains(path, "victorialogs") {
				return fmt.Errorf("staging archive unexpectedly contained monitoring data path: %s", path)
			}
			return nil
		}); err != nil {
			return err
		}
		recoveredKeys, err := recovered.Keyring()
		if err != nil {
			return err
		}
		if err := VerifyIsolatedPostgresDump(ctx, filepath.Join(staging, "database.dump"), recoveredKeys); err != nil {
			return err
		}
		recoveryFile := filepath.Join(t.TempDir(), "recovery.txt")
		if err := os.WriteFile(recoveryFile, []byte(identity.String()+"\n"), 0600); err != nil {
			return err
		}
		return withIsolatedPostgres(ctx, func(targetDSN string) error {
			targetRoot := t.TempDir()
			targetState, err := instance.Generate(time.Now())
			if err != nil {
				return err
			}
			targetState.DBDSN = targetDSN
			targetStore := instance.Store{Path: filepath.Join(targetRoot, "control", "state.json")}
			if err := targetStore.Create(targetState); err != nil {
				return err
			}
			maintenance := &Maintenance{StatePath: targetStore.Path, DataDir: filepath.Join(targetRoot, "data"), BackupDir: filepath.Join(targetRoot, "data", "archives"), DeviceBackupDir: filepath.Join(targetRoot, "data", "backups"), KnownHostsPath: filepath.Join(targetRoot, "data", "known_hosts"), DBDSN: targetDSN}
			if err := maintenance.Restore(ctx, first.FilePath, recoveryFile); err != nil {
				return err
			}
			targetKeys, err := targetStore.Load()
			if err != nil {
				return err
			}
			if targetKeys.ActiveKeyID != state.ActiveKeyID || targetKeys.DBDSN != targetDSN {
				return fmt.Errorf("restored keys or destination database connection were not preserved")
			}
			if err := maintenance.RequireVerifiedState(targetKeys.InstanceID, targetKeys.ActiveKeyID); err != nil {
				return err
			}
			got, err := os.ReadFile(filepath.Join(maintenance.DeviceBackupDir, "device.cfg"))
			if err != nil || string(got) != "device-configuration" {
				return fmt.Errorf("replacement-host restore lost device files")
			}
			ca, err := os.ReadFile(filepath.Join(maintenance.DataDir, "certificates", "caddy", "pki", "authorities", "local", "root.key"))
			if err != nil || string(ca) != "original-private-ca-key" {
				return fmt.Errorf("replacement-host restore lost the original CA")
			}
			for _, forbidden := range []string{"victoriametrics", "victorialogs"} {
				if _, err := os.Stat(filepath.Join(maintenance.DataDir, forbidden)); !os.IsNotExist(err) {
					return fmt.Errorf("restored DataDir unexpectedly contains %s", forbidden)
				}
			}
			targetDB, err := postgres.OpenPrimaryDB(targetDSN)
			if err != nil {
				return err
			}
			defer targetDB.Close()
			if err := assertMonitoringBackupRestored(ctx, targetDB, recoveredKeys, monitoringFixture); err != nil {
				return err
			}
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
}
