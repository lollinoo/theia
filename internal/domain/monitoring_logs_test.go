package domain

// This file exercises monitoring log settings and ADR-0007 RBAC permission contracts.

import (
	"fmt"
	"strings"
	"testing"
)

func TestSyslogRuntimeSettingsValidate(t *testing.T) {
	t.Run("defaults are valid", func(t *testing.T) {
		got, err := DefaultSyslogRuntimeSettings().Validate()
		if err != nil {
			t.Fatalf("DefaultSyslogRuntimeSettings().Validate() error = %v", err)
		}
		if got.UnknownIPPolicy != SyslogUnknownIPPolicyDrop {
			t.Fatalf("UnknownIPPolicy = %q, want %q", got.UnknownIPPolicy, SyslogUnknownIPPolicyDrop)
		}
		if got.RateLimitPerIP != DefaultSyslogRateLimitPerIP || got.RateBurstPerIP != DefaultSyslogRateBurstPerIP {
			t.Fatalf("rate defaults = %d/%d, want %d/%d", got.RateLimitPerIP, got.RateBurstPerIP, DefaultSyslogRateLimitPerIP, DefaultSyslogRateBurstPerIP)
		}
		if len(got.AllowedCIDRs) != 0 {
			t.Fatalf("AllowedCIDRs = %v, want empty", got.AllowedCIDRs)
		}
	})

	t.Run("normalizes policy and deduplicates masked CIDRs", func(t *testing.T) {
		in := SyslogRuntimeSettings{
			UnknownIPPolicy: "  AlLoWlIsT ",
			AllowedCIDRs:    []string{" 10.0.1.5/24 ", "", "10.0.1.99/24", "2001:db8::1/32"},
			RateLimitPerIP:  100,
			RateBurstPerIP:  100,
			AppLogsEnabled:  true,
		}
		got, err := in.Validate()
		if err != nil {
			t.Fatalf("Validate() error = %v", err)
		}
		if got.UnknownIPPolicy != SyslogUnknownIPPolicyAllowlist {
			t.Fatalf("UnknownIPPolicy = %q, want %q", got.UnknownIPPolicy, SyslogUnknownIPPolicyAllowlist)
		}
		wantCIDRs := []string{"10.0.1.0/24", "2001:db8::/32"}
		if strings.Join(got.AllowedCIDRs, ",") != strings.Join(wantCIDRs, ",") {
			t.Fatalf("AllowedCIDRs = %v, want %v", got.AllowedCIDRs, wantCIDRs)
		}
		if !got.AppLogsEnabled {
			t.Fatal("AppLogsEnabled = false, want true")
		}
	})

	t.Run("allows zero unlimited rate with zero or positive burst", func(t *testing.T) {
		for _, burst := range []int{0, 50} {
			got, err := (SyslogRuntimeSettings{
				UnknownIPPolicy: SyslogUnknownIPPolicyDrop,
				RateLimitPerIP:  0,
				RateBurstPerIP:  burst,
			}).Validate()
			if err != nil {
				t.Fatalf("Validate(rate=0, burst=%d) error = %v", burst, err)
			}
			if got.RateLimitPerIP != 0 || got.RateBurstPerIP != burst {
				t.Fatalf("got rate/burst = %d/%d, want 0/%d", got.RateLimitPerIP, got.RateBurstPerIP, burst)
			}
		}
	})

	t.Run("accepts exactly SyslogMaxAllowedCIDRs unique CIDRs", func(t *testing.T) {
		cidrs := make([]string, 0, SyslogMaxAllowedCIDRs)
		for i := 0; i < SyslogMaxAllowedCIDRs; i++ {
			cidrs = append(cidrs, fmt.Sprintf("10.1.%d.0/24", i))
		}
		got, err := (SyslogRuntimeSettings{
			UnknownIPPolicy: SyslogUnknownIPPolicyAllowlist,
			AllowedCIDRs:    cidrs,
			RateLimitPerIP:  10,
			RateBurstPerIP:  20,
		}).Validate()
		if err != nil {
			t.Fatalf("Validate(64 CIDRs) error = %v", err)
		}
		if len(got.AllowedCIDRs) != SyslogMaxAllowedCIDRs {
			t.Fatalf("len(AllowedCIDRs) = %d, want %d", len(got.AllowedCIDRs), SyslogMaxAllowedCIDRs)
		}
	})

	t.Run("rejects invalid settings", func(t *testing.T) {
		tooMany := make([]string, 0, SyslogMaxAllowedCIDRs+1)
		for i := 0; i <= SyslogMaxAllowedCIDRs; i++ {
			tooMany = append(tooMany, fmt.Sprintf("10.2.%d.0/24", i))
		}
		tests := []struct {
			name    string
			in      SyslogRuntimeSettings
			wantErr string
		}{
			{
				name: "invalid policy",
				in: SyslogRuntimeSettings{
					UnknownIPPolicy: "accept_all",
					RateLimitPerIP:  10,
					RateBurstPerIP:  20,
				},
				wantErr: "unknown_ip_policy",
			},
			{
				name: "empty policy",
				in: SyslogRuntimeSettings{
					UnknownIPPolicy: " ",
				},
				wantErr: "unknown_ip_policy",
			},
			{
				name: "invalid CIDR",
				in: SyslogRuntimeSettings{
					UnknownIPPolicy: SyslogUnknownIPPolicyAllowlist,
					AllowedCIDRs:    []string{"10.0.0.1"},
					RateLimitPerIP:  10,
					RateBurstPerIP:  20,
				},
				wantErr: "invalid CIDR",
			},
			{
				name: "too many CIDRs",
				in: SyslogRuntimeSettings{
					UnknownIPPolicy: SyslogUnknownIPPolicyAllowlist,
					AllowedCIDRs:    tooMany,
					RateLimitPerIP:  10,
					RateBurstPerIP:  20,
				},
				wantErr: "cannot exceed 64",
			},
			{
				name: "burst below rate when rate > 0",
				in: SyslogRuntimeSettings{
					UnknownIPPolicy: SyslogUnknownIPPolicyDrop,
					RateLimitPerIP:  100,
					RateBurstPerIP:  99,
				},
				wantErr: "must be >= rate_limit_per_ip",
			},
			{
				name: "negative rate limit",
				in: SyslogRuntimeSettings{
					UnknownIPPolicy: SyslogUnknownIPPolicyDrop,
					RateLimitPerIP:  -1,
					RateBurstPerIP:  10,
				},
				wantErr: "rate_limit_per_ip",
			},
			{
				name: "rate limit exceeds max",
				in: SyslogRuntimeSettings{
					UnknownIPPolicy: SyslogUnknownIPPolicyDrop,
					RateLimitPerIP:  SyslogMaxRateLimitPerIP + 1,
					RateBurstPerIP:  SyslogMaxRateLimitPerIP + 1,
				},
				wantErr: "rate_limit_per_ip",
			},
			{
				name: "negative burst",
				in: SyslogRuntimeSettings{
					UnknownIPPolicy: SyslogUnknownIPPolicyDrop,
					RateLimitPerIP:  0,
					RateBurstPerIP:  -1,
				},
				wantErr: "rate_burst_per_ip",
			},
			{
				name: "burst exceeds max",
				in: SyslogRuntimeSettings{
					UnknownIPPolicy: SyslogUnknownIPPolicyDrop,
					RateLimitPerIP:  10,
					RateBurstPerIP:  SyslogMaxRateBurstPerIP + 1,
				},
				wantErr: "rate_burst_per_ip",
			},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				_, err := tt.in.Validate()
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("Validate() error = %v, want substring %q", err, tt.wantErr)
				}
			})
		}
	})
}

