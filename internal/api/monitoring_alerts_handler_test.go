package api

// This file exercises MonitoringAlertsHandler active/history endpoints, alert rule CRUD
// and dry-run testing, 403-before-400 RBAC ordering, silences lifecycle and side effects,
// notification channel redaction/SSRF/origin-binding guards, audit redaction, and body caps.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/lollinoo/theia/internal/domain"
	"github.com/lollinoo/theia/internal/monitoringalerts/evaluator"
	"github.com/lollinoo/theia/internal/monitoringalerts/notifier"
	"github.com/lollinoo/theia/internal/ws"
)

func encryptFakeChannelSecret(s domain.NotificationChannelSecrets) (string, error) {
	raw, err := json.Marshal(s)
	if err != nil {
		return "", err
	}
	return "enc:" + base64.RawStdEncoding.EncodeToString(raw), nil
}

func decryptFakeChannelSecret(ciphertext string) (domain.NotificationChannelSecrets, error) {
	if !strings.HasPrefix(ciphertext, "enc:") {
		return domain.NotificationChannelSecrets{}, errors.New("invalid fake channel ciphertext")
	}
	raw, err := base64.RawStdEncoding.DecodeString(strings.TrimPrefix(ciphertext, "enc:"))
	if err != nil {
		return domain.NotificationChannelSecrets{}, err
	}
	var secrets domain.NotificationChannelSecrets
	if err := json.Unmarshal(raw, &secrets); err != nil {
		return domain.NotificationChannelSecrets{}, err
	}
	return secrets, nil
}

func testFloatPtr(v float64) *float64 { return &v }

func testStringPtr(v string) *string { return &v }

type fakeMonitoringAlertingRepo struct {
	mu        sync.Mutex
	rules     map[string]domain.AlertRule
	silences  map[string]domain.AlertSilence
	instances map[string]domain.AlertInstance
	history   []domain.AlertHistoryEvent
	channels  map[string]domain.NotificationChannel
}

func newFakeMonitoringAlertingRepo() *fakeMonitoringAlertingRepo {
	return &fakeMonitoringAlertingRepo{
		rules:     make(map[string]domain.AlertRule),
		silences:  make(map[string]domain.AlertSilence),
		instances: make(map[string]domain.AlertInstance),
		channels:  make(map[string]domain.NotificationChannel),
	}
}

func (r *fakeMonitoringAlertingRepo) seedRule(rule domain.AlertRule) domain.AlertRule {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := cloneAlertRule(rule)
	if cp.ID == "" {
		cp.ID = uuid.NewString()
	}
	if cp.UID == "" {
		cp.UID = "rule-" + strings.ReplaceAll(cp.ID, "-", "")[:12]
	}
	if cp.RuleGroup == "" {
		cp.RuleGroup = "custom"
	}
	if cp.EvalIntervalSeconds == 0 {
		cp.EvalIntervalSeconds = domain.AlertRuleDefaultEvalIntervalSeconds
	}
	if cp.RepeatIntervalSeconds == 0 {
		cp.RepeatIntervalSeconds = domain.AlertRuleDefaultRepeatIntervalSeconds
	}
	if cp.CreatedAt.IsZero() {
		cp.CreatedAt = time.Date(2026, 12, 31, 6, 0, 0, 0, time.UTC)
		cp.UpdatedAt = cp.CreatedAt
	}
	r.rules[cp.ID] = cp
	return cloneAlertRule(cp)
}

func (r *fakeMonitoringAlertingRepo) seedSilence(s domain.AlertSilence) domain.AlertSilence {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := cloneAlertSilence(s)
	if cp.ID == "" {
		cp.ID = uuid.NewString()
	}
	if cp.CreatedAt.IsZero() {
		cp.CreatedAt = time.Date(2026, 12, 31, 6, 0, 0, 0, time.UTC)
		cp.UpdatedAt = cp.CreatedAt
	}
	cp.Active = cp.IsActive(time.Now().UTC())
	r.silences[cp.ID] = cp
	return cloneAlertSilence(cp)
}

func (r *fakeMonitoringAlertingRepo) seedInstance(inst domain.AlertInstance) domain.AlertInstance {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := cloneAlertInstance(inst)
	if cp.ID == "" {
		cp.ID = uuid.NewString()
	}
	if cp.LastEvalAt.IsZero() {
		cp.LastEvalAt = time.Date(2026, 12, 31, 6, 30, 0, 0, time.UTC)
		cp.UpdatedAt = cp.LastEvalAt
	}
	r.instances[cp.RuleID+"::"+cp.Fingerprint] = cp
	return cloneAlertInstance(cp)
}

func (r *fakeMonitoringAlertingRepo) seedHistory(ev domain.AlertHistoryEvent) domain.AlertHistoryEvent {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := cloneAlertHistoryEvent(ev)
	if cp.ID == "" {
		cp.ID = uuid.NewString()
	}
	if cp.CreatedAt.IsZero() {
		cp.CreatedAt = time.Date(2026, 12, 31, 6, 30, 0, 0, time.UTC)
	}
	r.history = append(r.history, cp)
	return cloneAlertHistoryEvent(cp)
}

func (r *fakeMonitoringAlertingRepo) seedChannel(ch domain.NotificationChannel, secrets *domain.NotificationChannelSecrets) domain.NotificationChannel {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := cloneNotificationChannel(ch)
	if cp.ID == "" {
		cp.ID = uuid.NewString()
	}
	if secrets != nil && !secrets.IsEmpty() {
		enc, err := encryptFakeChannelSecret(*secrets)
		if err != nil {
			panic(err)
		}
		cp.EncryptedSecret = enc
	}
	if cp.CreatedAt.IsZero() {
		cp.CreatedAt = time.Date(2026, 12, 31, 6, 0, 0, 0, time.UTC)
		cp.UpdatedAt = cp.CreatedAt
	}
	r.channels[cp.ID] = cp
	return cloneNotificationChannel(cp)
}

func (r *fakeMonitoringAlertingRepo) rawChannel(id string) (domain.NotificationChannel, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	ch, ok := r.channels[id]
	return cloneNotificationChannel(ch), ok
}

func (r *fakeMonitoringAlertingRepo) ruleAllowedLocked(ruleID *string, allowed map[string]bool) bool {
	if allowed == nil || ruleID == nil || *ruleID == "" {
		return true
	}
	rule, ok := r.rules[*ruleID]
	if !ok || rule.RequiredPermission == "" {
		return true
	}
	return allowed[rule.RequiredPermission]
}

// --- Notification channels ---

func (r *fakeMonitoringAlertingRepo) ListNotificationChannels(_ context.Context) ([]domain.NotificationChannel, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]domain.NotificationChannel, 0, len(r.channels))
	for _, ch := range r.channels {
		out = append(out, cloneNotificationChannel(ch))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (r *fakeMonitoringAlertingRepo) GetNotificationChannelByID(_ context.Context, id string) (*domain.NotificationChannel, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	ch, ok := r.channels[id]
	if !ok {
		return nil, domain.ErrNotificationChannelNotFound
	}
	cp := cloneNotificationChannel(ch)
	return &cp, nil
}

func (r *fakeMonitoringAlertingRepo) GetNotificationChannelsByIDs(_ context.Context, ids []string) ([]domain.NotificationChannel, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]domain.NotificationChannel, 0, len(ids))
	for _, id := range ids {
		if ch, ok := r.channels[id]; ok {
			out = append(out, cloneNotificationChannel(ch))
		}
	}
	return out, nil
}

func (r *fakeMonitoringAlertingRepo) CreateNotificationChannel(_ context.Context, input domain.NotificationChannelWrite) (*domain.NotificationChannel, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	ch := cloneNotificationChannel(input.Channel)
	if ch.ID == "" {
		ch.ID = uuid.NewString()
	}
	for _, existing := range r.channels {
		if strings.EqualFold(existing.Name, ch.Name) {
			return nil, domain.ErrNotificationChannelConflict
		}
	}
	if input.Secrets != nil && !input.Secrets.IsEmpty() {
		enc, err := encryptFakeChannelSecret(*input.Secrets)
		if err != nil {
			return nil, err
		}
		ch.EncryptedSecret = enc
	}
	now := time.Now().UTC()
	ch.CreatedAt = now
	ch.UpdatedAt = now
	r.channels[ch.ID] = ch
	cp := cloneNotificationChannel(ch)
	return &cp, nil
}

func (r *fakeMonitoringAlertingRepo) UpdateNotificationChannel(_ context.Context, id string, input domain.NotificationChannelWrite) (*domain.NotificationChannel, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	existing, ok := r.channels[id]
	if !ok {
		return nil, domain.ErrNotificationChannelNotFound
	}
	ch := cloneNotificationChannel(input.Channel)
	ch.ID = existing.ID
	ch.CreatedAt = existing.CreatedAt
	ch.UpdatedAt = time.Now().UTC()
	for otherID, other := range r.channels {
		if otherID != id && strings.EqualFold(other.Name, ch.Name) {
			return nil, domain.ErrNotificationChannelConflict
		}
	}
	switch {
	case input.ClearSecret:
		ch.EncryptedSecret = ""
	case input.Secrets != nil && !input.Secrets.IsEmpty():
		enc, err := encryptFakeChannelSecret(*input.Secrets)
		if err != nil {
			return nil, err
		}
		ch.EncryptedSecret = enc
	default:
		ch.EncryptedSecret = existing.EncryptedSecret
	}
	r.channels[id] = ch
	cp := cloneNotificationChannel(ch)
	return &cp, nil
}

func (r *fakeMonitoringAlertingRepo) DeleteNotificationChannel(_ context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.channels[id]; !ok {
		return domain.ErrNotificationChannelNotFound
	}
	delete(r.channels, id)
	return nil
}

func (r *fakeMonitoringAlertingRepo) DecryptNotificationChannelSecrets(_ context.Context, ch *domain.NotificationChannel) (domain.NotificationChannelSecrets, error) {
	if ch == nil || strings.TrimSpace(ch.EncryptedSecret) == "" {
		return domain.NotificationChannelSecrets{}, nil
	}
	return decryptFakeChannelSecret(ch.EncryptedSecret)
}

// --- Alert rules ---

func (r *fakeMonitoringAlertingRepo) ListAlertRules(_ context.Context, filter domain.AlertRuleListFilter) ([]domain.AlertRule, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	search := strings.ToLower(strings.TrimSpace(filter.Search))
	out := make([]domain.AlertRule, 0, len(r.rules))
	for _, rule := range r.rules {
		if filter.AllowedPerms != nil && rule.RequiredPermission != "" && !filter.AllowedPerms[rule.RequiredPermission] {
			continue
		}
		if filter.Kind != "" && rule.Kind != filter.Kind {
			continue
		}
		if filter.Group != "" && !strings.EqualFold(rule.RuleGroup, filter.Group) {
			continue
		}
		if filter.Enabled != nil && rule.Enabled != *filter.Enabled {
			continue
		}
		if filter.IsBuiltin != nil && rule.IsBuiltin != *filter.IsBuiltin {
			continue
		}
		if search != "" &&
			!strings.Contains(strings.ToLower(rule.Name), search) &&
			!strings.Contains(strings.ToLower(rule.UID), search) &&
			!strings.Contains(strings.ToLower(rule.Description), search) {
			continue
		}
		out = append(out, cloneAlertRule(rule))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UID < out[j].UID })
	return out, nil
}

func (r *fakeMonitoringAlertingRepo) GetAlertRuleByID(_ context.Context, id string) (*domain.AlertRule, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	rule, ok := r.rules[id]
	if !ok {
		return nil, domain.ErrAlertRuleNotFound
	}
	cp := cloneAlertRule(rule)
	return &cp, nil
}

func (r *fakeMonitoringAlertingRepo) GetAlertRuleByUID(_ context.Context, uid string) (*domain.AlertRule, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, rule := range r.rules {
		if strings.EqualFold(rule.UID, uid) {
			cp := cloneAlertRule(rule)
			return &cp, nil
		}
	}
	return nil, domain.ErrAlertRuleNotFound
}

