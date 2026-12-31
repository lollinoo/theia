package presets

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/lollinoo/theia/internal/domain"
)

type stubAlertRuleRepo struct {
	synced []domain.AlertRule
	err    error
}

func (s *stubAlertRuleRepo) ListAlertRules(context.Context, domain.AlertRuleListFilter) ([]domain.AlertRule, error) {
	return nil, nil
}

func (s *stubAlertRuleRepo) GetAlertRuleByID(context.Context, string) (*domain.AlertRule, error) {
	return nil, nil
}

func (s *stubAlertRuleRepo) GetAlertRuleByUID(context.Context, string) (*domain.AlertRule, error) {
	return nil, nil
}

func (s *stubAlertRuleRepo) CreateAlertRule(context.Context, *domain.AlertRule) (*domain.AlertRule, error) {
	return nil, nil
}

func (s *stubAlertRuleRepo) UpdateAlertRule(context.Context, string, *domain.AlertRule) (*domain.AlertRule, error) {
	return nil, nil
}

func (s *stubAlertRuleRepo) SetAlertRuleEnabled(context.Context, string, bool, *string) (*domain.AlertRule, error) {
	return nil, nil
}

func (s *stubAlertRuleRepo) UpdateAlertRuleEvalStatus(context.Context, string, time.Time, string) error {
	return nil
}

func (s *stubAlertRuleRepo) DeleteAlertRule(context.Context, string) error {
	return nil
}

func (s *stubAlertRuleRepo) SyncBuiltinAlertRules(_ context.Context, builtins []domain.AlertRule) error {
	if s.err != nil {
		return s.err
	}
	s.synced = append([]domain.AlertRule(nil), builtins...)
	return nil
}

func TestBuiltinAlertRules_CountValidityAndInvariants(t *testing.T) {
	rules, err := BuiltinAlertRules()
	if err != nil {
		t.Fatalf("BuiltinAlertRules() error = %v", err)
	}
	if len(rules) != 18 {
		t.Fatalf("BuiltinAlertRules() count = %d, want 18", len(rules))
	}

	seenUIDs := make(map[string]struct{}, len(rules))
	seenNames := make(map[string]struct{}, len(rules))
	var deviceCount, runtimeCount int

	for i, r := range rules {
		copyRule := r
		if err := copyRule.Validate(); err != nil {
			t.Errorf("rule %q failed Validate(): %v", r.UID, err)
		}
		if i > 0 && rules[i-1].UID >= r.UID {
			t.Errorf("rules not strictly sorted by UID: %q >= %q", rules[i-1].UID, r.UID)
		}
		if _, dup := seenUIDs[r.UID]; dup {
			t.Errorf("duplicate UID %q", r.UID)
		}
		seenUIDs[r.UID] = struct{}{}
		if _, dup := seenNames[r.Name]; dup {
			t.Errorf("duplicate Name %q", r.Name)
		}
		seenNames[r.Name] = struct{}{}

		if r.ID != r.UID {
			t.Errorf("rule %q: ID = %q, want %q", r.UID, r.ID, r.UID)
		}
		if !r.IsBuiltin || r.BuiltinVersion != 1 {
			t.Errorf("rule %q: IsBuiltin=%v BuiltinVersion=%d, want true / 1", r.UID, r.IsBuiltin, r.BuiltinVersion)
		}
		if !r.Enabled {
			t.Errorf("rule %q: Enabled = false, want true", r.UID)
		}
		if !r.NotifyOnResolve {
			t.Errorf("rule %q: NotifyOnResolve = false, want true", r.UID)
		}
		if r.ResolveForSeconds != 0 {
			t.Errorf("rule %q: ResolveForSeconds = %d, want 0", r.UID, r.ResolveForSeconds)
		}
		if r.RepeatIntervalSeconds != domain.AlertRuleDefaultRepeatIntervalSeconds {
			t.Errorf("rule %q: RepeatIntervalSeconds = %d, want %d", r.UID, r.RepeatIntervalSeconds, domain.AlertRuleDefaultRepeatIntervalSeconds)
		}
		if r.Kind != domain.AlertRuleKindMetric {
			t.Errorf("rule %q: Kind = %q, want metric", r.UID, r.Kind)
		}
		if r.DatasourceID != nil {
			t.Errorf("rule %q: DatasourceID = %v, want nil", r.UID, *r.DatasourceID)
		}
		if r.Condition.Threshold == nil {
			t.Errorf("rule %q: Condition.Threshold is nil", r.UID)
		}
		if strings.TrimSpace(r.Annotations["summary"]) == "" {
			t.Errorf("rule %q: annotations.summary is empty", r.UID)
		}

		switch r.RuleGroup {
		case "theia_device_alerts":
			deviceCount++
			if r.RequiredPermission != "" {
				t.Errorf("device rule %q: RequiredPermission = %q, want empty", r.UID, r.RequiredPermission)
			}
		case "theia_runtime_alerts":
			runtimeCount++
			if r.RequiredPermission != domain.PermissionMonitoringSystemRead {
				t.Errorf("runtime rule %q: RequiredPermission = %q, want %q", r.UID, r.RequiredPermission, domain.PermissionMonitoringSystemRead)
			}
		default:
			t.Errorf("rule %q: unexpected RuleGroup %q", r.UID, r.RuleGroup)
		}
	}

	if deviceCount != 4 {
		t.Errorf("device rules count = %d, want 4", deviceCount)
	}
	if runtimeCount != 14 {
		t.Errorf("runtime rules count = %d, want 14", runtimeCount)
	}
}