func TestParseAndFormatSyslogAllowedCIDRsCSV(t *testing.T) {
	empty, prefixes, err := ParseSyslogAllowedCIDRsCSV("   ")
	if err != nil {
		t.Fatalf("ParseSyslogAllowedCIDRsCSV(empty) error = %v", err)
	}
	if len(empty) != 0 || len(prefixes) != 0 {
		t.Fatalf("got %v, %v; want empty", empty, prefixes)
	}

	got, prefixes, err := ParseSyslogAllowedCIDRsCSV("192.168.10.7/24, 10.0.0.1/8, 192.168.10.9/24")
	if err != nil {
		t.Fatalf("ParseSyslogAllowedCIDRsCSV() error = %v", err)
	}
	if len(prefixes) != 2 {
		t.Fatalf("len(prefixes) = %d, want 2", len(prefixes))
	}
	if formatted := FormatSyslogAllowedCIDRsCSV(got); formatted != "192.168.10.0/24,10.0.0.0/8" {
		t.Fatalf("FormatSyslogAllowedCIDRsCSV() = %q, want %q", formatted, "192.168.10.0/24,10.0.0.0/8")
	}
}

func TestSystemPermissionsAndRoleMatrixADR0007(t *testing.T) {
	perms := SystemPermissions()
	seen := make(map[string]SystemPermission, len(perms))
	for _, perm := range perms {
		if _, dup := seen[perm.Key]; dup {
			t.Fatalf("duplicate permission key %q in SystemPermissions()", perm.Key)
		}
		seen[perm.Key] = perm
	}

	monitoringPerms := []struct {
		key      string
		resource string
		action   string
	}{
		{PermissionMonitoringRead, "monitoring", "read"},
		{PermissionLogsRead, "logs", "read"},
		{PermissionDashboardsWrite, "dashboards", "write"},
		{PermissionAlertsManage, "alerts", "manage"},
		{PermissionDatasourcesManage, "datasources", "manage"},
		{PermissionMonitoringSystemRead, "monitoring:system", "read"},
	}
	for _, want := range monitoringPerms {
		got, ok := seen[want.key]
		if !ok {
			t.Fatalf("SystemPermissions() missing %q", want.key)
		}
		if got.Resource != want.resource || got.Action != want.action {
			t.Fatalf("permission %q = {resource:%q, action:%q}, want {%q, %q}", want.key, got.Resource, got.Action, want.resource, want.action)
		}
	}

	wantMatrix := map[string]map[string]bool{
		RoleSuperAdmin: {
			PermissionMonitoringRead:       true,
			PermissionLogsRead:             true,
			PermissionDashboardsWrite:      true,
			PermissionAlertsManage:         true,
			PermissionDatasourcesManage:    true,
			PermissionMonitoringSystemRead: true,
		},
		RoleAdmin: {
			PermissionMonitoringRead:       true,
			PermissionLogsRead:             true,
			PermissionDashboardsWrite:      true,
			PermissionAlertsManage:         true,
			PermissionDatasourcesManage:    true,
			PermissionMonitoringSystemRead: true,
		},
		RoleManager: {
			PermissionMonitoringRead:       true,
			PermissionLogsRead:             true,
			PermissionDashboardsWrite:      true,
			PermissionAlertsManage:         true,
			PermissionDatasourcesManage:    false,
			PermissionMonitoringSystemRead: false,
		},
		RoleUser: {
			PermissionMonitoringRead:       true,
			PermissionLogsRead:             true,
			PermissionDashboardsWrite:      false,
			PermissionAlertsManage:         false,
			PermissionDatasourcesManage:    false,
			PermissionMonitoringSystemRead: false,
		},
		RoleViewer: {
			PermissionMonitoringRead:       true,
			PermissionLogsRead:             true,
			PermissionDashboardsWrite:      false,
			PermissionAlertsManage:         false,
			PermissionDatasourcesManage:    false,
			PermissionMonitoringSystemRead: false,
		},
	}

	roleNames := SystemRoleNames()
	if len(roleNames) != 5 {
		t.Fatalf("len(SystemRoleNames()) = %d, want 5", len(roleNames))
	}
	for _, roleName := range roleNames {
		keys := SystemRolePermissionKeys(roleName)
		keySet := make(map[string]bool, len(keys))
		for _, k := range keys {
			if _, valid := seen[k]; !valid {
				t.Fatalf("role %q references unknown permission %q", roleName, k)
			}
			keySet[k] = true
		}
		if roleName == RoleSuperAdmin && len(keySet) != len(seen) {
			t.Fatalf("super_admin has %d permissions, want all %d", len(keySet), len(seen))
		}
		wantRow := wantMatrix[roleName]
		for _, p := range monitoringPerms {
			if got := keySet[p.key]; got != wantRow[p.key] {
				t.Errorf("role %q permission %q = %t, want %t", roleName, p.key, got, wantRow[p.key])
			}
		}
	}

	if got := SystemRolePermissionKeys("unknown_role"); got != nil {
		t.Fatalf("SystemRolePermissionKeys(unknown_role) = %v, want nil", got)
	}
}