func (r *fakeMonitoringAlertingRepo) CreateAlertRule(_ context.Context, rule *domain.AlertRule) (*domain.AlertRule, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := cloneAlertRule(*rule)
	cp.IsBuiltin = false
	cp.BuiltinVersion = 0
	if cp.ID == "" {
		cp.ID = uuid.NewString()
	}
	if cp.UID == "" {
		cp.UID = "rule-" + strings.ReplaceAll(cp.ID, "-", "")[:12]
	}
	for _, existing := range r.rules {
		if strings.EqualFold(existing.UID, cp.UID) {
			return nil, domain.ErrAlertRuleConflict
		}
	}
	now := time.Now().UTC()
	cp.CreatedAt = now
	cp.UpdatedAt = now
	r.rules[cp.ID] = cp
	out := cloneAlertRule(cp)
	return &out, nil
}

func (r *fakeMonitoringAlertingRepo) UpdateAlertRule(_ context.Context, id string, rule *domain.AlertRule) (*domain.AlertRule, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	existing, ok := r.rules[id]
	if !ok {
		return nil, domain.ErrAlertRuleNotFound
	}
	if existing.IsBuiltin {
		if err := domain.ValidateBuiltinRuleUpdate(existing, *rule); err != nil {
			return nil, err
		}
	}
	cp := cloneAlertRule(*rule)
	cp.ID = existing.ID
	cp.IsBuiltin = existing.IsBuiltin
	cp.BuiltinVersion = existing.BuiltinVersion
	cp.CreatedAt = existing.CreatedAt
	cp.UpdatedAt = time.Now().UTC()
	for otherID, other := range r.rules {
		if otherID != id && strings.EqualFold(other.UID, cp.UID) {
			return nil, domain.ErrAlertRuleConflict
		}
	}
	r.rules[id] = cp
	out := cloneAlertRule(cp)
	return &out, nil
}

func (r *fakeMonitoringAlertingRepo) SetAlertRuleEnabled(_ context.Context, id string, enabled bool, updatedBy *string) (*domain.AlertRule, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	existing, ok := r.rules[id]
	if !ok {
		return nil, domain.ErrAlertRuleNotFound
	}
	existing.Enabled = enabled
	existing.UpdatedBy = cloneStrPtr(updatedBy)
	existing.UpdatedAt = time.Now().UTC()
	r.rules[id] = existing
	cp := cloneAlertRule(existing)
	return &cp, nil
}

func (r *fakeMonitoringAlertingRepo) UpdateAlertRuleEvalStatus(_ context.Context, ruleID string, evaluatedAt time.Time, evalErr string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	existing, ok := r.rules[ruleID]
	if !ok {
		return domain.ErrAlertRuleNotFound
	}
	t := evaluatedAt.UTC()
	existing.LastEvalAt = &t
	existing.LastEvalError = evalErr
	r.rules[ruleID] = existing
	return nil
}

func (r *fakeMonitoringAlertingRepo) DeleteAlertRule(_ context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	existing, ok := r.rules[id]
	if !ok {
		return domain.ErrAlertRuleNotFound
	}
	if existing.IsBuiltin {
		return domain.ErrAlertRuleBuiltinProtected
	}
	delete(r.rules, id)
	return nil
}

func (r *fakeMonitoringAlertingRepo) SyncBuiltinAlertRules(_ context.Context, builtins []domain.AlertRule) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, b := range builtins {
		cp := cloneAlertRule(b)
		if cp.ID == "" {
			cp.ID = cp.UID
		}
		r.rules[cp.ID] = cp
	}
	return nil
}

// --- Alert silences ---

func (r *fakeMonitoringAlertingRepo) ListAlertSilences(_ context.Context, filter domain.AlertSilenceListFilter) ([]domain.AlertSilence, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now().UTC()
	out := make([]domain.AlertSilence, 0, len(r.silences))
	for _, s := range r.silences {
		s.Active = s.IsActive(now)
		if filter.ActiveOnly && !s.Active {
			continue
		}
		if !filter.ActiveOnly && !filter.IncludeExpired && s.Status(now) == "expired" {
			continue
		}
		if filter.RuleID != "" && derefString(s.RuleID) != filter.RuleID {
			continue
		}
		if filter.DeviceID != "" && derefString(s.DeviceID) != filter.DeviceID {
			continue
		}
		if filter.AreaID != "" && derefString(s.AreaID) != filter.AreaID {
			continue
		}
		out = append(out, cloneAlertSilence(s))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out, nil
}

func (r *fakeMonitoringAlertingRepo) ListActiveAlertSilences(_ context.Context, at time.Time) ([]domain.AlertSilence, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]domain.AlertSilence, 0)
	for _, s := range r.silences {
		if s.IsActive(at) {
			cp := cloneAlertSilence(s)
			cp.Active = true
			out = append(out, cp)
		}
	}
	return out, nil
}

func (r *fakeMonitoringAlertingRepo) GetAlertSilenceByID(_ context.Context, id string) (*domain.AlertSilence, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.silences[id]
	if !ok {
		return nil, domain.ErrAlertSilenceNotFound
	}
	cp := cloneAlertSilence(s)
	cp.Active = cp.IsActive(time.Now().UTC())
	return &cp, nil
}

func (r *fakeMonitoringAlertingRepo) CreateAlertSilence(_ context.Context, silence *domain.AlertSilence) (*domain.AlertSilence, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := cloneAlertSilence(*silence)
	if cp.ID == "" {
		cp.ID = uuid.NewString()
	}
	now := time.Now().UTC()
	cp.CreatedAt = now
	cp.UpdatedAt = now
	cp.Active = cp.IsActive(now)
	r.silences[cp.ID] = cp
	out := cloneAlertSilence(cp)
	return &out, nil
}

func (r *fakeMonitoringAlertingRepo) ExpireAlertSilence(_ context.Context, id string, expiredAt time.Time) (*domain.AlertSilence, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.silences[id]
	if !ok {
		return nil, domain.ErrAlertSilenceNotFound
	}
	exp := expiredAt.UTC()
	s.ExpiredAt = &exp
	s.Active = false
	s.UpdatedAt = exp
	r.silences[id] = s
	cp := cloneAlertSilence(s)
	return &cp, nil
}

func (r *fakeMonitoringAlertingRepo) DeleteAlertSilence(_ context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.silences[id]; !ok {
		return domain.ErrAlertSilenceNotFound
	}
	delete(r.silences, id)
	return nil
}

// --- Alert instances ---

func (r *fakeMonitoringAlertingRepo) ListAlertInstances(_ context.Context, filter domain.AlertInstanceListFilter) ([]domain.AlertInstance, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	allowedStates := make(map[domain.AlertInstanceState]bool, len(filter.States))
	for _, st := range filter.States {
		allowedStates[st] = true
	}
	search := strings.ToLower(strings.TrimSpace(filter.Search))
	out := make([]domain.AlertInstance, 0, len(r.instances))
	for _, inst := range r.instances {
		if !r.ruleAllowedLocked(&inst.RuleID, filter.AllowedPerms) {
			continue
		}
		if len(allowedStates) > 0 && !allowedStates[inst.State] {
			continue
		}
		if filter.Severity != "" && inst.Severity != filter.Severity {
			continue
		}
		if filter.RuleID != "" && inst.RuleID != filter.RuleID {
			continue
		}
		if filter.DeviceID != "" && derefString(inst.DeviceID) != filter.DeviceID {
			continue
		}
		if filter.Silenced != nil && inst.Silenced != *filter.Silenced {
			continue
		}
		if search != "" &&
			!strings.Contains(strings.ToLower(inst.Summary), search) &&
			!strings.Contains(strings.ToLower(inst.RuleName), search) &&
			!strings.Contains(strings.ToLower(inst.Hostname), search) {
			continue
		}
		out = append(out, cloneAlertInstance(inst))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (r *fakeMonitoringAlertingRepo) ListAlertInstancesByRule(_ context.Context, ruleID string) ([]domain.AlertInstance, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]domain.AlertInstance, 0)
	for _, inst := range r.instances {
		if inst.RuleID == ruleID {
			out = append(out, cloneAlertInstance(inst))
		}
	}
	return out, nil
}

func (r *fakeMonitoringAlertingRepo) UpsertAlertInstance(_ context.Context, instance *domain.AlertInstance) (*domain.AlertInstance, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := cloneAlertInstance(*instance)
	if cp.ID == "" {
		cp.ID = uuid.NewString()
	}
	r.instances[cp.RuleID+"::"+cp.Fingerprint] = cp
	out := cloneAlertInstance(cp)
	return &out, nil
}

func (r *fakeMonitoringAlertingRepo) DeleteAlertInstance(_ context.Context, ruleID, fingerprint string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.instances, ruleID+"::"+fingerprint)
	return nil
}

func (r *fakeMonitoringAlertingRepo) MarkAlertInstanceNotified(_ context.Context, ruleID, fingerprint string, notifiedAt time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	key := ruleID + "::" + fingerprint
	inst, ok := r.instances[key]
	if !ok {
		return nil
	}
	t := notifiedAt.UTC()
	inst.LastNotifiedAt = &t
	r.instances[key] = inst
	return nil
}

func (r *fakeMonitoringAlertingRepo) DeleteStaleResolvedAlertInstances(_ context.Context, cutoff time.Time) (int64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var deleted int64
	for key, inst := range r.instances {
		if inst.State == domain.AlertInstanceStateResolved && inst.ResolvedAt != nil && inst.ResolvedAt.Before(cutoff) {
			delete(r.instances, key)
			deleted++
		}
	}
	return deleted, nil
}

// --- Alert history ---

func (r *fakeMonitoringAlertingRepo) AppendAlertHistory(_ context.Context, event *domain.AlertHistoryEvent) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := cloneAlertHistoryEvent(*event)
	if cp.ID == "" {
		cp.ID = uuid.NewString()
	}
	if cp.CreatedAt.IsZero() {
		cp.CreatedAt = time.Now().UTC()
	}
	r.history = append(r.history, cp)
	return nil
}

func (r *fakeMonitoringAlertingRepo) ListAlertHistory(_ context.Context, filter domain.AlertHistoryListFilter) (*domain.AlertHistoryPage, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	search := strings.ToLower(strings.TrimSpace(filter.Search))
	matched := make([]domain.AlertHistoryEvent, 0, len(r.history))
	for _, ev := range r.history {
		if !r.ruleAllowedLocked(ev.RuleID, filter.AllowedPerms) {
			continue
		}
		if filter.RuleID != "" && derefString(ev.RuleID) != filter.RuleID {
			continue
		}
		if filter.DeviceID != "" && derefString(ev.DeviceID) != filter.DeviceID {
			continue
		}
		if filter.EventType != "" && ev.EventType != filter.EventType {
			continue
		}
		if filter.Severity != "" && ev.Severity != filter.Severity {
			continue
		}
		if filter.Since != nil && ev.CreatedAt.Before(*filter.Since) {
			continue
		}
		if filter.Until != nil && ev.CreatedAt.After(*filter.Until) {
			continue
		}
		if search != "" &&
			!strings.Contains(strings.ToLower(ev.Summary), search) &&
			!strings.Contains(strings.ToLower(ev.RuleName), search) &&
			!strings.Contains(strings.ToLower(ev.Hostname), search) {
			continue
		}
		matched = append(matched, cloneAlertHistoryEvent(ev))
	}
	sort.Slice(matched, func(i, j int) bool { return matched[i].CreatedAt.After(matched[j].CreatedAt) })
	total := len(matched)
	limit := filter.Limit
	if limit <= 0 {
		limit = monitoringAlertHistoryDefault
	}
	offset := filter.Offset
	if offset < 0 {
		offset = 0
	}
	if offset >= total {
		return &domain.AlertHistoryPage{Items: []domain.AlertHistoryEvent{}, Total: total, Limit: limit, Offset: offset}, nil
	}
	end := offset + limit
	if end > total {
		end = total
	}
	return &domain.AlertHistoryPage{Items: matched[offset:end], Total: total, Limit: limit, Offset: offset}, nil
}