func TestBuiltinAlertRules_DeviceRulesUseCanonicalM1Metrics(t *testing.T) {
	rules, err := BuiltinAlertRules()
	if err != nil {
		t.Fatalf("BuiltinAlertRules() error = %v", err)
	}

	byUID := make(map[string]domain.AlertRule, len(rules))
	for _, r := range rules {
		byUID[r.UID] = r
	}

	expected := map[string]struct {
		query     string
		op        domain.AlertConditionOperator
		threshold float64
		severity  domain.AlertSeverity
		evalSec   int
		forSec    int
	}{
		"builtin-alert-device-down": {
			query:     "theia_device_up",
			op:        domain.AlertConditionOpEQ,
			threshold: 0,
			severity:  domain.AlertSeverityCritical,
			evalSec:   30,
			forSec:    30,
		},
		"builtin-alert-high-cpu": {
			query:     "theia_device_cpu_utilization_percent",
			op:        domain.AlertConditionOpGT,
			threshold: 85,
			severity:  domain.AlertSeverityWarning,
			evalSec:   60,
			forSec:    60,
		},
		"builtin-alert-link-down": {
			query:     "theia_interface_oper_status",
			op:        domain.AlertConditionOpEQ,
			threshold: 2,
			severity:  domain.AlertSeverityWarning,
			evalSec:   30,
			forSec:    30,
		},
		"builtin-alert-high-link-utilization": {
			query:     "rate(theia_interface_rx_bytes_total[5m]) * 8 / (theia_interface_speed_bps > 0)",
			op:        domain.AlertConditionOpGT,
			threshold: 0.8,
			severity:  domain.AlertSeverityWarning,
			evalSec:   60,
			forSec:    60,
		},
	}

	for uid, want := range expected {
		got, ok := byUID[uid]
		if !ok {
			t.Fatalf("missing device rule %q", uid)
		}
		if got.QueryExpr != want.query {
			t.Errorf("%s: QueryExpr = %q, want %q", uid, got.QueryExpr, want.query)
		}
		if got.Condition.Operator != want.op {
			t.Errorf("%s: Operator = %q, want %q", uid, got.Condition.Operator, want.op)
		}
		if got.Condition.Threshold == nil || *got.Condition.Threshold != want.threshold {
			t.Errorf("%s: Threshold = %v, want %v", uid, got.Condition.Threshold, want.threshold)
		}
		if got.Severity != want.severity {
			t.Errorf("%s: Severity = %q, want %q", uid, got.Severity, want.severity)
		}
		if got.EvalIntervalSeconds != want.evalSec || got.ForSeconds != want.forSec {
			t.Errorf("%s: eval/for = %d/%d, want %d/%d", uid, got.EvalIntervalSeconds, got.ForSeconds, want.evalSec, want.forSec)
		}
		if strings.Contains(got.QueryExpr, `job="snmp"`) {
			t.Errorf("%s: legacy snmp-exporter selector still present in %q", uid, got.QueryExpr)
		}
	}
}

func TestEnsureBuiltinAlertRules(t *testing.T) {
	if err := EnsureBuiltinAlertRules(context.Background(), nil); err == nil {
		t.Fatal("EnsureBuiltinAlertRules(nil) = nil, want error")
	}

	repo := &stubAlertRuleRepo{}
	if err := EnsureBuiltinAlertRules(context.Background(), repo); err != nil {
		t.Fatalf("EnsureBuiltinAlertRules() error = %v", err)
	}
	if len(repo.synced) != 18 {
		t.Fatalf("synced rules count = %d, want 18", len(repo.synced))
	}

	wantErr := errors.New("sync failed")
	failRepo := &stubAlertRuleRepo{err: wantErr}
	if err := EnsureBuiltinAlertRules(context.Background(), failRepo); !errors.Is(err, wantErr) {
		t.Fatalf("EnsureBuiltinAlertRules() error = %v, want %v", err, wantErr)
	}
}