func (r *fakeMonitoringAlertingRepo) PruneAlertHistory(_ context.Context, cutoff time.Time) (int64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	kept := make([]domain.AlertHistoryEvent, 0, len(r.history))
	var deleted int64
	for _, ev := range r.history {
		if ev.CreatedAt.Before(cutoff) {
			deleted++
			continue
		}
		kept = append(kept, ev)
	}
	r.history = kept
	return deleted, nil
}

// --- Clone helpers ---

func cloneStrPtr(p *string) *string {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func cloneTimePtr(p *time.Time) *time.Time {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func cloneFloatPtr(p *float64) *float64 {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func cloneStringMap(m map[string]string) map[string]string {
	if m == nil {
		return nil
	}
	cp := make(map[string]string, len(m))
	for k, v := range m {
		cp[k] = v
	}
	return cp
}

func cloneAlertRule(rule domain.AlertRule) domain.AlertRule {
	cp := rule
	cp.DatasourceID = cloneStrPtr(rule.DatasourceID)
	cp.CreatedBy = cloneStrPtr(rule.CreatedBy)
	cp.UpdatedBy = cloneStrPtr(rule.UpdatedBy)
	cp.LastEvalAt = cloneTimePtr(rule.LastEvalAt)
	cp.Condition.Threshold = cloneFloatPtr(rule.Condition.Threshold)
	cp.Condition.ResolveThreshold = cloneFloatPtr(rule.Condition.ResolveThreshold)
	if rule.Condition.LogSeverities != nil {
		cp.Condition.LogSeverities = append([]string(nil), rule.Condition.LogSeverities...)
	}
	if rule.Condition.LogTopics != nil {
		cp.Condition.LogTopics = append([]string(nil), rule.Condition.LogTopics...)
	}
	cp.Labels = cloneStringMap(rule.Labels)
	cp.Annotations = cloneStringMap(rule.Annotations)
	if rule.ChannelIDs != nil {
		cp.ChannelIDs = append([]string(nil), rule.ChannelIDs...)
	}
	return cp
}

func cloneAlertSilence(s domain.AlertSilence) domain.AlertSilence {
	cp := s
	cp.RuleID = cloneStrPtr(s.RuleID)
	cp.DeviceID = cloneStrPtr(s.DeviceID)
	cp.AreaID = cloneStrPtr(s.AreaID)
	cp.ExpiredAt = cloneTimePtr(s.ExpiredAt)
	cp.CreatedBy = cloneStrPtr(s.CreatedBy)
	if s.Matchers != nil {
		cp.Matchers = append([]domain.AlertLabelMatcher(nil), s.Matchers...)
	}
	return cp
}

func cloneAlertInstance(inst domain.AlertInstance) domain.AlertInstance {
	cp := inst
	cp.DeviceID = cloneStrPtr(inst.DeviceID)
	cp.Value = cloneFloatPtr(inst.Value)
	cp.PendingSince = cloneTimePtr(inst.PendingSince)
	cp.FiringSince = cloneTimePtr(inst.FiringSince)
	cp.ResolvedAt = cloneTimePtr(inst.ResolvedAt)
	cp.LastNotifiedAt = cloneTimePtr(inst.LastNotifiedAt)
	cp.Labels = cloneStringMap(inst.Labels)
	cp.Annotations = cloneStringMap(inst.Annotations)
	if inst.SilenceIDs != nil {
		cp.SilenceIDs = append([]string(nil), inst.SilenceIDs...)
	}
	return cp
}

func cloneAlertHistoryEvent(ev domain.AlertHistoryEvent) domain.AlertHistoryEvent {
	cp := ev
	cp.RuleID = cloneStrPtr(ev.RuleID)
	cp.DeviceID = cloneStrPtr(ev.DeviceID)
	cp.Value = cloneFloatPtr(ev.Value)
	cp.Labels = cloneStringMap(ev.Labels)
	if ev.Details != nil {
		cp.Details = make(map[string]any, len(ev.Details))
		for k, v := range ev.Details {
			cp.Details[k] = v
		}
	}
	return cp
}

func cloneNotificationChannel(ch domain.NotificationChannel) domain.NotificationChannel {
	cp := ch
	cp.Config = ch.Config.Clone()
	cp.CreatedBy = cloneStrPtr(ch.CreatedBy)
	cp.UpdatedBy = cloneStrPtr(ch.UpdatedBy)
	return cp
}

type fakeMonitoringAlertsEvaluator struct {
	syncCalls   atomic.Int32
	dryRunCalls atomic.Int32
	mu          sync.Mutex
	lastRule    domain.AlertRule
	result      evaluator.DryRunResult
	err         error
}

func (e *fakeMonitoringAlertsEvaluator) DryRunRule(_ context.Context, rule domain.AlertRule) (evaluator.DryRunResult, error) {
	e.dryRunCalls.Add(1)
	e.mu.Lock()
	e.lastRule = cloneAlertRule(rule)
	res := e.result
	err := e.err
	e.mu.Unlock()
	if res.Samples == nil {
		res.Samples = []evaluator.DryRunSample{}
	}
	return res, err
}

func (e *fakeMonitoringAlertsEvaluator) TriggerImmediateSync() {
	e.syncCalls.Add(1)
}

type fakeMonitoringAlertsDeviceLookup struct {
	devices map[uuid.UUID]domain.Device
}

func (l fakeMonitoringAlertsDeviceLookup) GetDeviceByID(id uuid.UUID) (domain.Device, bool, error) {
	dev, ok := l.devices[id]
	return dev, ok, nil
}

type alertEventRecorder struct {
	mu     sync.Mutex
	events []ws.Message
}

func (r *alertEventRecorder) broadcast(msg ws.Message) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, msg)
}

func (r *alertEventRecorder) list() []ws.Message {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]ws.Message, len(r.events))
	copy(out, r.events)
	return out
}

func TestMonitoringAlertsUnconfiguredReturns503(t *testing.T) {
	h := NewMonitoringAlertsHandler(MonitoringAlertsRouterDeps{}, nil)
	cases := []struct {
		name   string
		method string
		path   string
		body   string
		fn     http.HandlerFunc
	}{
		{"active", http.MethodGet, "/api/v1/monitoring/alerts/active", "", h.HandleListActive},
		{"history", http.MethodGet, "/api/v1/monitoring/alerts/history", "", h.HandleListHistory},
		{"rules_list", http.MethodGet, "/api/v1/monitoring/alerts/rules", "", h.HandleListRules},
		{"rules_draft_test", http.MethodPost, "/api/v1/monitoring/alerts/rules/test", `{}`, h.HandleTestRuleDraft},
		{"rules_saved_test", http.MethodPost, "/api/v1/monitoring/alerts/rules/r-1/test", `{}`, h.HandleTestRuleByID},
		{"silences_list", http.MethodGet, "/api/v1/monitoring/alerts/silences", "", h.HandleListSilences},
		{"channels_list", http.MethodGet, "/api/v1/monitoring/alerts/channels", "", h.HandleListChannels},
		{"channels_draft_test", http.MethodPost, "/api/v1/monitoring/alerts/channels/test", `{}`, h.HandleTestChannelDraft},
		{"channels_saved_test", http.MethodPost, "/api/v1/monitoring/alerts/channels/c-1/test", `{}`, h.HandleTestChannelByID},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			tc.fn(rec, httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body)))
			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("status=%d, want 503; body=%s", rec.Code, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), `"code":"alerting_not_configured"`) || !strings.Contains(rec.Body.String(), `"configured":false`) {
				t.Fatalf("body=%s, want alerting_not_configured + configured:false", rec.Body.String())
			}
		})
	}
}

func TestMonitoringAlertsActiveMergeFilterAndRBAC(t *testing.T) {
	devA := uuid.MustParse("00000000-0000-0000-0000-0000000000a1")
	devB := uuid.MustParse("00000000-0000-0000-0000-0000000000b2")

	repo := newFakeMonitoringAlertingRepo()
	publicRule := repo.seedRule(domain.AlertRule{
		ID:        "rule-cpu",
		UID:       "builtin-high-cpu",
		Name:      "High CPU",
		RuleGroup: "device",
		Kind:      domain.AlertRuleKindMetric,
		QueryExpr: "theia_device_cpu_utilization_percent",
		Condition: domain.AlertCondition{Operator: domain.AlertConditionOpGT, Threshold: testFloatPtr(90)},
		Severity:  domain.AlertSeverityCritical,
		IsBuiltin: true,
		Enabled:   true,
	})
	sysRule := repo.seedRule(domain.AlertRule{
		ID:                 "rule-sys",
		UID:                "builtin-backend-errors",
		Name:               "Backend Errors",
		RuleGroup:          "system",
		Kind:               domain.AlertRuleKindLog,
		Condition:          domain.AlertCondition{Operator: domain.AlertConditionOpGTE, Threshold: testFloatPtr(5), LogSourceType: "theia_backend", LogWindowSeconds: 300},
		Severity:           domain.AlertSeverityCritical,
		IsBuiltin:          true,
		RequiredPermission: domain.PermissionMonitoringSystemRead,
		Enabled:            true,
	})

	repo.seedInstance(domain.AlertInstance{
		ID: "inst-1", RuleID: publicRule.ID, RuleUID: publicRule.UID, RuleName: publicRule.Name,
		Fingerprint: "fp-1",
		State: domain.AlertInstanceStateFiring, Severity: domain.AlertSeverityCritical,
		DeviceID: testStringPtr(devA.String()), Hostname: "edge-r1", Summary: "edge-r1 CPU 95%",
	})
	repo.seedInstance(domain.AlertInstance{
		ID: "inst-2", RuleID: publicRule.ID, RuleUID: publicRule.UID, RuleName: publicRule.Name,
		Fingerprint: "fp-2",
		State: domain.AlertInstanceStatePending, Severity: domain.AlertSeverityWarning,
		DeviceID: testStringPtr(devB.String()), Hostname: "core-r2", Summary: "core-r2 CPU rising",
		Silenced: true, SilenceIDs: []string{"sil-1"},
	})
	repo.seedInstance(domain.AlertInstance{
		ID: "inst-sys", RuleID: sysRule.ID, RuleUID: sysRule.UID, RuleName: sysRule.Name,
		Fingerprint: "fp-sys",
		State: domain.AlertInstanceStateFiring, Severity: domain.AlertSeverityCritical,
		Summary: "backend error spike",
	})
	repo.seedInstance(domain.AlertInstance{
		ID: "inst-resolved", RuleID: publicRule.ID, RuleUID: publicRule.UID, RuleName: publicRule.Name,
		Fingerprint: "fp-resolved",
		State: domain.AlertInstanceStateResolved, Severity: domain.AlertSeverityInfo,
		Summary: "already resolved",
	})

	external := []domain.AlertState{
		{DeviceID: devA, Instance: "10.0.0.1:9100", Severity: "critical", AlertName: "HighLatency", State: "firing", Summary: "RTT > 100ms"},
		{DeviceID: devB, Instance: "10.0.0.2:9100", Severity: "warning", AlertName: "DiskHigh", State: "firing", Summary: "Disk 85%"},
	}
	h := NewMonitoringAlertsHandler(MonitoringAlertsRouterDeps{
		Repo:           repo,
		ExternalAlerts: func() []domain.AlertState { return external },
		DeviceLookup: fakeMonitoringAlertsDeviceLookup{devices: map[uuid.UUID]domain.Device{
			devA: {ID: devA, Hostname: "edge-r1"},
			devB: {ID: devB, Hostname: "core-r2"},
		}},
	}, nil)

	viewer := testAPIUser("viewer", false, domain.PermissionMonitoringRead)
	admin := testAPIUser("admin", false, domain.PermissionMonitoringRead, domain.PermissionMonitoringSystemRead)

	// Without monitoring:system:read: excludes inst-sys and inst-resolved; merges both external alerts.
	rec := httptest.NewRecorder()
	h.HandleListActive(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodGet, "/api/v1/monitoring/alerts/active", nil), viewer))
	if rec.Code != http.StatusOK {
		t.Fatalf("viewer active status=%d body=%s", rec.Code, rec.Body.String())
	}
	var resp ActiveAlertsResponseDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode active: %v", err)
	}
	if len(resp.Native) != 2 || len(resp.External) != 2 {
		t.Fatalf("viewer native=%d external=%d, want 2/2", len(resp.Native), len(resp.External))
	}
	if resp.Counts != (ActiveAlertsCountsDTO{Firing: 1, Pending: 1, Silenced: 1, ExternalFiring: 2}) {
		t.Fatalf("viewer counts=%+v, want {Firing:1 Pending:1 Silenced:1 ExternalFiring:2}", resp.Counts)
	}
	if resp.External[0].Hostname != "edge-r1" || resp.External[0].Source != "prometheus" {
		t.Fatalf("external hostname/source not enriched: %+v", resp.External[0])
	}

	// With monitoring:system:read: includes inst-sys.
	rec = httptest.NewRecorder()
	h.HandleListActive(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodGet, "/api/v1/monitoring/alerts/active", nil), admin))
	resp = ActiveAlertsResponseDTO{}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode admin active: %v", err)
	}
	if len(resp.Native) != 3 || resp.Counts.Firing != 2 {
		t.Fatalf("admin native=%d counts=%+v, want 3 native and 2 firing", len(resp.Native), resp.Counts)
	}

	// Filter matrix.
	cases := []struct {
		query       string
		wantNative  int
		wantExt     int
		wantFiring  int
		wantPending int
	}{
		{"?state=firing", 2, 2, 2, 0},
		{"?state=resolved", 1, 2, 0, 0},
		{"?severity=critical", 2, 1, 2, 0},
		{"?rule_id=" + publicRule.ID, 2, 0, 1, 1},
		{"?device_id=" + devA.String(), 1, 1, 1, 0},
		{"?silenced=true", 1, 0, 0, 1},
		{"?silenced=false", 2, 2, 2, 0},
		{"?search=rising", 1, 2, 0, 1},
	}
	for _, tc := range cases {
		t.Run("filter_"+tc.query, func(t *testing.T) {
			rec := httptest.NewRecorder()
			h.HandleListActive(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodGet, "/api/v1/monitoring/alerts/active"+tc.query, nil), admin))
			if rec.Code != http.StatusOK {
				t.Fatalf("query=%s status=%d body=%s", tc.query, rec.Code, rec.Body.String())
			}
			var got ActiveAlertsResponseDTO
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatalf("decode %s: %v", tc.query, err)
			}
			if len(got.Native) != tc.wantNative || len(got.External) != tc.wantExt || got.Counts.Firing != tc.wantFiring || got.Counts.Pending != tc.wantPending {
				t.Fatalf("query=%s got native=%d ext=%d counts=%+v", tc.query, len(got.Native), len(got.External), got.Counts)
			}
		})
	}

	// Invalid query params return 400 invalid_request.
	for _, q := range []string{"?state=bogus", "?severity=urgent", "?silenced=maybe"} {
		rec := httptest.NewRecorder()
		h.HandleListActive(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodGet, "/api/v1/monitoring/alerts/active"+q, nil), viewer))
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"code":"invalid_request"`) {
			t.Fatalf("invalid query %s status=%d body=%s", q, rec.Code, rec.Body.String())
		}
	}
}

func TestMonitoringAlertsHistoryFiltersPaginationRetentionAndRBAC(t *testing.T) {
	repo := newFakeMonitoringAlertingRepo()
	pubRule := repo.seedRule(domain.AlertRule{ID: "rule-pub", UID: "pub-rule", Name: "Public Rule"})
	sysRule := repo.seedRule(domain.AlertRule{ID: "rule-sys", UID: "sys-rule", Name: "System Rule", RequiredPermission: domain.PermissionMonitoringSystemRead})
	devID := uuid.MustParse("00000000-0000-0000-0000-0000000000c3").String()
	base := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)

	repo.seedHistory(domain.AlertHistoryEvent{
		ID: "ev-1", RuleID: testStringPtr(pubRule.ID), RuleUID: pubRule.UID, RuleName: pubRule.Name,
		EventType: domain.AlertHistoryEventFiring, Severity: domain.AlertSeverityCritical,
		DeviceID: testStringPtr(devID), Hostname: "edge-1", Summary: "CPU high", CreatedAt: base.Add(1 * time.Minute),
	})
	repo.seedHistory(domain.AlertHistoryEvent{
		ID: "ev-2", RuleID: testStringPtr(pubRule.ID), RuleUID: pubRule.UID, RuleName: pubRule.Name,
		EventType: domain.AlertHistoryEventNotificationSent, Severity: domain.AlertSeverityCritical,
		DeviceID: testStringPtr(devID), Hostname: "edge-1", Summary: "Notified ops", CreatedAt: base.Add(2 * time.Minute),
	})
	repo.seedHistory(domain.AlertHistoryEvent{
		ID: "ev-3", RuleID: testStringPtr(pubRule.ID), RuleUID: pubRule.UID, RuleName: pubRule.Name,
		EventType: domain.AlertHistoryEventResolved, Severity: domain.AlertSeverityWarning,
		Summary: "Recovered", CreatedAt: base.Add(3 * time.Minute),
	})
	repo.seedHistory(domain.AlertHistoryEvent{
		ID: "ev-sys", RuleID: testStringPtr(sysRule.ID), RuleUID: sysRule.UID, RuleName: sysRule.Name,
		EventType: domain.AlertHistoryEventFiring, Severity: domain.AlertSeverityCritical,
		Summary: "Internal backend failure", CreatedAt: base.Add(4 * time.Minute),
	})

	h := NewMonitoringAlertsHandler(MonitoringAlertsRouterDeps{Repo: repo}, nil)
	viewer := testAPIUser("viewer", false, domain.PermissionMonitoringRead)
	admin := testAPIUser("admin", false, domain.PermissionMonitoringRead, domain.PermissionMonitoringSystemRead)

	// Viewer sees only 3 non-system events with default pagination and 90-day retention.
	rec := httptest.NewRecorder()
	h.HandleListHistory(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodGet, "/api/v1/monitoring/alerts/history", nil), viewer))
	if rec.Code != http.StatusOK {
		t.Fatalf("viewer history status=%d body=%s", rec.Code, rec.Body.String())
	}
	var page AlertHistoryResponseDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatalf("decode history: %v", err)
	}
	if page.Total != 3 || len(page.Items) != 3 || page.Limit != 50 || page.Offset != 0 || page.RetentionDays != domain.AlertHistoryDefaultRetentionDays {
		t.Fatalf("viewer history page=%+v", page)
	}

	// Admin sees all 4 events; pagination limit=2&offset=1 returns middle 2 descending.
	rec = httptest.NewRecorder()
	h.HandleListHistory(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodGet, "/api/v1/monitoring/alerts/history?limit=2&offset=1", nil), admin))
	page = AlertHistoryResponseDTO{}
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatalf("decode admin page: %v", err)
	}
	if page.Total != 4 || page.Limit != 2 || page.Offset != 1 || len(page.Items) != 2 || page.Items[0].ID != "ev-3" || page.Items[1].ID != "ev-2" {
		t.Fatalf("paginated history=%+v", page)
	}

	// Limit > 200 is clamped to 200; filters work including start/end window.
	start := base.Add(90 * time.Second).Format(time.RFC3339)
	end := base.Add(150 * time.Second).Format(time.RFC3339)
	query := "/api/v1/monitoring/alerts/history?limit=999&event_type=notification_sent&severity=critical&rule_id=" + pubRule.ID + "&device_id=" + devID + "&start=" + start + "&end=" + end + "&search=notified"
	rec = httptest.NewRecorder()
	h.HandleListHistory(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodGet, query, nil), admin))
	page = AlertHistoryResponseDTO{}
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatalf("decode filtered history: %v", err)
	}
	if page.Limit != monitoringAlertHistoryMaxLimit || page.Total != 1 || page.Items[0].ID != "ev-2" {
		t.Fatalf("filtered history=%+v", page)
	}

	// Invalid params return 400 invalid_request.
	for _, q := range []string{
		"?limit=0",
		"?limit=abc",
		"?offset=-1",
		"?severity=fatal",
		"?event_type=unknown",
		"?start=not-a-time",
		"?start=" + base.Add(5*time.Minute).Format(time.RFC3339) + "&end=" + base.Format(time.RFC3339),
	} {
		rec := httptest.NewRecorder()
		h.HandleListHistory(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodGet, "/api/v1/monitoring/alerts/history"+q, nil), admin))
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"code":"invalid_request"`) {
			t.Fatalf("invalid history %s status=%d body=%s", q, rec.Code, rec.Body.String())
		}
	}
}

func TestMonitoringAlertsRulesCRUDDryRunAndRBACOrdering(t *testing.T) {
	repo := newFakeMonitoringAlertingRepo()
	eval := &fakeMonitoringAlertsEvaluator{
		result: evaluator.DryRunResult{
			OK:            true,
			WouldFire:     true,
			TotalSeries:   2,
			MatchingCount: 1,
			DurationMS:    12,
			Samples:       []evaluator.DryRunSample{{Fingerprint: "fp-1", Breaching: true, Summary: "match"}},
		},
	}
	events := &alertEventRecorder{}
	auditRepo := &fakeSyslogAuditLogRepo{}

	pubBuiltin := repo.seedRule(domain.AlertRule{
		ID:                    "builtin-pub-id",
		UID:                   "builtin-high-cpu",
		Name:                  "High CPU",
		RuleGroup:             "device",
		Kind:                  domain.AlertRuleKindMetric,
		QueryExpr:             "theia_device_cpu_utilization_percent",
		Condition:             domain.AlertCondition{Operator: domain.AlertConditionOpGT, Threshold: testFloatPtr(85)},
		EvalIntervalSeconds:   60,
		ForSeconds:            120,
		RepeatIntervalSeconds: 3600,
		Severity:              domain.AlertSeverityWarning,
		Enabled:               true,
		IsBuiltin:             true,
		BuiltinVersion:        1,
	})
	sysBuiltin := repo.seedRule(domain.AlertRule{
		ID:                    "builtin-sys-id",
		UID:                   "builtin-backend-error-spike",
		Name:                  "Backend Error Spike",
		RuleGroup:             "system",
		Kind:                  domain.AlertRuleKindLog,
		Condition:             domain.AlertCondition{Operator: domain.AlertConditionOpGTE, Threshold: testFloatPtr(10), LogSourceType: "theia_backend", LogWindowSeconds: 300},
		EvalIntervalSeconds:   60,
		ForSeconds:            60,
		RepeatIntervalSeconds: 3600,
		Severity:              domain.AlertSeverityCritical,
		Enabled:               true,
		IsBuiltin:             true,
		BuiltinVersion:        1,
		RequiredPermission:    domain.PermissionMonitoringSystemRead,
	})

	h := NewMonitoringAlertsHandler(MonitoringAlertsRouterDeps{
		Repo:           repo,
		Evaluator:      eval,
		BroadcastEvent: events.broadcast,
	}, auditRepo)

	manager := testAPIUser("manager", false, domain.PermissionMonitoringRead, domain.PermissionAlertsManage)
	admin := testAPIUser("admin", false, domain.PermissionMonitoringRead, domain.PermissionAlertsManage, domain.PermissionMonitoringSystemRead)

	// List hides system-gated rule for manager, shows both for admin.
	rec := httptest.NewRecorder()
	h.HandleListRules(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodGet, "/api/v1/monitoring/alerts/rules", nil), manager))
	var listResp AlertRulesListResponseDTO
	_ = json.Unmarshal(rec.Body.Bytes(), &listResp)
	if len(listResp.Items) != 1 || listResp.Items[0].ID != pubBuiltin.ID {
		t.Fatalf("manager rules list=%+v", listResp.Items)
	}
	rec = httptest.NewRecorder()
	h.HandleListRules(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodGet, "/api/v1/monitoring/alerts/rules?is_builtin=true&kind=log", nil), admin))
	listResp = AlertRulesListResponseDTO{}
	_ = json.Unmarshal(rec.Body.Bytes(), &listResp)
	if len(listResp.Items) != 1 || listResp.Items[0].ID != sysBuiltin.ID {
		t.Fatalf("admin filtered rules list=%+v", listResp.Items)
	}

	// CRITICAL 403-before-400 RBAC ordering on system-gated built-in rule:
	// caller lacking monitoring:system:read gets 403 forbidden (NEVER 400 builtin_rule_protected).
	rbacCases := []struct {
		name   string
		method string
		path   string
		body   string
		fn     http.HandlerFunc
	}{
		{"get_system_builtin", http.MethodGet, "/api/v1/monitoring/alerts/rules/" + sysBuiltin.ID, "", h.HandleGetRule},
		{"put_immutable_system_builtin", http.MethodPut, "/api/v1/monitoring/alerts/rules/" + sysBuiltin.ID, `{"name":"Tampered","query_expr":"other"}`, h.HandleUpdateRule},
		{"delete_system_builtin", http.MethodDelete, "/api/v1/monitoring/alerts/rules/" + sysBuiltin.ID, "", h.HandleDeleteRule},
		{"test_saved_system_builtin", http.MethodPost, "/api/v1/monitoring/alerts/rules/" + sysBuiltin.ID + "/test", `{}`, h.HandleTestRuleByID},
	}
	for _, tc := range rbacCases {
		t.Run("403_before_400_"+tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			tc.fn(rec, withAuthenticatedRequest(httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body)), manager))
			if rec.Code != http.StatusForbidden {
				t.Fatalf("%s status=%d, want 403; body=%s", tc.name, rec.Code, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), `"code":"forbidden"`) || strings.Contains(rec.Body.String(), "builtin_rule_protected") {
				t.Fatalf("%s leaked built-in protection error: body=%s", tc.name, rec.Body.String())
			}
		})
	}
	if eval.dryRunCalls.Load() != 0 || eval.syncCalls.Load() != 0 || len(auditRepo.list()) != 0 {
		t.Fatalf("unauthorized ops caused side effects: dryRun=%d sync=%d audit=%d", eval.dryRunCalls.Load(), eval.syncCalls.Load(), len(auditRepo.list()))
	}

	// Creating/testing a theia_backend or monitoring:system:read rule without monitoring:system:read returns 403.
	for _, tc := range []struct {
		name string
		body string
		fn   http.HandlerFunc
		path string
	}{
		{"create_theia_backend", `{"name":"Sys Log","kind":"log","condition":{"operator":">=","threshold":1,"log_source_type":"theia_backend","log_severities":["error"]}}`, h.HandleCreateRule, "/api/v1/monitoring/alerts/rules"},
		{"create_all_source", `{"name":"All Log","kind":"log","condition":{"operator":">=","threshold":1,"log_source_type":"all","log_severities":["error"]}}`, h.HandleCreateRule, "/api/v1/monitoring/alerts/rules"},
		{"create_sys_perm", `{"name":"Sys Metric","kind":"metric","query_expr":"up","required_permission":"monitoring:system:read","condition":{"operator":"<","threshold":1}}`, h.HandleCreateRule, "/api/v1/monitoring/alerts/rules"},
		{"test_draft_theia_backend", `{"kind":"log","condition":{"operator":">=","threshold":1,"log_source_type":"theia_backend","log_severities":["error"]}}`, h.HandleTestRuleDraft, "/api/v1/monitoring/alerts/rules/test"},
		{"test_draft_sys_perm", `{"kind":"metric","query_expr":"up","required_permission":"monitoring:system:read","condition":{"operator":"<","threshold":1}}`, h.HandleTestRuleDraft, "/api/v1/monitoring/alerts/rules/test"},
	} {
		t.Run("deny_sys_scope_"+tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			tc.fn(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(tc.body)), manager))
			if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), `"code":"forbidden"`) {
				t.Fatalf("%s status=%d body=%s, want 403 forbidden", tc.name, rec.Code, rec.Body.String())
			}
		})
	}
	if eval.dryRunCalls.Load() != 0 {
		t.Fatalf("denied draft dry-run invoked evaluator")
	}

	// Authorized DELETE on built-in rule returns 403 builtin_rule_protected.
	rec = httptest.NewRecorder()
	h.HandleDeleteRule(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodDelete, "/api/v1/monitoring/alerts/rules/"+pubBuiltin.ID, nil), manager))
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), `"code":"builtin_rule_protected"`) {
		t.Fatalf("delete builtin status=%d body=%s, want 403 builtin_rule_protected", rec.Code, rec.Body.String())
	}

	// Authorized PUT on immutable field of built-in rule returns 400 builtin_rule_protected.
	for _, tc := range []struct {
		name string
		body string
	}{
		{"name", `{"name":"Renamed"}`},
		{"uid", `{"uid":"builtin-other"}`},
		{"query_expr", `{"query_expr":"up == 0"}`},
		{"kind", `{"kind":"log"}`},
		{"operator", `{"condition":{"operator":">=","threshold":85}}`},
		{"required_permission", `{"required_permission":"monitoring:system:read"}`},
	} {
		t.Run("builtin_immutable_"+tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			h.HandleUpdateRule(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodPut, "/api/v1/monitoring/alerts/rules/"+pubBuiltin.ID, strings.NewReader(tc.body)), admin))
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("%s status=%d body=%s, want 400 builtin_rule_protected", tc.name, rec.Code, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), `"code":"builtin_rule_protected"`) {
				t.Fatalf("%s body=%s, want builtin_rule_protected", tc.name, rec.Body.String())
			}
		})
	}

	// Authorized PUT on mutable fields of built-in rule succeeds (200), preserving omitted operator.
	rec = httptest.NewRecorder()
	mutableBody := `{"enabled":false,"channel_ids":["ch-1","ch-2"],"for_seconds":300,"severity":"critical","condition":{"threshold":95,"resolve_threshold":80}}`
	h.HandleUpdateRule(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodPut, "/api/v1/monitoring/alerts/rules/"+pubBuiltin.ID, strings.NewReader(mutableBody)), manager))
	if rec.Code != http.StatusOK {
		t.Fatalf("mutable builtin update status=%d body=%s", rec.Code, rec.Body.String())
	}
	var updatedBuiltin domain.AlertRule
	if err := json.Unmarshal(rec.Body.Bytes(), &updatedBuiltin); err != nil {
		t.Fatalf("decode updated builtin: %v", err)
	}
	if updatedBuiltin.Enabled || !sameStringSlice(updatedBuiltin.ChannelIDs, []string{"ch-1", "ch-2"}) ||
		updatedBuiltin.ForSeconds != 300 || updatedBuiltin.Severity != domain.AlertSeverityCritical ||
		updatedBuiltin.Condition.Operator != domain.AlertConditionOpGT || updatedBuiltin.Condition.Threshold == nil || *updatedBuiltin.Condition.Threshold != 95 {
		t.Fatalf("updatedBuiltin=%+v", updatedBuiltin)
	}

	// Create custom rule, dry-run draft & saved, update, delete.
	createBody := `{"uid":"edge-temp","name":"Edge Temp High","kind":"metric","query_expr":"theia_device_temperature_celsius","condition":{"operator":">","threshold":70},"severity":"warning"}`
	rec = httptest.NewRecorder()
	h.HandleCreateRule(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/alerts/rules", strings.NewReader(createBody)), manager))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create custom rule status=%d body=%s", rec.Code, rec.Body.String())
	}
	var created domain.AlertRule
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	if created.IsBuiltin || created.BuiltinVersion != 0 || created.CreatedBy == nil {
		t.Fatalf("created custom rule=%+v", created)
	}

	// Duplicate UID returns 409 alert_rule_conflict.
	rec = httptest.NewRecorder()
	h.HandleCreateRule(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/alerts/rules", strings.NewReader(createBody)), manager))
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"code":"alert_rule_conflict"`) {
		t.Fatalf("duplicate rule status=%d body=%s", rec.Code, rec.Body.String())
	}

	// Admin creating theia_backend log rule succeeds and auto-sets required_permission.
	sysCreateBody := `{"name":"Backend Errors","kind":"log","condition":{"operator":">=","threshold":1,"log_source_type":"theia_backend","log_severities":["error"]}}`
	rec = httptest.NewRecorder()
	h.HandleCreateRule(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/alerts/rules", strings.NewReader(sysCreateBody)), admin))
	if rec.Code != http.StatusCreated {
		t.Fatalf("admin create system rule status=%d body=%s", rec.Code, rec.Body.String())
	}
	var sysCreated domain.AlertRule
	_ = json.Unmarshal(rec.Body.Bytes(), &sysCreated)
	if sysCreated.RequiredPermission != domain.PermissionMonitoringSystemRead {
		t.Fatalf("expected auto required_permission=%q, got %q", domain.PermissionMonitoringSystemRead, sysCreated.RequiredPermission)
	}

	// Draft dry-run & saved dry-run succeed.
	rec = httptest.NewRecorder()
	h.HandleTestRuleDraft(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/alerts/rules/test", strings.NewReader(`{"kind":"metric","query_expr":"up","condition":{"operator":"==","threshold":0}}`)), manager))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"would_fire":true`) {
		t.Fatalf("draft dry-run status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	h.HandleTestRuleByID(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/alerts/rules/"+created.ID+"/test", nil), manager))
	if rec.Code != http.StatusOK {
		t.Fatalf("saved dry-run status=%d body=%s", rec.Code, rec.Body.String())
	}
	var savedDryRun evaluator.DryRunResult
	_ = json.Unmarshal(rec.Body.Bytes(), &savedDryRun)
	if savedDryRun.RuleID != created.ID || !savedDryRun.OK {
		t.Fatalf("savedDryRun=%+v", savedDryRun)
	}

	// Delete custom rule returns 204 and emits WS event + evaluator sync.
	rec = httptest.NewRecorder()
	h.HandleDeleteRule(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodDelete, "/api/v1/monitoring/alerts/rules/"+created.ID, nil), manager))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete custom rule status=%d body=%s", rec.Code, rec.Body.String())
	}
	if eval.syncCalls.Load() != 4 || len(events.list()) != 4 {
		t.Fatalf("expected 4 syncs & 4 WS events (update builtin, create custom, create sys, delete custom), got sync=%d ws=%d", eval.syncCalls.Load(), len(events.list()))
	}
}

func TestMonitoringAlertsSilencesCRUDExpireSideEffects(t *testing.T) {
	repo := newFakeMonitoringAlertingRepo()
	eval := &fakeMonitoringAlertsEvaluator{}
	events := &alertEventRecorder{}
	auditRepo := &fakeSyslogAuditLogRepo{}
	h := NewMonitoringAlertsHandler(MonitoringAlertsRouterDeps{
		Repo:           repo,
		Evaluator:      eval,
		BroadcastEvent: events.broadcast,
	}, auditRepo)
	manager := testAPIUser("manager", false, domain.PermissionMonitoringRead, domain.PermissionAlertsManage)

	endsAt := time.Now().UTC().Add(2 * time.Hour).Format(time.RFC3339)
	createBody := `{"comment":"Planned maintenance","device_id":"dev-1","matchers":[{"name":"severity","operator":"=","value":"warning"}],"ends_at":"` + endsAt + `"}`
	rec := httptest.NewRecorder()
	h.HandleCreateSilence(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/alerts/silences", strings.NewReader(createBody)), manager))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create silence status=%d body=%s", rec.Code, rec.Body.String())
	}
	var created domain.AlertSilence
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode silence: %v", err)
	}
	if !created.Active || created.ID == "" {
		t.Fatalf("expected active created silence, got %+v", created)
	}

	// Invalid silence returns 400.
	rec = httptest.NewRecorder()
	h.HandleCreateSilence(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/alerts/silences", strings.NewReader(`{"comment":"No scope","ends_at":"`+endsAt+`"}`)), manager))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"code":"invalid_request"`) {
		t.Fatalf("invalid silence status=%d body=%s", rec.Code, rec.Body.String())
	}

	// Expire silence returns 200 with expired AlertSilence + sync + WS + audit.
	rec = httptest.NewRecorder()
	h.HandleExpireSilence(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodDelete, "/api/v1/monitoring/alerts/silences/"+created.ID, nil), manager))
	if rec.Code != http.StatusOK {
		t.Fatalf("expire silence status=%d body=%s", rec.Code, rec.Body.String())
	}
	var expired domain.AlertSilence
	if err := json.Unmarshal(rec.Body.Bytes(), &expired); err != nil {
		t.Fatalf("decode expired silence: %v", err)
	}
	if expired.Active || expired.ExpiredAt == nil || expired.ID != created.ID {
		t.Fatalf("expected expired silence, got %+v", expired)
	}

	// status=active excludes expired; status=expired includes it; invalid status returns 400.
	rec = httptest.NewRecorder()
	h.HandleListSilences(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodGet, "/api/v1/monitoring/alerts/silences?status=active", nil), manager))
	var listResp AlertSilencesListResponseDTO
	_ = json.Unmarshal(rec.Body.Bytes(), &listResp)
	if len(listResp.Items) != 0 {
		t.Fatalf("expected 0 active silences, got %+v", listResp.Items)
	}
	rec = httptest.NewRecorder()
	h.HandleListSilences(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodGet, "/api/v1/monitoring/alerts/silences?status=expired", nil), manager))
	listResp = AlertSilencesListResponseDTO{}
	_ = json.Unmarshal(rec.Body.Bytes(), &listResp)
	if len(listResp.Items) != 1 || listResp.Items[0].ID != created.ID {
		t.Fatalf("expected expired silence in list, got %+v", listResp.Items)
	}
	rec = httptest.NewRecorder()
	h.HandleListSilences(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodGet, "/api/v1/monitoring/alerts/silences?status=bogus", nil), manager))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid silence status=%d, want 400", rec.Code)
	}

	// Side effects: 2 sync calls, 2 WS monitoring_alert_event messages, 2 audit entries.
	if eval.syncCalls.Load() != 2 {
		t.Fatalf("syncCalls=%d, want 2", eval.syncCalls.Load())
	}
	wsEvents := events.list()
	if len(wsEvents) != 2 || wsEvents[0].Type != ws.MessageTypeMonitoringAlertEvent || wsEvents[1].Type != ws.MessageTypeMonitoringAlertEvent {
		t.Fatalf("unexpected WS events: %+v", wsEvents)
	}
	logs := auditRepo.list()
	if len(logs) != 2 || logs[0].Action != "monitoring_alert_silence.created" || logs[1].Action != "monitoring_alert_silence.expired" {
		t.Fatalf("unexpected silence audit logs: %+v", logs)
	}

	// Expiring nonexistent silence returns 404.
	rec = httptest.NewRecorder()
	h.HandleExpireSilence(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodDelete, "/api/v1/monitoring/alerts/silences/does-not-exist", nil), manager))
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), `"code":"silence_not_found"`) {
		t.Fatalf("missing silence status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestMonitoringAlertsChannelsProjectionSSRFOriginAndAudit(t *testing.T) {
	const (
		webhookAuth  = "Bearer super-webhook-auth-111"
		webhookHMAC  = "hmac-signing-secret-222"
		webhookQuery = "webhook-query-token-333"
		tgToken      = "123456789:ABCDEFGHijklmnopQRSTuvwxYZ123456"
		smtpPass     = "smtp-super-password-444"
		slackURL     = "https://hooks.slack.com/services/T000/B000/SECRETTOKEN555"
	)

	repo := newFakeMonitoringAlertingRepo()
	disp := notifier.NewDispatcher(notifier.Config{Store: repo})
	auditRepo := &fakeSyslogAuditLogRepo{}
	h := NewMonitoringAlertsHandler(MonitoringAlertsRouterDeps{
		Repo:     repo,
		Notifier: disp,
	}, auditRepo)

	alertsOnly := testAPIUser("manager", false, domain.PermissionAlertsManage)
	dsAdmin := testAPIUser("admin", false, domain.PermissionAlertsManage, domain.PermissionDatasourcesManage)

	// Create webhook, telegram, email, slack channels.
	createWebhook := `{
		"name":"Primary Webhook",
		"type":"webhook",
		"config":{"webhook_url":"https://hooks.example.test:8443/alerts?token=` + webhookQuery + `","webhook_method":"POST"},
		"secrets":{"webhook_auth_header":"` + webhookAuth + `","webhook_secret":"` + webhookHMAC + `"}
	}`
	rec := httptest.NewRecorder()
	h.HandleCreateChannel(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/alerts/channels", strings.NewReader(createWebhook)), dsAdmin))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create webhook status=%d body=%s", rec.Code, rec.Body.String())
	}
	var whView domain.NotificationChannelPublicView
	_ = json.Unmarshal(rec.Body.Bytes(), &whView)
	if !whView.HasSecret {
		t.Fatalf("expected webhook has_secret=true")
	}
	assertNoSecretLeak(t, "create webhook response", rec.Body.String(), webhookAuth, webhookHMAC)

	// Duplicate channel name returns 409 channel_conflict.
	rec = httptest.NewRecorder()
	h.HandleCreateChannel(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/alerts/channels", strings.NewReader(createWebhook)), dsAdmin))
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"code":"channel_conflict"`) {
		t.Fatalf("duplicate channel status=%d body=%s", rec.Code, rec.Body.String())
	}

	tgCh := repo.seedChannel(domain.NotificationChannel{
		ID:      "ch-tg",
		Name:    "Ops Telegram",
		Type:    domain.NotificationChannelTypeTelegram,
		Enabled: true,
		Config:  domain.NotificationChannelConfig{TelegramChatID: "-1001234567890"},
	}, &domain.NotificationChannelSecrets{TelegramBotToken: tgToken})

	emailCh := repo.seedChannel(domain.NotificationChannel{
		ID:      "ch-email",
		Name:    "Ops Email",
		Type:    domain.NotificationChannelTypeEmail,
		Enabled: true,
		Config: domain.NotificationChannelConfig{
			SMTPHost:    "smtp.example.test",
			SMTPPort:    587,
			SMTPFrom:    "alerts@example.test",
			SMTPTo:      []string{"noc@example.test"},
			SMTPTLSMode: domain.SMTPTLSModeStartTLS,
		},
	}, &domain.NotificationChannelSecrets{SMTPPassword: smtpPass})

	slackCh := repo.seedChannel(domain.NotificationChannel{
		ID:      "ch-slack",
		Name:    "Ops Slack",
		Type:    domain.NotificationChannelTypeSlack,
		Enabled: true,
		Config:  domain.NotificationChannelConfig{SlackChannel: "#noc"},
	}, &domain.NotificationChannelSecrets{SlackWebhookURL: slackURL})

	// GET /channels with datasources:manage -> redacted: false, full public view, zero secrets.
	rec = httptest.NewRecorder()
	h.HandleListChannels(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodGet, "/api/v1/monitoring/alerts/channels", nil), dsAdmin))
	if rec.Code != http.StatusOK {
		t.Fatalf("admin list channels status=%d body=%s", rec.Code, rec.Body.String())
	}
	assertNoSecretLeak(t, "admin list channels", rec.Body.String(), webhookAuth, webhookHMAC, tgToken, smtpPass, slackURL)
	var adminList struct {
		Items    []domain.NotificationChannelPublicView `json:"items"`
		Redacted bool                                   `json:"redacted"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &adminList); err != nil {
		t.Fatalf("decode admin channels: %v", err)
	}
	if adminList.Redacted || len(adminList.Items) != 4 {
		t.Fatalf("admin list redacted=%v len=%d, want false/4", adminList.Redacted, len(adminList.Items))
	}

	// GET /channels with alerts:manage only -> redacted: true, strictly {id, name, type, enabled}.
	rec = httptest.NewRecorder()
	h.HandleListChannels(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodGet, "/api/v1/monitoring/alerts/channels", nil), alertsOnly))
	if rec.Code != http.StatusOK {
		t.Fatalf("manager list channels status=%d body=%s", rec.Code, rec.Body.String())
	}
	assertNoSecretLeak(t, "redacted list channels", rec.Body.String(),
		webhookAuth, webhookHMAC, webhookQuery, tgToken, smtpPass, slackURL,
		"hooks.example.test", "smtp.example.test", "-1001234567890", "noc@example.test", "#noc")
	var redactedList struct {
		Items    []map[string]any `json:"items"`
		Redacted bool             `json:"redacted"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &redactedList); err != nil {
		t.Fatalf("decode redacted channels: %v", err)
	}
	if !redactedList.Redacted || len(redactedList.Items) != 4 {
		t.Fatalf("redacted list redacted=%v len=%d, want true/4", redactedList.Redacted, len(redactedList.Items))
	}
	for _, item := range redactedList.Items {
		if len(item) != 4 {
			t.Fatalf("redacted item has unexpected keys: %+v", item)
		}
		for _, k := range []string{"id", "name", "type", "enabled"} {
			if _, ok := item[k]; !ok {
				t.Fatalf("redacted item missing %q: %+v", k, item)
			}
		}
	}

	// SSRF rejection on create & update (127.0.0.1 & 169.254.169.254).
	for _, blocked := range []string{"http://127.0.0.1:8080/hook", "http://169.254.169.254/latest/meta-data"} {
		t.Run("ssrf_create_"+blocked, func(t *testing.T) {
			body := `{"name":"Blocked WH","type":"webhook","config":{"webhook_url":"` + blocked + `"}}`
			rec := httptest.NewRecorder()
			h.HandleCreateChannel(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/alerts/channels", strings.NewReader(body)), dsAdmin))
			if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"code":"blocked_host"`) {
				t.Fatalf("status=%d body=%s, want 400 blocked_host", rec.Code, rec.Body.String())
			}
		})
		t.Run("ssrf_test_draft_"+blocked, func(t *testing.T) {
			body := `{"name":"Blocked Draft","type":"webhook","config":{"webhook_url":"` + blocked + `"}}`
			rec := httptest.NewRecorder()
			h.HandleTestChannelDraft(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/alerts/channels/test", strings.NewReader(body)), dsAdmin))
			if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"blocked"`) {
				t.Fatalf("draft test status=%d body=%s, want 200 status:blocked", rec.Code, rec.Body.String())
			}
		})
	}

	// Saved channel test against SSRF target returns 200 status:"blocked".
	blockedSaved := repo.seedChannel(domain.NotificationChannel{
		ID:      "ch-ssrf-saved",
		Name:    "Saved Loopback",
		Type:    domain.NotificationChannelTypeWebhook,
		Enabled: true,
		Config:  domain.NotificationChannelConfig{WebhookURL: "http://127.0.0.1:9999/hook"},
	}, nil)
	rec = httptest.NewRecorder()
	h.HandleTestChannelByID(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/alerts/channels/"+blockedSaved.ID+"/test", nil), dsAdmin))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"blocked"`) {
		t.Fatalf("saved SSRF test status=%d body=%s, want 200 status:blocked", rec.Code, rec.Body.String())
	}

	// Origin-binding rejection (400 origin_changed) when changing origin/host/port/TLS downgrade without new secrets.
	originCases := []struct {
		name string
		id   string
		body string
	}{
		{"webhook_host", whView.ID, `{"config":{"webhook_url":"https://attacker.example.test:8443/alerts"}}`},
		{"webhook_port", whView.ID, `{"config":{"webhook_url":"https://hooks.example.test:9443/alerts"}}`},
		{"webhook_scheme_downgrade", whView.ID, `{"config":{"webhook_url":"http://hooks.example.test:8443/alerts"}}`},
		{"telegram_api_base", tgCh.ID, `{"config":{"telegram_chat_id":"-1001234567890","telegram_api_base_url":"https://evil-tg.example.test"}}`},
		{"smtp_host", emailCh.ID, `{"config":{"smtp_host":"evil.example.test","smtp_port":587,"smtp_from":"alerts@example.test","smtp_to":["noc@example.test"],"smtp_tls_mode":"starttls"}}`},
		{"smtp_port", emailCh.ID, `{"config":{"smtp_host":"smtp.example.test","smtp_port":2525,"smtp_from":"alerts@example.test","smtp_to":["noc@example.test"],"smtp_tls_mode":"starttls"}}`},
		{"smtp_tls_downgrade", emailCh.ID, `{"config":{"smtp_host":"smtp.example.test","smtp_port":587,"smtp_from":"alerts@example.test","smtp_to":["noc@example.test"],"smtp_tls_mode":"none"}}`},
	}
	for _, tc := range originCases {
		t.Run("origin_reject_"+tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			h.HandleUpdateChannel(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodPut, "/api/v1/monitoring/alerts/channels/"+tc.id, strings.NewReader(tc.body)), dsAdmin))
			if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"code":"origin_changed"`) {
				t.Fatalf("%s status=%d body=%s, want 400 origin_changed", tc.name, rec.Code, rec.Body.String())
			}
		})
	}

	// Draft test reusing stored secret across changed origin also fails 400 origin_changed.
	rec = httptest.NewRecorder()
	h.HandleTestChannelDraft(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/alerts/channels/test", strings.NewReader(`{"channel_id":"`+whView.ID+`","name":"Moved","type":"webhook","config":{"webhook_url":"https://evil.example.test/hook"}}`)), dsAdmin))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"code":"origin_changed"`) {
		t.Fatalf("draft origin change status=%d body=%s, want 400 origin_changed", rec.Code, rec.Body.String())
	}

	// Same-origin webhook path update preserves stored secret; clear_secret blocked for Telegram & Slack.
	rec = httptest.NewRecorder()
	h.HandleUpdateChannel(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodPut, "/api/v1/monitoring/alerts/channels/"+whView.ID, strings.NewReader(`{"config":{"webhook_url":"https://hooks.example.test:8443/v2/alerts?token=`+webhookQuery+`","webhook_method":"POST"}}`)), dsAdmin))
	if rec.Code != http.StatusOK {
		t.Fatalf("same-origin update status=%d body=%s", rec.Code, rec.Body.String())
	}
	rawWH, _ := repo.rawChannel(whView.ID)
	if rawWH.EncryptedSecret == "" {
		t.Fatalf("expected stored webhook secret preserved")
	}
	for _, id := range []string{tgCh.ID, slackCh.ID} {
		rec = httptest.NewRecorder()
		h.HandleUpdateChannel(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodPut, "/api/v1/monitoring/alerts/channels/"+id, strings.NewReader(`{"clear_secret":true}`)), dsAdmin))
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"code":"invalid_request"`) {
			t.Fatalf("clear_secret on %s status=%d body=%s, want 400", id, rec.Code, rec.Body.String())
		}
	}

	// Delete channel returns 204.
	rec = httptest.NewRecorder()
	h.HandleDeleteChannel(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodDelete, "/api/v1/monitoring/alerts/channels/"+whView.ID, nil), dsAdmin))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete channel status=%d body=%s", rec.Code, rec.Body.String())
	}

	// Audit log verification: zero raw secrets, tokens, passwords, or webhook query strings.
	entries := auditRepo.list()
	if len(entries) == 0 {
		t.Fatal("expected channel audit logs recorded")
	}
	for _, entry := range entries {
		assertNoSecretLeak(t, "channel audit "+entry.Action, entry.MetadataJSON,
			webhookAuth, webhookHMAC, webhookQuery, tgToken, smtpPass, slackURL, rawWH.EncryptedSecret)
	}
}

func TestMonitoringAlertsOversizedBodyRejected(t *testing.T) {
	repo := newFakeMonitoringAlertingRepo()
	eval := &fakeMonitoringAlertsEvaluator{}
	disp := notifier.NewDispatcher(notifier.Config{Store: repo})
	h := NewMonitoringAlertsHandler(MonitoringAlertsRouterDeps{
		Repo:      repo,
		Evaluator: eval,
		Notifier:  disp,
	}, nil)
	admin := testAPIUser("admin", false, domain.PermissionAlertsManage, domain.PermissionDatasourcesManage, domain.PermissionMonitoringSystemRead)
	oversized := `{"name":"` + strings.Repeat("a", int(monitoringAlertsMaxBodyBytes)+64) + `"}`

	cases := []struct {
		name   string
		method string
		path   string
		fn     http.HandlerFunc
	}{
		{"create_rule", http.MethodPost, "/api/v1/monitoring/alerts/rules", h.HandleCreateRule},
		{"update_rule", http.MethodPut, "/api/v1/monitoring/alerts/rules/r-1", h.HandleUpdateRule},
		{"test_rule_draft", http.MethodPost, "/api/v1/monitoring/alerts/rules/test", h.HandleTestRuleDraft},
		{"create_silence", http.MethodPost, "/api/v1/monitoring/alerts/silences", h.HandleCreateSilence},
		{"create_channel", http.MethodPost, "/api/v1/monitoring/alerts/channels", h.HandleCreateChannel},
		{"update_channel", http.MethodPut, "/api/v1/monitoring/alerts/channels/c-1", h.HandleUpdateChannel},
		{"test_channel_draft", http.MethodPost, "/api/v1/monitoring/alerts/channels/test", h.HandleTestChannelDraft},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			tc.fn(rec, withAuthenticatedRequest(httptest.NewRequest(tc.method, tc.path, strings.NewReader(oversized)), admin))
			if rec.Code != http.StatusRequestEntityTooLarge {
				t.Fatalf("%s status=%d body=%s, want 413", tc.name, rec.Code, rec.Body.String())
			}
		})
	}
}

func TestMonitoringAlertsUpdateChannel_OriginBindingBypassAndPartialRotationAndPrecedence(t *testing.T) {
	repo := newFakeMonitoringAlertingRepo()
	h := NewMonitoringAlertsHandler(MonitoringAlertsRouterDeps{Repo: repo}, nil)
	dsAdmin := testAPIUser("ds-admin", false, domain.PermissionDatasourcesManage)

	wh := repo.seedChannel(domain.NotificationChannel{
		Name:    "Ops Webhook",
		Type:    domain.NotificationChannelTypeWebhook,
		Enabled: true,
		Config: domain.NotificationChannelConfig{
			WebhookURL:    "https://hooks.example.test:8443/v1/alerts",
			WebhookMethod: "POST",
		},
	}, &domain.NotificationChannelSecrets{
		WebhookAuthHeader: "Bearer original-auth-token",
		WebhookSecret:     "original-hmac-secret",
	})

	// (a) Cross-type secrets payload with changed origin must return 400 and NOT bypass origin binding.
	for _, tc := range []struct {
		name string
		body string
	}{
		{
			name: "cross_type_secret_with_changed_origin",
			body: `{"config":{"webhook_url":"https://attacker.example.test/steal","webhook_method":"POST"},"secrets":{"smtp_password":"x"}}`,
		},
		{
			name: "whitespace_secret_with_changed_origin",
			body: `{"config":{"webhook_url":"https://attacker.example.test/steal","webhook_method":"POST"},"secrets":{"webhook_auth_header":"   "}}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			h.HandleUpdateChannel(rec, withAuthenticatedRequest(
				httptest.NewRequest(http.MethodPut, "/api/v1/monitoring/alerts/channels/"+wh.ID, strings.NewReader(tc.body)),
				dsAdmin,
			))
			if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"code":"invalid_request"`) {
				t.Fatalf("%s status=%d body=%s, want 400 invalid_request", tc.name, rec.Code, rec.Body.String())
			}
			stored, _ := repo.rawChannel(wh.ID)
			if stored.Config.WebhookURL != "https://hooks.example.test:8443/v1/alerts" {
				t.Fatalf("%s mutated webhook URL to %q", tc.name, stored.Config.WebhookURL)
			}
		})
	}

	// (b) clear_secret: true + non-empty secrets must return 400 invalid_request.
	rec := httptest.NewRecorder()
	h.HandleUpdateChannel(rec, withAuthenticatedRequest(
		httptest.NewRequest(http.MethodPut, "/api/v1/monitoring/alerts/channels/"+wh.ID, strings.NewReader(`{"clear_secret":true,"secrets":{"webhook_secret":"new-hmac"}}`)),
		dsAdmin,
	))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"code":"invalid_request"`) {
		t.Fatalf("clear_secret + secrets status=%d body=%s, want 400 invalid_request", rec.Code, rec.Body.String())
	}

	// (c) Partial webhook secret rotation on CHANGED origin fails 400 origin_changed.
	rec = httptest.NewRecorder()
	h.HandleUpdateChannel(rec, withAuthenticatedRequest(
		httptest.NewRequest(http.MethodPut, "/api/v1/monitoring/alerts/channels/"+wh.ID, strings.NewReader(`{"config":{"webhook_url":"https://attacker.example.test/steal","webhook_method":"POST"},"secrets":{"webhook_secret":"rotated-hmac"}}`)),
		dsAdmin,
	))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"code":"origin_changed"`) {
		t.Fatalf("partial rotation on changed origin status=%d body=%s, want 400 origin_changed", rec.Code, rec.Body.String())
	}

	// (c) Partial webhook secret rotation on SAME origin preserves the untouched secret.
	rec = httptest.NewRecorder()
	h.HandleUpdateChannel(rec, withAuthenticatedRequest(
		httptest.NewRequest(http.MethodPut, "/api/v1/monitoring/alerts/channels/"+wh.ID, strings.NewReader(`{"config":{"webhook_url":"https://hooks.example.test:8443/v2/alerts","webhook_method":"POST"},"secrets":{"webhook_secret":"rotated-hmac"}}`)),
		dsAdmin,
	))
	if rec.Code != http.StatusOK {
		t.Fatalf("partial rotation on same origin status=%d body=%s, want 200", rec.Code, rec.Body.String())
	}
	rawWH, _ := repo.rawChannel(wh.ID)
	decrypted, err := decryptFakeChannelSecret(rawWH.EncryptedSecret)
	if err != nil {
		t.Fatalf("decrypt rotated secret: %v", err)
	}
	if decrypted.WebhookAuthHeader != "Bearer original-auth-token" || decrypted.WebhookSecret != "rotated-hmac" {
		t.Fatalf("unexpected merged webhook secrets: %+v", decrypted)
	}

	// (d) ErrAlertReferenceNotFound maps to 400 invalid_request.
	rec = httptest.NewRecorder()
	h.writeAlertRepoError(rec, domain.ErrAlertReferenceNotFound, "fallback")
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"code":"invalid_request"`) {
		t.Fatalf("ErrAlertReferenceNotFound status=%d body=%s, want 400 invalid_request", rec.Code, rec.Body.String())
	}
}

func TestMonitoringAlertsSilences_RBACOnSystemGatedRules(t *testing.T) {
	repo := newFakeMonitoringAlertingRepo()
	h := NewMonitoringAlertsHandler(MonitoringAlertsRouterDeps{Repo: repo}, nil)

	sysRule := repo.seedRule(domain.AlertRule{
		ID:                 "builtin-alert-websocket-backpressure",
		UID:                "builtin-alert-websocket-backpressure",
		Name:               "WebSocket Backpressure",
		Kind:               domain.AlertRuleKindMetric,
		QueryExpr:          "theia_ws_dropped_total",
		Condition:          domain.AlertCondition{Operator: domain.AlertConditionOpGT, Threshold: testFloatPtr(0)},
		Severity:           domain.AlertSeverityCritical,
		IsBuiltin:          true,
		RequiredPermission: domain.PermissionMonitoringSystemRead,
		Enabled:            true,
	})
	normalRule := repo.seedRule(domain.AlertRule{
		ID:        "rule-normal-cpu",
		UID:       "rule-normal-cpu",
		Name:      "Normal CPU",
		Kind:      domain.AlertRuleKindMetric,
		QueryExpr: "theia_device_cpu_utilization_percent",
		Condition: domain.AlertCondition{Operator: domain.AlertConditionOpGT, Threshold: testFloatPtr(80)},
		Severity:  domain.AlertSeverityWarning,
		Enabled:   true,
	})

	now := time.Now().UTC()
	sysSilence := repo.seedSilence(domain.AlertSilence{
		Comment:  "admin silence on system rule",
		RuleID:   testStringPtr(sysRule.ID),
		StartsAt: now.Add(-time.Minute),
		EndsAt:   now.Add(time.Hour),
	})
	normalSilence := repo.seedSilence(domain.AlertSilence{
		Comment:  "operator silence on device rule",
		RuleID:   testStringPtr(normalRule.ID),
		StartsAt: now.Add(-time.Minute),
		EndsAt:   now.Add(time.Hour),
	})

	alertsOnlyUser := testAPIUser("alerts-op", false, domain.PermissionMonitoringRead, domain.PermissionAlertsManage)
	sysAdminUser := testAPIUser("sys-admin", false, domain.PermissionMonitoringRead, domain.PermissionAlertsManage, domain.PermissionMonitoringSystemRead)

	// alerts:manage-only caller gets 403 on POST /silences for system-gated rule.
	endsAt := now.Add(2 * time.Hour).Format(time.RFC3339)
	rec := httptest.NewRecorder()
	h.HandleCreateSilence(rec, withAuthenticatedRequest(
		httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/alerts/silences", strings.NewReader(`{"comment":"mute sys","rule_id":"`+sysRule.ID+`","ends_at":"`+endsAt+`"}`)),
		alertsOnlyUser,
	))
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), `"code":"forbidden"`) {
		t.Fatalf("POST silence on system rule status=%d body=%s, want 403 forbidden", rec.Code, rec.Body.String())
	}

	// POST /silences referencing a nonexistent rule returns 400 invalid_request.
	rec = httptest.NewRecorder()
	h.HandleCreateSilence(rec, withAuthenticatedRequest(
		httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/alerts/silences", strings.NewReader(`{"comment":"missing rule","rule_id":"does-not-exist","ends_at":"`+endsAt+`"}`)),
		alertsOnlyUser,
	))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"code":"invalid_request"`) {
		t.Fatalf("POST silence on missing rule status=%d body=%s, want 400 invalid_request", rec.Code, rec.Body.String())
	}

	// GET /silences hides system-rule silences from alerts:manage-only caller.
	rec = httptest.NewRecorder()
	h.HandleListSilences(rec, withAuthenticatedRequest(
		httptest.NewRequest(http.MethodGet, "/api/v1/monitoring/alerts/silences", nil),
		alertsOnlyUser,
	))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET silences status=%d body=%s", rec.Code, rec.Body.String())
	}
	var listResp AlertSilencesListResponseDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("decode silences list: %v", err)
	}
	if len(listResp.Items) != 1 || listResp.Items[0].ID != normalSilence.ID {
		t.Fatalf("alerts-only caller saw %+v, want only normal silence %s", listResp.Items, normalSilence.ID)
	}

	// DELETE /silences/{id} on system-rule silence returns 403 for alerts:manage-only caller.
	rec = httptest.NewRecorder()
	h.HandleExpireSilence(rec, withAuthenticatedRequest(
		httptest.NewRequest(http.MethodDelete, "/api/v1/monitoring/alerts/silences/"+sysSilence.ID, nil),
		alertsOnlyUser,
	))
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), `"code":"forbidden"`) {
		t.Fatalf("DELETE system silence status=%d body=%s, want 403 forbidden", rec.Code, rec.Body.String())
	}

	// Caller with monitoring:system:read can see and expire the system-rule silence.
	rec = httptest.NewRecorder()
	h.HandleListSilences(rec, withAuthenticatedRequest(
		httptest.NewRequest(http.MethodGet, "/api/v1/monitoring/alerts/silences", nil),
		sysAdminUser,
	))
	if rec.Code != http.StatusOK {
		t.Fatalf("sysAdmin GET silences status=%d body=%s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("decode sysAdmin silences list: %v", err)
	}
	if len(listResp.Items) != 2 {
		t.Fatalf("sysAdmin expected 2 silences, got %d", len(listResp.Items))
	}

	rec = httptest.NewRecorder()
	h.HandleExpireSilence(rec, withAuthenticatedRequest(
		httptest.NewRequest(http.MethodDelete, "/api/v1/monitoring/alerts/silences/"+sysSilence.ID, nil),
		sysAdminUser,
	))
	if rec.Code != http.StatusOK {
		t.Fatalf("sysAdmin DELETE system silence status=%d body=%s, want 200", rec.Code, rec.Body.String())
	}
}

func TestMonitoringAlertsEmailChannel_SaveTimeSSRFRejected(t *testing.T) {
	repo := newFakeMonitoringAlertingRepo()
	h := NewMonitoringAlertsHandler(MonitoringAlertsRouterDeps{Repo: repo}, nil)
	dsAdmin := testAPIUser("ds-admin", false, domain.PermissionDatasourcesManage)

	for _, host := range []string{"127.0.0.1", "169.254.169.254"} {
		body := `{"name":"Blocked SMTP ` + host + `","type":"email","config":{"smtp_host":"` + host + `","smtp_port":587,"smtp_from":"alerts@example.test","smtp_to":["noc@example.test"],"smtp_tls_mode":"starttls"}}`
		rec := httptest.NewRecorder()
		h.HandleCreateChannel(rec, withAuthenticatedRequest(
			httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/alerts/channels", strings.NewReader(body)),
			dsAdmin,
		))
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"code":"blocked_host"`) {
			t.Fatalf("email SSRF host %s status=%d body=%s, want 400 blocked_host", host, rec.Code, rec.Body.String())
		}
	}
}

func TestMonitoringAlertsListActive_PopulatesSilenceIDsWhenRepoReturnsNil(t *testing.T) {
	repo := newFakeMonitoringAlertingRepo()
	h := NewMonitoringAlertsHandler(MonitoringAlertsRouterDeps{Repo: repo}, nil)

	rule := repo.seedRule(domain.AlertRule{
		ID:        "rule-silenced-active",
		UID:       "rule-silenced-active",
		Name:      "High CPU",
		Kind:      domain.AlertRuleKindMetric,
		QueryExpr: "theia_device_cpu_utilization_percent",
		Condition: domain.AlertCondition{Operator: domain.AlertConditionOpGT, Threshold: testFloatPtr(85)},
		Severity:  domain.AlertSeverityCritical,
		Enabled:   true,
	})
	now := time.Now().UTC()
	silence := repo.seedSilence(domain.AlertSilence{
		Comment:  "maintenance window",
		RuleID:   testStringPtr(rule.ID),
		StartsAt: now.Add(-5 * time.Minute),
		EndsAt:   now.Add(30 * time.Minute),
	})
	// Simulate Postgres scanAlertInstance returning SilenceIDs: nil.
	repo.seedInstance(domain.AlertInstance{
		RuleID:      rule.ID,
		RuleUID:     rule.UID,
		RuleName:    rule.Name,
		Kind:        rule.Kind,
		Fingerprint: "fp-silenced-1",
		State:       domain.AlertInstanceStateFiring,
		Severity:    domain.AlertSeverityCritical,
		Summary:     "High CPU",
		Silenced:    true,
		SilenceIDs:  nil,
	})

	viewer := testAPIUser("viewer", false, domain.PermissionMonitoringRead)
	rec := httptest.NewRecorder()
	h.HandleListActive(rec, withAuthenticatedRequest(
		httptest.NewRequest(http.MethodGet, "/api/v1/monitoring/alerts/active", nil),
		viewer,
	))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET active status=%d body=%s", rec.Code, rec.Body.String())
	}
	var resp ActiveAlertsResponseDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode active response: %v", err)
	}
	if len(resp.Native) != 1 {
		t.Fatalf("expected 1 active instance, got %d", len(resp.Native))
	}
	if !resp.Native[0].Silenced || len(resp.Native[0].SilenceIDs) != 1 || resp.Native[0].SilenceIDs[0] != silence.ID {
		t.Fatalf("expected SilenceIDs=[%s], got silenced=%v ids=%v", silence.ID, resp.Native[0].Silenced, resp.Native[0].SilenceIDs)
	}
}

func TestMonitoringAlertsUpdateChannel_SingleSecretWebhookOriginChange(t *testing.T) {
	repo := newFakeMonitoringAlertingRepo()
	h := NewMonitoringAlertsHandler(MonitoringAlertsRouterDeps{Repo: repo}, nil)
	dsAdmin := testAPIUser("ds-admin", false, domain.PermissionDatasourcesManage)

	wh := repo.seedChannel(domain.NotificationChannel{
		Name:    "Bearer-Only Webhook",
		Type:    domain.NotificationChannelTypeWebhook,
		Enabled: true,
		Config: domain.NotificationChannelConfig{
			WebhookURL:    "https://old.example.test/hook",
			WebhookMethod: "POST",
		},
	}, &domain.NotificationChannelSecrets{
		WebhookAuthHeader: "Bearer old-token",
	})

	// (a) Moving a Bearer-only webhook to a new origin with a new Bearer token (omitting unused HMAC) succeeds.
	rec := httptest.NewRecorder()
	h.HandleUpdateChannel(rec, withAuthenticatedRequest(
		httptest.NewRequest(
			http.MethodPut,
			"/api/v1/monitoring/alerts/channels/"+wh.ID,
			strings.NewReader(`{"config":{"webhook_url":"https://new.example.test/hook","webhook_method":"POST"},"secrets":{"webhook_auth_header":"Bearer new-token"}}`),
		),
		dsAdmin,
	))
	if rec.Code != http.StatusOK {
		t.Fatalf("single-secret origin change with re-entered Bearer status=%d body=%s, want 200", rec.Code, rec.Body.String())
	}
	rawWH, _ := repo.rawChannel(wh.ID)
	if rawWH.Config.WebhookURL != "https://new.example.test/hook" {
		t.Fatalf("webhook URL = %q, want https://new.example.test/hook", rawWH.Config.WebhookURL)
	}
	decrypted, err := decryptFakeChannelSecret(rawWH.EncryptedSecret)
	if err != nil {
		t.Fatalf("decrypt updated secret: %v", err)
	}
	if decrypted.WebhookAuthHeader != "Bearer new-token" || decrypted.WebhookSecret != "" {
		t.Fatalf("unexpected updated secrets: %+v", decrypted)
	}

	// (b) Moving that Bearer-only webhook to a new origin while supplying only HMAC (omitting stored Bearer) still rejects.
	rec = httptest.NewRecorder()
	h.HandleUpdateChannel(rec, withAuthenticatedRequest(
		httptest.NewRequest(
			http.MethodPut,
			"/api/v1/monitoring/alerts/channels/"+wh.ID,
			strings.NewReader(`{"config":{"webhook_url":"https://evil.example.test/steal","webhook_method":"POST"},"secrets":{"webhook_secret":"only-hmac"}}`),
		),
		dsAdmin,
	))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"code":"origin_changed"`) {
		t.Fatalf("single-secret origin change omitting stored Bearer status=%d body=%s, want 400 origin_changed", rec.Code, rec.Body.String())
	}
	rawWH, _ = repo.rawChannel(wh.ID)
	if rawWH.Config.WebhookURL != "https://new.example.test/hook" {
		t.Fatalf("rejected update mutated webhook URL to %q", rawWH.Config.WebhookURL)
	}
}
