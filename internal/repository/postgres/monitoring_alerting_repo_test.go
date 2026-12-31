package postgres

// This file tests migration 000034, notificationChannelSecretCache concurrency and
// eviction behavior, and MonitoringAlertingRepo CRUD/RBAC/built-in/retention contracts
// using an in-memory database/sql/driver stub matching repo SQL statements.

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	theiacrypto "github.com/lollinoo/theia/internal/crypto"
	"github.com/lollinoo/theia/internal/domain"
)

var (
	stubNotificationChannelColumns = []string{
		"id", "name", "type", "enabled", "config_json", "encrypted_secret",
		"created_by", "created_by_username", "updated_by", "updated_by_username",
		"created_at", "updated_at",
	}
	stubAlertRuleColumns = []string{
		"id", "uid", "name", "description", "rule_group", "kind", "datasource_id",
		"query_expr", "condition_json", "eval_interval_seconds", "for_seconds",
		"resolve_for_seconds", "repeat_interval_seconds", "severity",
		"labels_json", "annotations_json", "channel_ids_json", "notify_on_resolve",
		"enabled", "is_builtin", "builtin_version", "required_permission",
		"last_eval_at", "last_eval_error",
		"created_by", "created_by_username", "updated_by", "updated_by_username",
		"created_at", "updated_at",
	}
	stubAlertSilenceColumns = []string{
		"id", "comment", "rule_id", "rule_name",
		"device_id", "device_hostname", "area_id", "area_name",
		"matchers_json", "starts_at", "ends_at", "expired_at",
		"created_by", "created_by_username", "created_at", "updated_at",
	}
	stubAlertInstanceColumns = []string{
		"id", "rule_id", "rule_uid", "rule_name", "rule_group", "kind", "is_builtin",
		"fingerprint", "state", "severity", "device_id", "hostname",
		"summary", "labels_json", "annotations_json", "value",
		"pending_since", "firing_since", "resolved_at",
		"last_eval_at", "silenced", "last_notified_at", "updated_at",
	}
	stubAlertHistoryColumns = []string{
		"id", "rule_id", "rule_uid", "rule_name", "required_permission", "fingerprint", "event_type",
		"previous_state", "state", "severity", "device_id", "hostname",
		"summary", "value", "labels_json", "details_json", "created_at",
	}
)

type alertChannelMemRow struct {
	id                string
	name              string
	channelType       string
	enabled           bool
	configJSON        []byte
	encryptedSecret   string
	createdBy         any
	createdByUsername string
	updatedBy         any
	updatedByUsername string
	createdAt         time.Time
	updatedAt         time.Time
}

func (r *alertChannelMemRow) toValues(withUsernames bool) []driver.Value {
	cu, uu := r.createdByUsername, r.updatedByUsername
	if !withUsernames {
		cu, uu = "", ""
	}
	return []driver.Value{
		r.id, r.name, r.channelType, r.enabled, append([]byte(nil), r.configJSON...), r.encryptedSecret,
		r.createdBy, cu, r.updatedBy, uu, r.createdAt, r.updatedAt,
	}
}

type alertRuleMemRow struct {
	id                    string
	uid                   string
	name                  string
	description           string
	ruleGroup             string
	kind                  string
	datasourceID          any
	queryExpr             string
	conditionJSON         []byte
	evalIntervalSeconds   int64
	forSeconds            int64
	resolveForSeconds     int64
	repeatIntervalSeconds int64
	severity              string
	labelsJSON            []byte
	annotationsJSON       []byte
	channelIDsJSON        []byte
	notifyOnResolve       bool
	enabled               bool
	isBuiltin             bool
	builtinVersion        int64
	requiredPermission    string
	lastEvalAt            any
	lastEvalError         string
	createdBy             any
	createdByUsername     string
	updatedBy             any
	updatedByUsername     string
	createdAt             time.Time
	updatedAt             time.Time
}

func (r *alertRuleMemRow) toValues() []driver.Value {
	return []driver.Value{
		r.id, r.uid, r.name, r.description, r.ruleGroup, r.kind, r.datasourceID,
		r.queryExpr, append([]byte(nil), r.conditionJSON...), r.evalIntervalSeconds, r.forSeconds,
		r.resolveForSeconds, r.repeatIntervalSeconds, r.severity,
		append([]byte(nil), r.labelsJSON...), append([]byte(nil), r.annotationsJSON...),
		append([]byte(nil), r.channelIDsJSON...), r.notifyOnResolve,
		r.enabled, r.isBuiltin, r.builtinVersion, r.requiredPermission,
		r.lastEvalAt, r.lastEvalError,
		r.createdBy, r.createdByUsername, r.updatedBy, r.updatedByUsername,
		r.createdAt, r.updatedAt,
	}
}

type alertSilenceMemRow struct {
	id           string
	comment      string
	ruleID       any
	deviceID     any
	areaID       any
	matchersJSON []byte
	startsAt     time.Time
	endsAt       time.Time
	expiredAt    any
	createdBy    any
	createdAt    time.Time
	updatedAt    time.Time
}

type alertInstanceKey struct {
	ruleID      string
	fingerprint string
}

type alertInstanceMemRow struct {
	id              string
	ruleID          string
	fingerprint     string
	state           string
	severity        string
	deviceID        any
	summary         string
	labelsJSON      []byte
	annotationsJSON []byte
	value           any
	pendingSince    any
	firingSince     any
	resolvedAt      any
	lastEvalAt      time.Time
	silenced        bool
	lastNotifiedAt  any
	updatedAt       time.Time
}

type alertHistoryMemRow struct {
	id                 string
	ruleID             any
	ruleUID            string
	ruleName           string
	requiredPermission string
	fingerprint        string
	eventType          string
	previousState      string
	state              string
	severity           string
	deviceID           any
	summary            string
	value              any
	labelsJSON         []byte
	detailsJSON        []byte
	createdAt          time.Time
}

type alertMemStore struct {
	mu            sync.Mutex
	db            *sql.DB
	channels      map[string]*alertChannelMemRow
	rules         map[string]*alertRuleMemRow
	silences      map[string]*alertSilenceMemRow
	instances     map[alertInstanceKey]*alertInstanceMemRow
	history       []*alertHistoryMemRow
	usernames     map[string]string
	deviceHosts   map[string]string
	areaNames     map[string]string
	fkErrorIDs    map[string]bool
	queryCalls    []recordedSQLCall
	execCalls     []recordedSQLCall
	events        []string
	advisoryLocks []int64
}

func newAlertMemStore(t *testing.T, keyring *theiacrypto.Keyring) (*alertMemStore, *MonitoringAlertingRepo) {
	t.Helper()
	store := &alertMemStore{
		channels:    make(map[string]*alertChannelMemRow),
		rules:       make(map[string]*alertRuleMemRow),
		silences:    make(map[string]*alertSilenceMemRow),
		instances:   make(map[alertInstanceKey]*alertInstanceMemRow),
		usernames:   map[string]string{"user-1": "alice", "user-2": "bob"},
		deviceHosts: map[string]string{"dev-1": "core-rtr-01", "dev-2": "edge-sw-02"},
		areaNames:   map[string]string{"area-1": "POP North"},
		fkErrorIDs:  make(map[string]bool),
	}
	handler := &stubSQLHandler{
		query: store.handleQuery,
		exec:  store.handleExec,
	}
	db := newStubSQLDB(t, handler)
	store.db = db
	return store, NewMonitoringAlertingRepo(db, keyring)
}

func (s *alertMemStore) resetTrace() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.queryCalls = nil
	s.execCalls = nil
	s.events = nil
	s.advisoryLocks = nil
}

func (s *alertMemStore) putRule(r alertRuleMemRow) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := r
	if cp.conditionJSON == nil {
		cp.conditionJSON = []byte(`{"operator":">","threshold":80}`)
	}
	if cp.labelsJSON == nil {
		cp.labelsJSON = []byte("{}")
	}
	if cp.annotationsJSON == nil {
		cp.annotationsJSON = []byte("{}")
	}
	if cp.channelIDsJSON == nil {
		cp.channelIDsJSON = []byte("[]")
	}
	if cp.evalIntervalSeconds == 0 {
		cp.evalIntervalSeconds = 60
	}
	if cp.severity == "" {
		cp.severity = "warning"
	}
	if cp.createdAt.IsZero() {
		cp.createdAt = time.Date(2026, 12, 31, 6, 0, 0, 0, time.UTC)
	}
	if cp.updatedAt.IsZero() {
		cp.updatedAt = cp.createdAt
	}
	if id, ok := cp.createdBy.(string); ok {
		cp.createdByUsername = s.usernames[id]
	}
	if id, ok := cp.updatedBy.(string); ok {
		cp.updatedByUsername = s.usernames[id]
	}
	s.rules[cp.id] = &cp
}

func (s *alertMemStore) getRule(id string) (alertRuleMemRow, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.rules[id]
	if !ok {
		return alertRuleMemRow{}, false
	}
	cp := *r
	cp.conditionJSON = append([]byte(nil), r.conditionJSON...)
	cp.labelsJSON = append([]byte(nil), r.labelsJSON...)
	cp.annotationsJSON = append([]byte(nil), r.annotationsJSON...)
	cp.channelIDsJSON = append([]byte(nil), r.channelIDsJSON...)
	return cp, true
}

func (s *alertMemStore) getRuleByUID(uid string) (alertRuleMemRow, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range s.rules {
		if r.uid == uid {
			cp := *r
			cp.conditionJSON = append([]byte(nil), r.conditionJSON...)
			cp.labelsJSON = append([]byte(nil), r.labelsJSON...)
			cp.annotationsJSON = append([]byte(nil), r.annotationsJSON...)
			cp.channelIDsJSON = append([]byte(nil), r.channelIDsJSON...)
			return cp, true
		}
	}
	return alertRuleMemRow{}, false
}

func (s *alertMemStore) putChannel(r alertChannelMemRow) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := r
	if cp.configJSON == nil {
		cp.configJSON = []byte("{}")
	}
	if cp.createdAt.IsZero() {
		cp.createdAt = time.Date(2026, 12, 31, 6, 0, 0, 0, time.UTC)
	}
	if cp.updatedAt.IsZero() {
		cp.updatedAt = cp.createdAt
	}
	if id, ok := cp.createdBy.(string); ok {
		cp.createdByUsername = s.usernames[id]
	}
	if id, ok := cp.updatedBy.(string); ok {
		cp.updatedByUsername = s.usernames[id]
	}
	s.channels[cp.id] = &cp
}

func (s *alertMemStore) getChannel(id string) (alertChannelMemRow, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.channels[id]
	if !ok {
		return alertChannelMemRow{}, false
	}
	cp := *r
	cp.configJSON = append([]byte(nil), r.configJSON...)
	return cp, true
}

func (s *alertMemStore) handleQuery(query string, args []driver.Value) (stubSQLRowsData, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.queryCalls = append(s.queryCalls, recordedSQLCall{query: query, args: append([]driver.Value(nil), args...)})

	norm := strings.Join(strings.Fields(query), " ")
	s.events = append(s.events, "Q:"+norm)

	if max := countMaxPlaceholder(norm); max != len(args) {
		return stubSQLRowsData{}, fmt.Errorf("query placeholder mismatch: max=%d args=%d query=%s", max, len(args), norm)
	}

	switch {
	// Notification channels
	case norm == "SELECT id, encrypted_secret FROM monitoring_notification_channels WHERE encrypted_secret != ''":
		var list []*alertChannelMemRow
		for _, r := range s.channels {
			if r.encryptedSecret != "" {
				list = append(list, r)
			}
		}
		sortAlertChannels(list)
		vals := make([][]driver.Value, 0, len(list))
		for _, r := range list {
			vals = append(vals, []driver.Value{r.id, r.encryptedSecret})
		}
		return stubSQLRowsData{columns: []string{"id", "encrypted_secret"}, values: vals}, nil

	case strings.Contains(norm, "FROM monitoring_notification_channels WHERE id = $1 FOR UPDATE"):
		r, ok := s.channels[args[0].(string)]
		if !ok {
			return stubSQLRowsData{columns: stubNotificationChannelColumns}, nil
		}
		return stubSQLRowsData{columns: stubNotificationChannelColumns, values: [][]driver.Value{r.toValues(false)}}, nil

	case strings.Contains(norm, "FROM monitoring_notification_channels c") && strings.Contains(norm, "WHERE c.id = $1"):
		r, ok := s.channels[args[0].(string)]
		if !ok {
			return stubSQLRowsData{columns: stubNotificationChannelColumns}, nil
		}
		return stubSQLRowsData{columns: stubNotificationChannelColumns, values: [][]driver.Value{r.toValues(true)}}, nil

	case strings.Contains(norm, "FROM monitoring_notification_channels c") && strings.Contains(norm, "WHERE c.id IN ("):
		wanted := make(map[string]bool, len(args))
		for _, a := range args {
			wanted[a.(string)] = true
		}
		var list []*alertChannelMemRow
		for _, r := range s.channels {
			if wanted[r.id] {
				list = append(list, r)
			}
		}
		sortAlertChannels(list)
		vals := make([][]driver.Value, 0, len(list))
		for _, r := range list {
			vals = append(vals, r.toValues(true))
		}
		return stubSQLRowsData{columns: stubNotificationChannelColumns, values: vals}, nil

	case strings.Contains(norm, "FROM monitoring_notification_channels c"):
		var list []*alertChannelMemRow
		for _, r := range s.channels {
			list = append(list, r)
		}
		sortAlertChannels(list)
		vals := make([][]driver.Value, 0, len(list))
		for _, r := range list {
			vals = append(vals, r.toValues(true))
		}
		return stubSQLRowsData{columns: stubNotificationChannelColumns, values: vals}, nil

	// Alert rules
	case norm == "SELECT is_builtin FROM monitoring_alert_rules WHERE id = $1":
		r, ok := s.rules[args[0].(string)]
		if !ok {
			return stubSQLRowsData{columns: []string{"is_builtin"}}, nil
		}
		return stubSQLRowsData{columns: []string{"is_builtin"}, values: [][]driver.Value{{r.isBuiltin}}}, nil

	case strings.Contains(norm, "FROM monitoring_alert_rules r") && strings.Contains(norm, "WHERE r.id = $1"):
		r, ok := s.rules[args[0].(string)]
		if !ok {
			return stubSQLRowsData{columns: stubAlertRuleColumns}, nil
		}
		return stubSQLRowsData{columns: stubAlertRuleColumns, values: [][]driver.Value{r.toValues()}}, nil

	case strings.Contains(norm, "FROM monitoring_alert_rules r") && strings.Contains(norm, "WHERE r.uid = $1"):
		uid := args[0].(string)
		for _, r := range s.rules {
			if r.uid == uid {
				return stubSQLRowsData{columns: stubAlertRuleColumns, values: [][]driver.Value{r.toValues()}}, nil
			}
		}
		return stubSQLRowsData{columns: stubAlertRuleColumns}, nil

	case strings.Contains(norm, "FROM monitoring_alert_rules r"):
		matched, err := s.filterAlertRulesLocked(norm, args)
		if err != nil {
			return stubSQLRowsData{}, err
		}
		vals := make([][]driver.Value, 0, len(matched))
		for _, r := range matched {
			vals = append(vals, r.toValues())
		}
		return stubSQLRowsData{columns: stubAlertRuleColumns, values: vals}, nil

	// Alert silences
	case strings.Contains(norm, "FROM monitoring_alert_silences s") && strings.Contains(norm, "WHERE s.id = $1"):
		r, ok := s.silences[args[0].(string)]
		if !ok {
			return stubSQLRowsData{columns: stubAlertSilenceColumns}, nil
		}
		return stubSQLRowsData{columns: stubAlertSilenceColumns, values: [][]driver.Value{s.silenceValuesLocked(r)}}, nil

	case strings.Contains(norm, "FROM monitoring_alert_silences s"):
		matched, err := s.filterAlertSilencesLocked(norm, args)
		if err != nil {
			return stubSQLRowsData{}, err
		}
		vals := make([][]driver.Value, 0, len(matched))
		for _, r := range matched {
			vals = append(vals, s.silenceValuesLocked(r))
		}
		return stubSQLRowsData{columns: stubAlertSilenceColumns, values: vals}, nil

	// Alert instances
	case strings.Contains(norm, "FROM monitoring_alert_instances i") && strings.Contains(norm, "WHERE i.rule_id = $1 AND i.fingerprint = $2"):
		key := alertInstanceKey{ruleID: args[0].(string), fingerprint: args[1].(string)}
		r, ok := s.instances[key]
		if !ok {
			return stubSQLRowsData{columns: stubAlertInstanceColumns}, nil
		}
		return stubSQLRowsData{columns: stubAlertInstanceColumns, values: [][]driver.Value{s.instanceValuesLocked(r)}}, nil

	case strings.Contains(norm, "FROM monitoring_alert_instances i"):
		matched, err := s.filterAlertInstancesLocked(norm, args)
		if err != nil {
			return stubSQLRowsData{}, err
		}
		vals := make([][]driver.Value, 0, len(matched))
		for _, r := range matched {
			vals = append(vals, s.instanceValuesLocked(r))
		}
		return stubSQLRowsData{columns: stubAlertInstanceColumns, values: vals}, nil

	// Alert history
	case strings.HasPrefix(norm, "SELECT COUNT(*) FROM monitoring_alert_history h"):
		matched, _, _, err := s.filterAlertHistoryLocked(norm, args, false)
		if err != nil {
			return stubSQLRowsData{}, err
		}
		return stubSQLRowsData{columns: []string{"count"}, values: [][]driver.Value{{int64(len(matched))}}}, nil

	case strings.Contains(norm, "FROM monitoring_alert_history h"):
		matched, limit, offset, err := s.filterAlertHistoryLocked(norm, args, true)
		if err != nil {
			return stubSQLRowsData{}, err
		}
		if offset >= len(matched) {
			matched = nil
		} else {
			matched = matched[offset:]
			if limit < len(matched) {
				matched = matched[:limit]
			}
		}
		vals := make([][]driver.Value, 0, len(matched))
		for _, r := range matched {
			vals = append(vals, s.historyValuesLocked(r))
		}
		return stubSQLRowsData{columns: stubAlertHistoryColumns, values: vals}, nil

	default:
		return stubSQLRowsData{}, fmt.Errorf("unexpected query in alertMemStore: %s", norm)
	}
}

func (s *alertMemStore) handleExec(query string, args []driver.Value) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.execCalls = append(s.execCalls, recordedSQLCall{query: query, args: append([]driver.Value(nil), args...)})

	norm := strings.Join(strings.Fields(query), " ")
	s.events = append(s.events, "E:"+norm)

	if max := countMaxPlaceholder(norm); max != len(args) {
		return 0, fmt.Errorf("exec placeholder mismatch: max=%d args=%d query=%s", max, len(args), norm)
	}

	switch {
	case norm == "SELECT pg_advisory_xact_lock($1)":
		s.advisoryLocks = append(s.advisoryLocks, args[0].(int64))
		return 0, nil

	// Notification channels
	case strings.HasPrefix(norm, "INSERT INTO monitoring_notification_channels"):
		id, name := args[0].(string), args[1].(string)
		for _, existing := range s.channels {
			if existing.name == name {
				return 0, &pgconn.PgError{Code: "23505", ConstraintName: "monitoring_notification_channels_name_key"}
			}
			if existing.id == id {
				return 0, &pgconn.PgError{Code: "23505", ConstraintName: "monitoring_notification_channels_pkey"}
			}
		}
		row := &alertChannelMemRow{
			id:              id,
			name:            name,
			channelType:     args[2].(string),
			enabled:         args[3].(bool),
			configJSON:      []byte(args[4].(string)),
			encryptedSecret: args[5].(string),
			createdBy:       args[6],
			updatedBy:       args[7],
			createdAt:       args[8].(time.Time),
			updatedAt:       args[9].(time.Time),
		}
		if uid, ok := row.createdBy.(string); ok {
			row.createdByUsername = s.usernames[uid]
		}
		if uid, ok := row.updatedBy.(string); ok {
			row.updatedByUsername = s.usernames[uid]
		}
		s.channels[row.id] = row
		return 1, nil

	case strings.HasPrefix(norm, "UPDATE monitoring_notification_channels SET name = $1"):
		id := args[7].(string)
		name := args[0].(string)
		existing, ok := s.channels[id]
		if !ok {
			return 0, nil
		}
		for otherID, other := range s.channels {
			if otherID != id && other.name == name {
				return 0, &pgconn.PgError{Code: "23505", ConstraintName: "monitoring_notification_channels_name_key"}
			}
		}
		existing.name = name
		existing.channelType = args[1].(string)
		existing.enabled = args[2].(bool)
		existing.configJSON = []byte(args[3].(string))
		existing.encryptedSecret = args[4].(string)
		existing.updatedBy = args[5]
		existing.updatedAt = args[6].(time.Time)
		if uid, ok := existing.updatedBy.(string); ok {
			existing.updatedByUsername = s.usernames[uid]
		} else {
			existing.updatedByUsername = ""
		}
		return 1, nil

	case norm == "UPDATE monitoring_notification_channels SET encrypted_secret = $1 WHERE id = $2":
		id := args[1].(string)
		existing, ok := s.channels[id]
		if !ok {
			return 0, nil
		}
		existing.encryptedSecret = args[0].(string)
		return 1, nil

	case norm == "DELETE FROM monitoring_notification_channels WHERE id = $1":
		id := args[0].(string)
		if _, ok := s.channels[id]; !ok {
			return 0, nil
		}
		delete(s.channels, id)
		return 1, nil

	// Alert rules
	case strings.Contains(norm, "INSERT INTO monitoring_alert_rules") && strings.Contains(norm, "ON CONFLICT (uid) DO UPDATE SET"):
		if !strings.Contains(norm, "WHERE monitoring_alert_rules.is_builtin = TRUE AND monitoring_alert_rules.builtin_version < EXCLUDED.builtin_version") {
			return 0, fmt.Errorf("sync builtin alert rule missing guard: %s", norm)
		}
		uid := args[1].(string)
		incomingVer := args[19].(int64)
		for _, existing := range s.rules {
			if existing.uid == uid {
				if existing.isBuiltin && existing.builtinVersion < incomingVer {
					// Intentionally preserve enabled, channel_ids_json, and datasource_id.
					existing.name = args[2].(string)
					existing.description = args[3].(string)
					existing.ruleGroup = args[4].(string)
					existing.kind = args[5].(string)
					existing.queryExpr = args[7].(string)
					existing.conditionJSON = []byte(args[8].(string))
					existing.evalIntervalSeconds = args[9].(int64)
					existing.forSeconds = args[10].(int64)
					existing.resolveForSeconds = args[11].(int64)
					existing.repeatIntervalSeconds = args[12].(int64)
					existing.severity = args[13].(string)
					existing.labelsJSON = []byte(args[14].(string))
					existing.annotationsJSON = []byte(args[15].(string))
					existing.notifyOnResolve = args[17].(bool)
					existing.builtinVersion = incomingVer
					existing.requiredPermission = args[20].(string)
					existing.updatedAt = args[22].(time.Time)
					return 1, nil
				}
				return 0, nil
			}
		}
		id := args[0].(string)
		s.rules[id] = &alertRuleMemRow{
			id:                    id,
			uid:                   uid,
			name:                  args[2].(string),
			description:           args[3].(string),
			ruleGroup:             args[4].(string),
			kind:                  args[5].(string),
			datasourceID:          args[6],
			queryExpr:             args[7].(string),
			conditionJSON:         []byte(args[8].(string)),
			evalIntervalSeconds:   args[9].(int64),
			forSeconds:            args[10].(int64),
			resolveForSeconds:     args[11].(int64),
			repeatIntervalSeconds: args[12].(int64),
			severity:              args[13].(string),
			labelsJSON:            []byte(args[14].(string)),
			annotationsJSON:       []byte(args[15].(string)),
			channelIDsJSON:        []byte(args[16].(string)),
			notifyOnResolve:       args[17].(bool),
			enabled:               args[18].(bool),
			isBuiltin:             true,
			builtinVersion:        incomingVer,
			requiredPermission:    args[20].(string),
			createdAt:             args[21].(time.Time),
			updatedAt:             args[22].(time.Time),
		}
		return 1, nil

	case strings.HasPrefix(norm, "INSERT INTO monitoring_alert_rules"):
		id, uid := args[0].(string), args[1].(string)
		if dsID, ok := args[6].(string); ok && s.fkErrorIDs[dsID] {
			return 0, &pgconn.PgError{Code: "23503", ConstraintName: "monitoring_alert_rules_datasource_id_fkey"}
		}
		for _, existing := range s.rules {
			if existing.uid == uid {
				return 0, &pgconn.PgError{Code: "23505", ConstraintName: "monitoring_alert_rules_uid_key"}
			}
			if existing.id == id {
				return 0, &pgconn.PgError{Code: "23505", ConstraintName: "monitoring_alert_rules_pkey"}
			}
		}
		row := &alertRuleMemRow{
			id:                    id,
			uid:                   uid,
			name:                  args[2].(string),
			description:           args[3].(string),
			ruleGroup:             args[4].(string),
			kind:                  args[5].(string),
			datasourceID:          args[6],
			queryExpr:             args[7].(string),
			conditionJSON:         []byte(args[8].(string)),
			evalIntervalSeconds:   args[9].(int64),
			forSeconds:            args[10].(int64),
			resolveForSeconds:     args[11].(int64),
			repeatIntervalSeconds: args[12].(int64),
			severity:              args[13].(string),
			labelsJSON:            []byte(args[14].(string)),
			annotationsJSON:       []byte(args[15].(string)),
			channelIDsJSON:        []byte(args[16].(string)),
			notifyOnResolve:       args[17].(bool),
			enabled:               args[18].(bool),
			isBuiltin:             false,
			builtinVersion:        0,
			requiredPermission:    args[19].(string),
			createdBy:             args[20],
			updatedBy:             args[21],
			createdAt:             args[22].(time.Time),
			updatedAt:             args[23].(time.Time),
		}
		if userID, ok := row.createdBy.(string); ok {
			row.createdByUsername = s.usernames[userID]
		}
		if userID, ok := row.updatedBy.(string); ok {
			row.updatedByUsername = s.usernames[userID]
		}
		s.rules[row.id] = row
		return 1, nil

	case strings.HasPrefix(norm, "UPDATE monitoring_alert_rules SET enabled = $1, channel_ids_json = $2::jsonb"):
		id := args[11].(string)
		existing, ok := s.rules[id]
		if !ok || !existing.isBuiltin {
			return 0, nil
		}
		existing.enabled = args[0].(bool)
		existing.channelIDsJSON = []byte(args[1].(string))
		existing.forSeconds = args[2].(int64)
		existing.resolveForSeconds = args[3].(int64)
		existing.repeatIntervalSeconds = args[4].(int64)
		existing.severity = args[5].(string)
		existing.notifyOnResolve = args[6].(bool)
		existing.annotationsJSON = []byte(args[7].(string))
		existing.conditionJSON = []byte(args[8].(string))
		existing.updatedBy = args[9]
		existing.updatedAt = args[10].(time.Time)
		if userID, ok := existing.updatedBy.(string); ok {
			existing.updatedByUsername = s.usernames[userID]
		} else {
			existing.updatedByUsername = ""
		}
		return 1, nil

	case strings.HasPrefix(norm, "UPDATE monitoring_alert_rules SET uid = $1"):
		id, uid := args[21].(string), args[0].(string)
		existing, ok := s.rules[id]
		if !ok || existing.isBuiltin {
			return 0, nil
		}
		if dsID, ok := args[5].(string); ok && s.fkErrorIDs[dsID] {
			return 0, &pgconn.PgError{Code: "23503", ConstraintName: "monitoring_alert_rules_datasource_id_fkey"}
		}
		for otherID, other := range s.rules {
			if otherID != id && other.uid == uid {
				return 0, &pgconn.PgError{Code: "23505", ConstraintName: "monitoring_alert_rules_uid_key"}
			}
		}
		existing.uid = uid
		existing.name = args[1].(string)
		existing.description = args[2].(string)
		existing.ruleGroup = args[3].(string)
		existing.kind = args[4].(string)
		existing.datasourceID = args[5]
		existing.queryExpr = args[6].(string)
		existing.conditionJSON = []byte(args[7].(string))
		existing.evalIntervalSeconds = args[8].(int64)
		existing.forSeconds = args[9].(int64)
		existing.resolveForSeconds = args[10].(int64)
		existing.repeatIntervalSeconds = args[11].(int64)
		existing.severity = args[12].(string)
		existing.labelsJSON = []byte(args[13].(string))
		existing.annotationsJSON = []byte(args[14].(string))
		existing.channelIDsJSON = []byte(args[15].(string))
		existing.notifyOnResolve = args[16].(bool)
		existing.enabled = args[17].(bool)
		existing.requiredPermission = args[18].(string)
		existing.updatedBy = args[19]
		existing.updatedAt = args[20].(time.Time)
		if userID, ok := existing.updatedBy.(string); ok {
			existing.updatedByUsername = s.usernames[userID]
		} else {
			existing.updatedByUsername = ""
		}
		return 1, nil

	case norm == "UPDATE monitoring_alert_rules SET enabled = $1, updated_by = $2, updated_at = $3 WHERE id = $4":
		existing, ok := s.rules[args[3].(string)]
		if !ok {
			return 0, nil
		}
		existing.enabled = args[0].(bool)
		existing.updatedBy = args[1]
		existing.updatedAt = args[2].(time.Time)
		if userID, ok := existing.updatedBy.(string); ok {
			existing.updatedByUsername = s.usernames[userID]
		} else {
			existing.updatedByUsername = ""
		}
		return 1, nil

	case norm == "UPDATE monitoring_alert_rules SET last_eval_at = $1, last_eval_error = $2 WHERE id = $3":
		existing, ok := s.rules[args[2].(string)]
		if !ok {
			return 0, nil
		}
		existing.lastEvalAt = args[0].(time.Time)
		existing.lastEvalError = args[1].(string)
		return 1, nil

	case norm == "DELETE FROM monitoring_alert_rules WHERE id = $1 AND is_builtin = FALSE":
		id := args[0].(string)
		existing, ok := s.rules[id]
		if !ok || existing.isBuiltin {
			return 0, nil
		}
		delete(s.rules, id)
		// Simulate ON DELETE SET NULL on monitoring_alert_history.rule_id.
		for _, ev := range s.history {
			if ev.ruleID == id {
				ev.ruleID = nil
			}
		}
		return 1, nil

	// Alert silences
	case strings.HasPrefix(norm, "INSERT INTO monitoring_alert_silences"):
		for _, fkArg := range []any{args[2], args[3], args[4]} {
			if fkID, ok := fkArg.(string); ok && s.fkErrorIDs[fkID] {
				return 0, &pgconn.PgError{Code: "23503", ConstraintName: "monitoring_alert_silences_fkey"}
			}
		}
		row := &alertSilenceMemRow{
			id:           args[0].(string),
			comment:      args[1].(string),
			ruleID:       args[2],
			deviceID:     args[3],
			areaID:       args[4],
			matchersJSON: []byte(args[5].(string)),
			startsAt:     args[6].(time.Time),
			endsAt:       args[7].(time.Time),
			expiredAt:    nil,
			createdBy:    args[8],
			createdAt:    args[9].(time.Time),
			updatedAt:    args[10].(time.Time),
		}
		s.silences[row.id] = row
		return 1, nil

	case norm == "UPDATE monitoring_alert_silences SET expired_at = COALESCE(expired_at, $1), updated_at = $2 WHERE id = $3":
		existing, ok := s.silences[args[2].(string)]
		if !ok {
			return 0, nil
		}
		if existing.expiredAt == nil {
			existing.expiredAt = args[0].(time.Time)
		}
		existing.updatedAt = args[1].(time.Time)
		return 1, nil

	case norm == "DELETE FROM monitoring_alert_silences WHERE id = $1":
		id := args[0].(string)
		if _, ok := s.silences[id]; !ok {
			return 0, nil
		}
		delete(s.silences, id)
		return 1, nil

	// Alert instances
	case strings.HasPrefix(norm, "INSERT INTO monitoring_alert_instances") && strings.Contains(norm, "ON CONFLICT (rule_id, fingerprint) DO UPDATE SET"):
		key := alertInstanceKey{ruleID: args[1].(string), fingerprint: args[2].(string)}
		id := args[0].(string)
		if prev, exists := s.instances[key]; exists {
			id = prev.id
		}
		s.instances[key] = &alertInstanceMemRow{
			id:              id,
			ruleID:          key.ruleID,
			fingerprint:     key.fingerprint,
			state:           args[3].(string),
			severity:        args[4].(string),
			deviceID:        args[5],
			summary:         args[6].(string),
			labelsJSON:      []byte(args[7].(string)),
			annotationsJSON: []byte(args[8].(string)),
			value:           args[9],
			pendingSince:    args[10],
			firingSince:     args[11],
			resolvedAt:      args[12],
			lastEvalAt:      args[13].(time.Time),
			silenced:        args[14].(bool),
			lastNotifiedAt:  args[15],
			updatedAt:       args[16].(time.Time),
		}
		return 1, nil

	case norm == "DELETE FROM monitoring_alert_instances WHERE rule_id = $1 AND fingerprint = $2":
		key := alertInstanceKey{ruleID: args[0].(string), fingerprint: args[1].(string)}
		if _, ok := s.instances[key]; !ok {
			return 0, nil
		}
		delete(s.instances, key)
		return 1, nil

	case norm == "UPDATE monitoring_alert_instances SET last_notified_at = $1, updated_at = $2 WHERE rule_id = $3 AND fingerprint = $4":
		key := alertInstanceKey{ruleID: args[2].(string), fingerprint: args[3].(string)}
		existing, ok := s.instances[key]
		if !ok {
			return 0, nil
		}
		existing.lastNotifiedAt = args[0].(time.Time)
		existing.updatedAt = args[1].(time.Time)
		return 1, nil

	case norm == "DELETE FROM monitoring_alert_instances WHERE state = 'resolved' AND resolved_at IS NOT NULL AND resolved_at < $1":
		cutoff := args[0].(time.Time)
		var deleted int64
		for key, inst := range s.instances {
			if inst.state != "resolved" || inst.resolvedAt == nil {
				continue
			}
			resolvedAt, ok := inst.resolvedAt.(time.Time)
			if ok && resolvedAt.Before(cutoff) {
				delete(s.instances, key)
				deleted++
			}
		}
		return deleted, nil

	// Alert history
	case strings.HasPrefix(norm, "INSERT INTO monitoring_alert_history"):
		reqPerm := strings.TrimSpace(args[4].(string))
		if reqPerm == "" {
			if ruleID, ok := args[5].(string); ok {
				if rule, exists := s.rules[ruleID]; exists {
					reqPerm = rule.requiredPermission
				}
			}
		}
		s.history = append(s.history, &alertHistoryMemRow{
			id:                 args[0].(string),
			ruleID:             args[1],
			ruleUID:            args[2].(string),
			ruleName:           args[3].(string),
			requiredPermission: reqPerm,
			fingerprint:        args[6].(string),
			eventType:          args[7].(string),
			previousState:      args[8].(string),
			state:              args[9].(string),
			severity:           args[10].(string),
			deviceID:           args[11],
			summary:            args[12].(string),
			value:              args[13],
			labelsJSON:         []byte(args[14].(string)),
			detailsJSON:        []byte(args[15].(string)),
			createdAt:          args[16].(time.Time),
		})
		return 1, nil

	case norm == "DELETE FROM monitoring_alert_history WHERE created_at < $1":
		cutoff := args[0].(time.Time)
		kept := s.history[:0]
		var deleted int64
		for _, ev := range s.history {
			if ev.createdAt.Before(cutoff) {
				deleted++
				continue
			}
			kept = append(kept, ev)
		}
		s.history = kept
		return deleted, nil

	default:
		return 0, fmt.Errorf("unexpected exec in alertMemStore: %s", norm)
	}
}

func sortAlertChannels(list []*alertChannelMemRow) {
	sort.Slice(list, func(i, j int) bool {
		a, b := list[i], list[j]
		if a.channelType != b.channelType {
			return a.channelType < b.channelType
		}
		if a.name != b.name {
			return a.name < b.name
		}
		return a.id < b.id
	})
}

func parseAlertAllowedPerms(norm string, args []driver.Value, idx *int) (bool, map[string]bool) {
	for _, expr := range []string{
		"COALESCE(NULLIF(h.required_permission, ''), r.required_permission, '')",
		"r.required_permission",
	} {
		inPrefix := fmt.Sprintf("COALESCE(%s, '') = '' OR %s IN (", expr, expr)
		if pos := strings.Index(norm, inPrefix); pos != -1 {
			start := pos + len(inPrefix)
			end := strings.Index(norm[start:], ")")
			count := strings.Count(norm[start:start+end], "$")
			perms := make(map[string]bool, count)
			for i := 0; i < count; i++ {
				perms[args[*idx].(string)] = true
				*idx++
			}
			return true, perms
		}
		eqPrefix := fmt.Sprintf("COALESCE(%s, '') = ''", expr)
		if strings.Contains(norm, eqPrefix) {
			return true, map[string]bool{}
		}
	}
	return false, nil
}

func (s *alertMemStore) filterAlertRulesLocked(norm string, args []driver.Value) ([]*alertRuleMemRow, error) {
	idx := 0
	restrictPerms, allowedPerms := parseAlertAllowedPerms(norm, args, &idx)
	var kind, group, searchLike string
	var hasEnabled, enabledVal, hasBuiltin, builtinVal bool
	if strings.Contains(norm, "r.kind = $") {
		kind = args[idx].(string)
		idx++
	}
	if strings.Contains(norm, "r.rule_group = $") {
		group = args[idx].(string)
		idx++
	}
	if strings.Contains(norm, "r.enabled = $") {
		hasEnabled = true
		enabledVal = args[idx].(bool)
		idx++
	}
	if strings.Contains(norm, "r.is_builtin = $") {
		hasBuiltin = true
		builtinVal = args[idx].(bool)
		idx++
	}
	if strings.Contains(norm, "r.name ILIKE $") {
		searchLike = args[idx].(string)
		idx += 4
	}
	if idx != len(args) {
		return nil, fmt.Errorf("parsed %d rule filter args, got %d in %s", idx, len(args), norm)
	}
	var out []*alertRuleMemRow
	for _, r := range s.rules {
		if restrictPerms && !dashboardRowPermitted(r.requiredPermission, allowedPerms) {
			continue
		}
		if kind != "" && r.kind != kind {
			continue
		}
		if group != "" && r.ruleGroup != group {
			continue
		}
		if hasEnabled && r.enabled != enabledVal {
			continue
		}
		if hasBuiltin && r.isBuiltin != builtinVal {
			continue
		}
		if searchLike != "" &&
			!matchEscapedILIKE(r.name, searchLike) &&
			!matchEscapedILIKE(r.description, searchLike) &&
			!matchEscapedILIKE(r.uid, searchLike) &&
			!matchEscapedILIKE(r.ruleGroup, searchLike) {
			continue
		}
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.isBuiltin != b.isBuiltin {
			return a.isBuiltin
		}
		if a.ruleGroup != b.ruleGroup {
			return a.ruleGroup < b.ruleGroup
		}
		if a.name != b.name {
			return a.name < b.name
		}
		return a.id < b.id
	})
	return out, nil
}

func (s *alertMemStore) silenceValuesLocked(r *alertSilenceMemRow) []driver.Value {
	var ruleName, deviceHost, areaName, createdUser string
	if id, ok := r.ruleID.(string); ok {
		if rule, exists := s.rules[id]; exists {
			ruleName = rule.name
		}
	}
	if id, ok := r.deviceID.(string); ok {
		deviceHost = s.deviceHosts[id]
	}
	if id, ok := r.areaID.(string); ok {
		areaName = s.areaNames[id]
	}
	if id, ok := r.createdBy.(string); ok {
		createdUser = s.usernames[id]
	}
	return []driver.Value{
		r.id, r.comment, r.ruleID, ruleName,
		r.deviceID, deviceHost, r.areaID, areaName,
		append([]byte(nil), r.matchersJSON...), r.startsAt, r.endsAt, r.expiredAt,
		r.createdBy, createdUser, r.createdAt, r.updatedAt,
	}
}

func (s *alertMemStore) filterAlertSilencesLocked(norm string, args []driver.Value) ([]*alertSilenceMemRow, error) {
	idx := 0
	var activeOnly, excludeExpired bool
	var activeAt, notEndedAt time.Time
	var ruleID, deviceID, areaID string
	if strings.Contains(norm, "s.expired_at IS NULL AND s.starts_at <= $") {
		activeOnly = true
		activeAt = args[idx].(time.Time)
		idx += 2
	} else if strings.Contains(norm, "s.expired_at IS NULL AND s.ends_at > $") {
		excludeExpired = true
		notEndedAt = args[idx].(time.Time)
		idx++
	}
	if strings.Contains(norm, "s.rule_id = $") {
		ruleID = args[idx].(string)
		idx++
	}
	if strings.Contains(norm, "s.device_id = $") {
		deviceID = args[idx].(string)
		idx++
	}
	if strings.Contains(norm, "s.area_id = $") {
		areaID = args[idx].(string)
		idx++
	}
	if idx != len(args) {
		return nil, fmt.Errorf("parsed %d silence filter args, got %d in %s", idx, len(args), norm)
	}
	var out []*alertSilenceMemRow
	for _, r := range s.silences {
		if activeOnly {
			if r.expiredAt != nil || r.startsAt.After(activeAt) || !r.endsAt.After(activeAt) {
				continue
			}
		} else if excludeExpired {
			if r.expiredAt != nil || !r.endsAt.After(notEndedAt) {
				continue
			}
		}
		if ruleID != "" && r.ruleID != ruleID {
			continue
		}
		if deviceID != "" && r.deviceID != deviceID {
			continue
		}
		if areaID != "" && r.areaID != areaID {
			continue
		}
		out = append(out, r)
	}
	if strings.Contains(norm, "ORDER BY s.ends_at ASC") {
		sort.Slice(out, func(i, j int) bool {
			if !out[i].endsAt.Equal(out[j].endsAt) {
				return out[i].endsAt.Before(out[j].endsAt)
			}
			return out[i].id < out[j].id
		})
	} else {
		sort.Slice(out, func(i, j int) bool {
			if !out[i].endsAt.Equal(out[j].endsAt) {
				return out[i].endsAt.After(out[j].endsAt)
			}
			if !out[i].createdAt.Equal(out[j].createdAt) {
				return out[i].createdAt.After(out[j].createdAt)
			}
			return out[i].id > out[j].id
		})
	}
	return out, nil
}

func (s *alertMemStore) instanceValuesLocked(r *alertInstanceMemRow) []driver.Value {
	rule := s.rules[r.ruleID]
	var host string
	if id, ok := r.deviceID.(string); ok {
		host = s.deviceHosts[id]
	}
	return []driver.Value{
		r.id, r.ruleID, rule.uid, rule.name, rule.ruleGroup, rule.kind, rule.isBuiltin,
		r.fingerprint, r.state, r.severity, r.deviceID, host,
		r.summary, append([]byte(nil), r.labelsJSON...), append([]byte(nil), r.annotationsJSON...), r.value,
		r.pendingSince, r.firingSince, r.resolvedAt,
		r.lastEvalAt, r.silenced, r.lastNotifiedAt, r.updatedAt,
	}
}

func (s *alertMemStore) filterAlertInstancesLocked(norm string, args []driver.Value) ([]*alertInstanceMemRow, error) {
	idx := 0
	restrictPerms, allowedPerms := parseAlertAllowedPerms(norm, args, &idx)
	var states map[string]bool
	if pos := strings.Index(norm, "i.state IN ("); pos != -1 {
		start := pos + len("i.state IN (")
		end := strings.Index(norm[start:], ")")
		count := strings.Count(norm[start:start+end], "$")
		states = make(map[string]bool, count)
		for i := 0; i < count; i++ {
			states[args[idx].(string)] = true
			idx++
		}
	}
	var severity, ruleID, deviceID, searchLike string
	var hasSilenced, silencedVal bool
	if strings.Contains(norm, "i.severity = $") {
		severity = args[idx].(string)
		idx++
	}
	if strings.Contains(norm, "i.rule_id = $") {
		ruleID = args[idx].(string)
		idx++
	}
	if strings.Contains(norm, "i.device_id = $") {
		deviceID = args[idx].(string)
		idx++
	}
	if strings.Contains(norm, "i.silenced = $") {
		hasSilenced = true
		silencedVal = args[idx].(bool)
		idx++
	}
	if strings.Contains(norm, "r.name ILIKE $") {
		searchLike = args[idx].(string)
		idx += 4
	}
	if idx != len(args) {
		return nil, fmt.Errorf("parsed %d instance filter args, got %d in %s", idx, len(args), norm)
	}
	var out []*alertInstanceMemRow
	for _, inst := range s.instances {
		rule, ok := s.rules[inst.ruleID]
		if !ok {
			continue
		}
		if restrictPerms && !dashboardRowPermitted(rule.requiredPermission, allowedPerms) {
			continue
		}
		if len(states) > 0 && !states[inst.state] {
			continue
		}
		if severity != "" && inst.severity != severity {
			continue
		}
		if ruleID != "" && inst.ruleID != ruleID {
			continue
		}
		if deviceID != "" && inst.deviceID != deviceID {
			continue
		}
		if hasSilenced && inst.silenced != silencedVal {
			continue
		}
		if searchLike != "" {
			host := ""
			if id, ok := inst.deviceID.(string); ok {
				host = s.deviceHosts[id]
			}
			if !matchEscapedILIKE(rule.name, searchLike) &&
				!matchEscapedILIKE(rule.uid, searchLike) &&
				!matchEscapedILIKE(inst.summary, searchLike) &&
				!matchEscapedILIKE(host, searchLike) {
				continue
			}
		}
		out = append(out, inst)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].updatedAt.Equal(out[j].updatedAt) {
			return out[i].updatedAt.After(out[j].updatedAt)
		}
		return out[i].id > out[j].id
	})
	return out, nil
}

func (s *alertMemStore) historyValuesLocked(r *alertHistoryMemRow) []driver.Value {
	var host string
	if id, ok := r.deviceID.(string); ok {
		host = s.deviceHosts[id]
	}
	reqPerm := r.requiredPermission
	if reqPerm == "" {
		if id, ok := r.ruleID.(string); ok {
			if rule, exists := s.rules[id]; exists {
				reqPerm = rule.requiredPermission
			}
		}
	}
	return []driver.Value{
		r.id, r.ruleID, r.ruleUID, r.ruleName, reqPerm, r.fingerprint, r.eventType,
		r.previousState, r.state, r.severity, r.deviceID, host,
		r.summary, r.value, append([]byte(nil), r.labelsJSON...), append([]byte(nil), r.detailsJSON...), r.createdAt,
	}
}

func (s *alertMemStore) filterAlertHistoryLocked(norm string, args []driver.Value, withPage bool) ([]*alertHistoryMemRow, int, int, error) {
	idx := 0
	restrictPerms, allowedPerms := parseAlertAllowedPerms(norm, args, &idx)
	var ruleID, deviceID, eventType, severity, searchLike string
	var hasSince, hasUntil bool
	var since, until time.Time
	if strings.Contains(norm, "h.rule_id = $") {
		ruleID = args[idx].(string)
		idx++
	}
	if strings.Contains(norm, "h.device_id = $") {
		deviceID = args[idx].(string)
		idx++
	}
	if strings.Contains(norm, "h.event_type = $") {
		eventType = args[idx].(string)
		idx++
	}
	if strings.Contains(norm, "h.severity = $") {
		severity = args[idx].(string)
		idx++
	}
	if strings.Contains(norm, "h.created_at >= $") {
		hasSince = true
		since = args[idx].(time.Time)
		idx++
	}
	if strings.Contains(norm, "h.created_at <= $") {
		hasUntil = true
		until = args[idx].(time.Time)
		idx++
	}
	if strings.Contains(norm, "h.rule_name ILIKE $") {
		searchLike = args[idx].(string)
		idx += 4
	}
	var limit, offset int
	if withPage {
		limit = int(args[idx].(int64))
		offset = int(args[idx+1].(int64))
		idx += 2
	}
	if idx != len(args) {
		return nil, 0, 0, fmt.Errorf("parsed %d history filter args, got %d in %s", idx, len(args), norm)
	}

	var out []*alertHistoryMemRow
	for _, ev := range s.history {
		reqPerm := ev.requiredPermission
		if reqPerm == "" {
			if id, ok := ev.ruleID.(string); ok {
				if rule, exists := s.rules[id]; exists {
					reqPerm = rule.requiredPermission
				}
			}
		}
		if restrictPerms && !dashboardRowPermitted(reqPerm, allowedPerms) {
			continue
		}
		if ruleID != "" && ev.ruleID != ruleID {
			continue
		}
		if deviceID != "" && ev.deviceID != deviceID {
			continue
		}
		if eventType != "" && ev.eventType != eventType {
			continue
		}
		if severity != "" && ev.severity != severity {
			continue
		}
		if hasSince && ev.createdAt.Before(since) {
			continue
		}
		if hasUntil && ev.createdAt.After(until) {
			continue
		}
		if searchLike != "" {
			host := ""
			if id, ok := ev.deviceID.(string); ok {
				host = s.deviceHosts[id]
			}
			if !matchEscapedILIKE(ev.ruleName, searchLike) &&
				!matchEscapedILIKE(ev.ruleUID, searchLike) &&
				!matchEscapedILIKE(ev.summary, searchLike) &&
				!matchEscapedILIKE(host, searchLike) {
				continue
			}
		}
		out = append(out, ev)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].createdAt.Equal(out[j].createdAt) {
			return out[i].createdAt.After(out[j].createdAt)
		}
		return out[i].id > out[j].id
	})
	return out, limit, offset, nil
}

func float64Ptr(v float64) *float64 { return &v }
func strPtr(v string) *string      { return &v }

func validCustomMetricRule(uid, name string) *domain.AlertRule {
	return &domain.AlertRule{
		UID:                   uid,
		Name:                  name,
		Description:           "High CPU utilization",
		RuleGroup:             "device_health",
		Kind:                  domain.AlertRuleKindMetric,
		QueryExpr:             "theia_device_cpu_utilization_percent",
		Condition:             domain.AlertCondition{Operator: domain.AlertConditionOpGT, Threshold: float64Ptr(85)},
		EvalIntervalSeconds:   60,
		ForSeconds:            120,
		ResolveForSeconds:     30,
		RepeatIntervalSeconds: 3600,
		Severity:              domain.AlertSeverityWarning,
		Labels:                map[string]string{"team": "noc"},
		Annotations:           map[string]string{"summary": "High CPU on {{ $labels.hostname }}"},
		ChannelIDs:            []string{"ch-1"},
		NotifyOnResolve:       true,
		Enabled:               true,
	}
}

func validBuiltinMetricRule(uid, name string, version int) domain.AlertRule {
	return domain.AlertRule{
		UID:                   uid,
		Name:                  name,
		Description:           "Built-in rule",
		RuleGroup:             "theia_device_alerts",
		Kind:                  domain.AlertRuleKindMetric,
		QueryExpr:             "theia_device_up",
		Condition:             domain.AlertCondition{Operator: domain.AlertConditionOpEQ, Threshold: float64Ptr(0)},
		EvalIntervalSeconds:   60,
		ForSeconds:            60,
		ResolveForSeconds:     0,
		RepeatIntervalSeconds: 14400,
		Severity:              domain.AlertSeverityCritical,
		Labels:                map[string]string{"source": "builtin"},
		Annotations:           map[string]string{"summary": "Device down"},
		ChannelIDs:            []string{},
		NotifyOnResolve:       true,
		Enabled:               true,
		IsBuiltin:             true,
		BuiltinVersion:        version,
	}
}

// --- 1. Migration 000034 & Schema Version ---

func TestMonitoringAlertingMigration000034(t *testing.T) {
	if got := SupportedSchemaVersion(); got < 34 {
		t.Fatalf("SupportedSchemaVersion() = %d, want >= 34", got)
	}

	upBytes, err := migrationsFS.ReadFile("migrations/000034_monitoring_alerting.up.sql")
	if err != nil {
		t.Fatalf("reading embedded 000034 up migration: %v", err)
	}
	upSQL := string(upBytes)

	for _, needle := range []string{
		// Tables
		"CREATE TABLE IF NOT EXISTS monitoring_notification_channels",
		"CREATE TABLE IF NOT EXISTS monitoring_alert_rules",
		"CREATE TABLE IF NOT EXISTS monitoring_alert_silences",
		"CREATE TABLE IF NOT EXISTS monitoring_alert_instances",
		"CREATE TABLE IF NOT EXISTS monitoring_alert_history",
		// Constraints & checks
		"type IN ('webhook', 'telegram', 'email', 'slack')",
		"kind IN ('metric', 'log')",
		"severity IN ('critical', 'warning', 'info')",
		"chk_monitoring_alert_rules_builtin_uid",
		"chk_monitoring_alert_silences_time_bounds",
		"chk_monitoring_alert_silences_scope",
		"UNIQUE (rule_id, fingerprint)",
		"state IN ('pending', 'firing', 'resolved')",
		"event_type IN ('firing', 'resolved', 'silenced', 'notification_sent', 'notification_failed')",
		"ON DELETE CASCADE",
		"ON DELETE SET NULL",
		// Indexes
		"idx_monitoring_notification_channels_list",
		"idx_monitoring_alert_rules_list",
		"idx_monitoring_alert_rules_enabled",
		"idx_monitoring_alert_silences_window",
		"idx_monitoring_alert_silences_active",
		"idx_monitoring_alert_silences_rule_id",
		"idx_monitoring_alert_silences_device_id",
		"idx_monitoring_alert_silences_area_id",
		"idx_monitoring_alert_instances_state_updated",
		"idx_monitoring_alert_instances_device_state",
		"idx_monitoring_alert_instances_resolved_prune",
		"idx_monitoring_alert_history_created_at",
		"idx_monitoring_alert_history_rule_created",
		"idx_monitoring_alert_history_device_created",
		"idx_monitoring_alert_history_event_created",
	} {
		if !strings.Contains(upSQL, needle) {
			t.Fatalf("000034 up SQL missing %q", needle)
		}
	}

	// RBAC permissions were introduced in 000031; 000034 must not duplicate inserts.
	upperSQL := strings.ToUpper(upSQL)
	for _, forbidden := range []string{
		"INSERT INTO PERMISSIONS",
		"INSERT INTO ROLE_PERMISSIONS",
		"INSERT INTO ROLES",
	} {
		if strings.Contains(upperSQL, forbidden) {
			t.Fatalf("000034 up SQL must not duplicate RBAC inserts (%q)", forbidden)
		}
	}

	downBytes, err := migrationsFS.ReadFile("migrations/000034_monitoring_alerting.down.sql")
	if err != nil {
		t.Fatalf("reading embedded 000034 down migration: %v", err)
	}
	downSQL := string(downBytes)
	dropOrder := []string{
		"DROP TABLE IF EXISTS monitoring_alert_history",
		"DROP TABLE IF EXISTS monitoring_alert_instances",
		"DROP TABLE IF EXISTS monitoring_alert_silences",
		"DROP TABLE IF EXISTS monitoring_alert_rules",
		"DROP TABLE IF EXISTS monitoring_notification_channels",
	}
	lastPos := -1
	for _, stmt := range dropOrder {
		pos := strings.Index(downSQL, stmt)
		if pos == -1 {
			t.Fatalf("000034 down SQL missing %q", stmt)
		}
		if pos < lastPos {
			t.Fatalf("000034 down SQL drop order invalid around %q", stmt)
		}
		lastPos = pos
	}
}

// --- 2. notificationChannelSecretCache ---

func TestNotificationChannelSecretCache_FIFOEviction256(t *testing.T) {
	ctx := context.Background()
	cache := newNotificationChannelSecretCache(0)
	if cache.maxEntries != 256 {
		t.Fatalf("default maxEntries = %d, want 256", cache.maxEntries)
	}

	var calls atomic.Int32
	for i := 0; i < 256; i++ {
		id := fmt.Sprintf("ch-%03d", i)
		token := fmt.Sprintf("tok-%03d", i)
		got, err := cache.GetOrDecrypt(ctx, id, "cipher-"+id, func() (domain.NotificationChannelSecrets, error) {
			calls.Add(1)
			return domain.NotificationChannelSecrets{WebhookAuthHeader: token}, nil
		})
		if err != nil || got.WebhookAuthHeader != token {
			t.Fatalf("insert %d got (%+v, %v)", i, got, err)
		}
	}
	if len(cache.entries) != 256 || len(cache.order) != 256 || calls.Load() != 256 {
		t.Fatalf("after fill: entries=%d order=%d calls=%d, want 256", len(cache.entries), len(cache.order), calls.Load())
	}

	// Hit entry 0 before eviction (FIFO does not promote on read).
	got0, err := cache.GetOrDecrypt(ctx, "ch-000", "cipher-ch-000", func() (domain.NotificationChannelSecrets, error) {
		calls.Add(1)
		return domain.NotificationChannelSecrets{WebhookAuthHeader: "should-hit-cache"}, nil
	})
	if err != nil || got0.WebhookAuthHeader != "tok-000" || calls.Load() != 256 {
		t.Fatalf("expected cache hit on ch-000: got=%+v calls=%d err=%v", got0, calls.Load(), err)
	}

	// Insert 257th entry: must evict ch-000 (oldest) while keeping ch-001.
	if _, err := cache.GetOrDecrypt(ctx, "ch-256", "cipher-ch-256", func() (domain.NotificationChannelSecrets, error) {
		calls.Add(1)
		return domain.NotificationChannelSecrets{WebhookAuthHeader: "tok-256"}, nil
	}); err != nil {
		t.Fatalf("insert 257th: %v", err)
	}
	if len(cache.entries) != 256 || len(cache.order) != 256 {
		t.Fatalf("after 257th insert: entries=%d order=%d, want 256", len(cache.entries), len(cache.order))
	}

	// ch-001 must still hit cache.
	got1, err := cache.GetOrDecrypt(ctx, "ch-001", "cipher-ch-001", func() (domain.NotificationChannelSecrets, error) {
		calls.Add(1)
		return domain.NotificationChannelSecrets{WebhookAuthHeader: "evicted-wrong"}, nil
	})
	if err != nil || got1.WebhookAuthHeader != "tok-001" || calls.Load() != 257 {
		t.Fatalf("expected ch-001 still cached: got=%+v calls=%d err=%v", got1, calls.Load(), err)
	}

	// ch-000 must have been evicted and re-decrypt.
	got0Reloaded, err := cache.GetOrDecrypt(ctx, "ch-000", "cipher-ch-000", func() (domain.NotificationChannelSecrets, error) {
		calls.Add(1)
		return domain.NotificationChannelSecrets{WebhookAuthHeader: "tok-000-reloaded"}, nil
	})
	if err != nil || got0Reloaded.WebhookAuthHeader != "tok-000-reloaded" || calls.Load() != 258 {
		t.Fatalf("expected ch-000 evicted: got=%+v calls=%d err=%v", got0Reloaded, calls.Load(), err)
	}
}

func TestNotificationChannelSecretCache_SingleflightCancelPanicInvalidationAndRace(t *testing.T) {
	ctx := context.Background()

	t.Run("clone mutation isolation", func(t *testing.T) {
		cache := newNotificationChannelSecretCache(4)
		var calls atomic.Int32
		first, err := cache.GetOrDecrypt(ctx, "ch-1", "cipher-v1", func() (domain.NotificationChannelSecrets, error) {
			calls.Add(1)
			return domain.NotificationChannelSecrets{
				WebhookAuthHeader: "Bearer original",
				WebhookSecret:     "hmac-original",
			}, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		first.WebhookAuthHeader = "mutated"
		first.WebhookSecret = "mutated"

		cloned := first.Clone()
		cloned.WebhookAuthHeader = "mutated-again"

		second, err := cache.GetOrDecrypt(ctx, "ch-1", "cipher-v1", func() (domain.NotificationChannelSecrets, error) {
			calls.Add(1)
			return domain.NotificationChannelSecrets{WebhookAuthHeader: "unexpected"}, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if calls.Load() != 1 || second.WebhookAuthHeader != "Bearer original" || second.WebhookSecret != "hmac-original" {
			t.Fatalf("cache isolation broken: calls=%d got=%+v", calls.Load(), second)
		}
	})

	t.Run("per-key singleflight coalescing and canceled waiter", func(t *testing.T) {
		cache := newNotificationChannelSecretCache(8)
		var callsA, callsB atomic.Int32
		startedA := make(chan struct{})
		releaseA := make(chan struct{})

		decryptA := func() (domain.NotificationChannelSecrets, error) {
			if callsA.Add(1) == 1 {
				close(startedA)
			}
			<-releaseA
			return domain.NotificationChannelSecrets{TelegramBotToken: "123456:shared-bot-token"}, nil
		}

		const peers = 12
		var wg sync.WaitGroup
		results := make([]string, peers)
		errs := make([]error, peers)
		for i := 0; i < peers; i++ {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				sec, err := cache.GetOrDecrypt(ctx, "ch-a", "cipher-a", decryptA)
				results[idx] = sec.TelegramBotToken
				errs[idx] = err
			}(i)
		}

		<-startedA
		// Different key must proceed independently without blocking on ch-a.
		gotB, err := cache.GetOrDecrypt(ctx, "ch-b", "cipher-b", func() (domain.NotificationChannelSecrets, error) {
			callsB.Add(1)
			return domain.NotificationChannelSecrets{SlackWebhookURL: "https://hooks.slack.com/services/T/B/X"}, nil
		})
		if err != nil || gotB.SlackWebhookURL == "" || callsB.Load() != 1 {
			close(releaseA)
			wg.Wait()
			t.Fatalf("independent key failed: got=%+v calls=%d err=%v", gotB, callsB.Load(), err)
		}

		// Canceled waiter on ch-a returns ctx.Err() without poisoning peer waiters.
		canceledCtx, cancel := context.WithCancel(ctx)
		cancel()
		if _, err := cache.GetOrDecrypt(canceledCtx, "ch-a", "cipher-a", decryptA); !errors.Is(err, context.Canceled) {
			close(releaseA)
			wg.Wait()
			t.Fatalf("canceled waiter error = %v, want context.Canceled", err)
		}

		close(releaseA)
		wg.Wait()

		if callsA.Load() != 1 {
			t.Fatalf("singleflight callsA = %d, want 1", callsA.Load())
		}
		for i := 0; i < peers; i++ {
			if errs[i] != nil || results[i] != "123456:shared-bot-token" {
				t.Fatalf("peer %d got (%q, %v)", i, results[i], errs[i])
			}
		}

		// Rotated ciphertext on same channelID misses cache and decrypts fresh value.
		gotRot, err := cache.GetOrDecrypt(ctx, "ch-a", "cipher-a-v2", func() (domain.NotificationChannelSecrets, error) {
			callsA.Add(1)
			return domain.NotificationChannelSecrets{TelegramBotToken: "123456:rotated-bot-token"}, nil
		})
		if err != nil || gotRot.TelegramBotToken != "123456:rotated-bot-token" || callsA.Load() != 2 {
			t.Fatalf("rotated ciphertext did not miss: got=%+v calls=%d err=%v", gotRot, callsA.Load(), err)
		}
	})

	t.Run("canceled context on cache miss skips decryptFn", func(t *testing.T) {
		cache := newNotificationChannelSecretCache(4)
		canceledCtx, cancel := context.WithCancel(ctx)
		cancel()
		var called atomic.Bool
		_, err := cache.GetOrDecrypt(canceledCtx, "ch-cancel", "cipher", func() (domain.NotificationChannelSecrets, error) {
			called.Store(true)
			return domain.NotificationChannelSecrets{}, nil
		})
		if !errors.Is(err, context.Canceled) || called.Load() {
			t.Fatalf("expected context.Canceled without decrypt call: err=%v called=%v", err, called.Load())
		}
	})

	t.Run("panic cleanup unblocks waiters and allows recovery", func(t *testing.T) {
		cache := newNotificationChannelSecretCache(4)
		started := make(chan struct{})
		proceed := make(chan struct{})

		leaderPanic := make(chan any, 1)
		go func() {
			defer func() { leaderPanic <- recover() }()
			_, _ = cache.GetOrDecrypt(ctx, "ch-panic", "cipher-p", func() (domain.NotificationChannelSecrets, error) {
				close(started)
				<-proceed
				panic("decrypt-boom")
			})
		}()

		<-started
		waiterErr := make(chan error, 1)
		go func() {
			_, err := cache.GetOrDecrypt(ctx, "ch-panic", "cipher-p", func() (domain.NotificationChannelSecrets, error) {
				return domain.NotificationChannelSecrets{SMTPPassword: "unexpected"}, nil
			})
			waiterErr <- err
		}()

		// Let waiter register on the in-flight entry before releasing the panic.
		time.Sleep(15 * time.Millisecond)
		close(proceed)

		if p := <-leaderPanic; p != "decrypt-boom" {
			t.Fatalf("leader panic = %v, want decrypt-boom", p)
		}
		select {
		case err := <-waiterErr:
			if err == nil || !strings.Contains(err.Error(), "panicked") {
				t.Fatalf("waiter error = %v, want panic error", err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("waiter wedged after leader panic")
		}

		// Subsequent call must succeed cleanly (no stale inflight or cached entry).
		recovered, err := cache.GetOrDecrypt(ctx, "ch-panic", "cipher-p", func() (domain.NotificationChannelSecrets, error) {
			return domain.NotificationChannelSecrets{SMTPPassword: "recovered-pass"}, nil
		})
		if err != nil || recovered.SMTPPassword != "recovered-pass" {
			t.Fatalf("post-panic call = (%+v, %v)", recovered, err)
		}
	})

	t.Run("InvalidateChannel clears target only and blocks in-flight repopulation", func(t *testing.T) {
		var nilCache *notificationChannelSecretCache
		nilCache.InvalidateChannel("ch-nil") // must not panic

		cache := newNotificationChannelSecretCache(4)
		cache.InvalidateChannel("") // no-op

		var calls atomic.Int32
		if _, err := cache.GetOrDecrypt(ctx, "ch-keep", "c1", func() (domain.NotificationChannelSecrets, error) {
			calls.Add(1)
			return domain.NotificationChannelSecrets{SMTPPassword: "keep"}, nil
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := cache.GetOrDecrypt(ctx, "ch-drop", "c2", func() (domain.NotificationChannelSecrets, error) {
			calls.Add(1)
			return domain.NotificationChannelSecrets{SMTPPassword: "drop"}, nil
		}); err != nil {
			t.Fatal(err)
		}

		cache.InvalidateChannel("ch-drop")
		if _, err := cache.GetOrDecrypt(ctx, "ch-keep", "c1", func() (domain.NotificationChannelSecrets, error) {
			calls.Add(1)
			return domain.NotificationChannelSecrets{SMTPPassword: "should-not-run"}, nil
		}); err != nil {
			t.Fatal(err)
		}
		if calls.Load() != 2 {
			t.Fatalf("unrelated ch-keep was invalidated: calls=%d", calls.Load())
		}

		started := make(chan struct{})
		release := make(chan struct{})
		done := make(chan error, 1)
		go func() {
			_, err := cache.GetOrDecrypt(ctx, "ch-inflight", "c3", func() (domain.NotificationChannelSecrets, error) {
				close(started)
				<-release
				return domain.NotificationChannelSecrets{SMTPPassword: "stale"}, nil
			})
			done <- err
		}()
		<-started
		cache.InvalidateChannel("ch-inflight")
		close(release)
		if err := <-done; err != nil {
			t.Fatalf("in-flight decrypt error = %v", err)
		}
		if len(cache.entries) != 1 {
			t.Fatalf("expected only ch-keep cached after invalidating in-flight ch-inflight, got %d", len(cache.entries))
		}
	})

	t.Run("race safety under concurrent reads writes invalidations and cancels", func(t *testing.T) {
		cache := newNotificationChannelSecretCache(16)
		var wg sync.WaitGroup
		for g := 0; g < 16; g++ {
			wg.Add(1)
			go func(gid int) {
				defer wg.Done()
				for i := 0; i < 40; i++ {
					chID := fmt.Sprintf("ch-%d", (gid+i)%6)
					cipher := fmt.Sprintf("cipher-%d", i%3)
					reqCtx := ctx
					var cancel context.CancelFunc
					if i%7 == 0 {
						reqCtx, cancel = context.WithCancel(ctx)
						cancel()
					}
					_, _ = cache.GetOrDecrypt(reqCtx, chID, cipher, func() (domain.NotificationChannelSecrets, error) {
						if i%11 == 0 {
							return domain.NotificationChannelSecrets{}, errors.New("transient decrypt error")
						}
						return domain.NotificationChannelSecrets{WebhookAuthHeader: "tok-" + chID}, nil
					})
					if cancel != nil {
						cancel()
					}
					if i%5 == 0 {
						cache.InvalidateChannel(chID)
					}
				}
			}(g)
		}
		wg.Wait()
	})
}

// --- 3. Notification Channel Secret Lifecycle ---

func TestMonitoringAlertingRepo_ChannelReadsNeverDecrypt(t *testing.T) {
	// Deliberately nil keyring: List/Get/GetByIDs must never attempt decryption.
	store, repo := newAlertMemStore(t, nil)
	ctx := context.Background()

	store.putChannel(alertChannelMemRow{
		id:              "ch-wh",
		name:            "Ops Webhook",
		channelType:     string(domain.NotificationChannelTypeWebhook),
		enabled:         true,
		configJSON:      []byte(`{"webhook_url":"https://hooks.example.com/alert","webhook_method":"POST"}`),
		encryptedSecret: "theia:v1:opaque-ciphertext-never-decrypted",
		createdBy:       "user-1",
		updatedBy:       "user-2",
	})
	store.putChannel(alertChannelMemRow{
		id:              "ch-em",
		name:            "NOC Email",
		channelType:     string(domain.NotificationChannelTypeEmail),
		enabled:         true,
		configJSON:      []byte(`{"smtp_host":"smtp.example.com","smtp_port":587,"smtp_from":"a@example.com","smtp_to":["b@example.com"],"smtp_tls_mode":"starttls"}`),
		encryptedSecret: "theia:v1:opaque-email-secret",
	})

	all, err := repo.ListNotificationChannels(ctx)
	if err != nil {
		t.Fatalf("ListNotificationChannels() error = %v", err)
	}
	if len(all) != 2 || all[0].ID != "ch-em" || all[1].ID != "ch-wh" {
		t.Fatalf("unexpected channel list order: %+v", all)
	}
	if all[1].EncryptedSecret != "theia:v1:opaque-ciphertext-never-decrypted" || all[1].CreatedByUsername != "alice" || all[1].UpdatedByUsername != "bob" {
		t.Fatalf("channel read altered secret or usernames: %+v", all[1])
	}

	got, err := repo.GetNotificationChannelByID(ctx, "  ch-wh  ")
	if err != nil || got.EncryptedSecret != "theia:v1:opaque-ciphertext-never-decrypted" {
		t.Fatalf("GetNotificationChannelByID() = (%+v, %v)", got, err)
	}
	if _, err := repo.GetNotificationChannelByID(ctx, "missing"); !errors.Is(err, domain.ErrNotificationChannelNotFound) {
		t.Fatalf("GetNotificationChannelByID(missing) error = %v, want ErrNotificationChannelNotFound", err)
	}

	byIDs, err := repo.GetNotificationChannelsByIDs(ctx, []string{" ch-wh ", "", "ch-wh", "ch-em"})
	if err != nil || len(byIDs) != 2 || byIDs[0].ID != "ch-em" || byIDs[1].ID != "ch-wh" {
		t.Fatalf("GetNotificationChannelsByIDs() = (%+v, %v)", byIDs, err)
	}
	empty, err := repo.GetNotificationChannelsByIDs(ctx, []string{"  ", ""})
	if err != nil || len(empty) != 0 {
		t.Fatalf("GetNotificationChannelsByIDs(empty) = (%+v, %v)", empty, err)
	}
}

func TestMonitoringAlertingRepo_ChannelSecretLifecycle(t *testing.T) {
	keyring := mustTestKeyring(t, "kid-alert", map[string]string{
		"kid-alert": "monitoring-alerting-channel-secret-key",
	})
	store, repo := newAlertMemStore(t, keyring)
	ctx := context.Background()

	// Telegram and Slack require secrets on create and reject ClearSecret.
	for _, tc := range []struct {
		name  string
		write domain.NotificationChannelWrite
	}{
		{
			name: "telegram missing secret",
			write: domain.NotificationChannelWrite{
				Channel: domain.NotificationChannel{
					Name: "TG No Secret", Type: domain.NotificationChannelTypeTelegram, Enabled: true,
					Config: domain.NotificationChannelConfig{TelegramChatID: "-100123456"},
				},
			},
		},
		{
			name: "telegram ClearSecret rejected",
			write: domain.NotificationChannelWrite{
				Channel: domain.NotificationChannel{
					Name: "TG Clear", Type: domain.NotificationChannelTypeTelegram, Enabled: true,
					Config: domain.NotificationChannelConfig{TelegramChatID: "-100123456"},
				},
				ClearSecret: true,
			},
		},
		{
			name: "slack missing secret",
			write: domain.NotificationChannelWrite{
				Channel: domain.NotificationChannel{
					Name: "Slack No Secret", Type: domain.NotificationChannelTypeSlack, Enabled: true,
					Config: domain.NotificationChannelConfig{SlackChannel: "#noc"},
				},
			},
		},
		{
			name: "slack ClearSecret rejected",
			write: domain.NotificationChannelWrite{
				Channel: domain.NotificationChannel{
					Name: "Slack Clear", Type: domain.NotificationChannelTypeSlack, Enabled: true,
					Config: domain.NotificationChannelConfig{SlackChannel: "#noc"},
				},
				ClearSecret: true,
			},
		},
	} {
		if _, err := repo.CreateNotificationChannel(ctx, tc.write); err == nil {
			t.Fatalf("%s: expected error, got nil", tc.name)
		}
	}

	// Create telegram channel with valid bot token.
	tgToken := "123456789:ABCDEFGHIJKLMNOPQRSTUVWXYZabcdef"
	tg, err := repo.CreateNotificationChannel(ctx, domain.NotificationChannelWrite{
		Channel: domain.NotificationChannel{
			ID: "ch-tg", Name: "NOC Telegram", Type: domain.NotificationChannelTypeTelegram, Enabled: true,
			Config:    domain.NotificationChannelConfig{TelegramChatID: "-100999"},
			CreatedBy: strPtr("user-1"),
		},
		Secrets: &domain.NotificationChannelSecrets{TelegramBotToken: tgToken},
	})
	if err != nil {
		t.Fatalf("CreateNotificationChannel(telegram) error = %v", err)
	}
	assertEnvelopeWithKeyID(t, tg.EncryptedSecret, "kid-alert")
	if strings.Contains(tg.EncryptedSecret, tgToken) {
		t.Fatal("EncryptedSecret leaked telegram bot token")
	}

	// Duplicate channel name maps 23505 -> ErrNotificationChannelConflict.
	if _, err := repo.CreateNotificationChannel(ctx, domain.NotificationChannelWrite{
		Channel: domain.NotificationChannel{
			Name: "NOC Telegram", Type: domain.NotificationChannelTypeWebhook, Enabled: true,
			Config: domain.NotificationChannelConfig{WebhookURL: "https://hooks.example.com/dup"},
		},
	}); !errors.Is(err, domain.ErrNotificationChannelConflict) {
		t.Fatalf("duplicate CreateNotificationChannel error = %v, want ErrNotificationChannelConflict", err)
	}

	// DecryptNotificationChannelSecrets decrypts and caches; subsequent call hits cache.
	dec1, err := repo.DecryptNotificationChannelSecrets(ctx, tg)
	if err != nil || dec1.TelegramBotToken != tgToken {
		t.Fatalf("DecryptNotificationChannelSecrets() = (%+v, %v)", dec1, err)
	}
	if len(repo.secrets.entries) != 1 {
		t.Fatalf("expected 1 cached secret entry, got %d", len(repo.secrets.entries))
	}
	// Replace repo keyring with nil to verify guardrail, then with a different keyring to prove second decrypt is served from cache.
	savedKeyring := repo.keyring
	repo.keyring = nil
	if _, err := repo.DecryptNotificationChannelSecrets(ctx, tg); err == nil {
		t.Fatal("expected nil keyring guardrail")
	}
	repo.keyring = mustTestKeyring(t, "kid-other", map[string]string{
		"kid-other": "completely-different-secret-key",
	})
	dec2, err := repo.DecryptNotificationChannelSecrets(ctx, tg)
	if err != nil || dec2.TelegramBotToken != tgToken {
		t.Fatalf("cached DecryptNotificationChannelSecrets() = (%+v, %v)", dec2, err)
	}
	repo.keyring = savedKeyring

	// Telegram rejects ClearSecret on update.
	if _, err := repo.UpdateNotificationChannel(ctx, tg.ID, domain.NotificationChannelWrite{
		Channel: domain.NotificationChannel{
			Name: "NOC Telegram", Type: domain.NotificationChannelTypeTelegram, Enabled: true,
			Config: domain.NotificationChannelConfig{TelegramChatID: "-100999"},
		},
		ClearSecret: true,
	}); err == nil {
		t.Fatal("UpdateNotificationChannel(telegram ClearSecret) expected error")
	}

	// Unchanged type with omitted secret preserves ciphertext byte-for-byte and invalidates cache.
	store.resetTrace()
	tgUpdated, err := repo.UpdateNotificationChannel(ctx, tg.ID, domain.NotificationChannelWrite{
		Channel: domain.NotificationChannel{
			Name: "NOC Telegram Renamed", Type: domain.NotificationChannelTypeTelegram, Enabled: true,
			Config:    domain.NotificationChannelConfig{TelegramChatID: "-100888"},
			UpdatedBy: strPtr("user-2"),
		},
	})
	if err != nil {
		t.Fatalf("UpdateNotificationChannel(preserve secret) error = %v", err)
	}
	if _, ok := findRecordedCall(store.queryCalls, "FOR UPDATE"); !ok {
		t.Fatal("UpdateNotificationChannel must lock row with FOR UPDATE")
	}
	if tgUpdated.EncryptedSecret != tg.EncryptedSecret {
		t.Fatal("UpdateNotificationChannel unexpectedly rewrote EncryptedSecret on unchanged type")
	}
	if len(repo.secrets.entries) != 0 {
		t.Fatalf("UpdateNotificationChannel did not invalidate secret cache: %d remain", len(repo.secrets.entries))
	}

	// Switching telegram -> webhook without secrets clears stale secret.
	switched, err := repo.UpdateNotificationChannel(ctx, tg.ID, domain.NotificationChannelWrite{
		Channel: domain.NotificationChannel{
			Name: "NOC Webhook Now", Type: domain.NotificationChannelTypeWebhook, Enabled: true,
			Config: domain.NotificationChannelConfig{WebhookURL: "https://hooks.example.com/alerts"},
		},
	})
	if err != nil {
		t.Fatalf("UpdateNotificationChannel(tg->webhook) error = %v", err)
	}
	if switched.EncryptedSecret != "" {
		t.Fatalf("switching to webhook without secrets left stale ciphertext: %q", switched.EncryptedSecret)
	}

	// Switching webhook -> slack without secrets fails.
	if _, err := repo.UpdateNotificationChannel(ctx, tg.ID, domain.NotificationChannelWrite{
		Channel: domain.NotificationChannel{
			Name: "NOC Slack", Type: domain.NotificationChannelTypeSlack, Enabled: true,
			Config: domain.NotificationChannelConfig{SlackChannel: "#alerts"},
		},
	}); err == nil {
		t.Fatal("UpdateNotificationChannel(webhook->slack without secret) expected error")
	}

	// Webhook and email allow optional secrets and ClearSecret on create/update.
	whNoSecret, err := repo.CreateNotificationChannel(ctx, domain.NotificationChannelWrite{
		Channel: domain.NotificationChannel{
			ID: "ch-wh-plain", Name: "Plain Webhook", Type: domain.NotificationChannelTypeWebhook, Enabled: true,
			Config: domain.NotificationChannelConfig{WebhookURL: "https://hooks.example.com/plain"},
		},
	})
	if err != nil || whNoSecret.EncryptedSecret != "" {
		t.Fatalf("Create webhook without secret = (%+v, %v)", whNoSecret, err)
	}
	whWithSecret, err := repo.CreateNotificationChannel(ctx, domain.NotificationChannelWrite{
		Channel: domain.NotificationChannel{
			ID: "ch-wh-sec", Name: "Signed Webhook", Type: domain.NotificationChannelTypeWebhook, Enabled: true,
			Config: domain.NotificationChannelConfig{WebhookURL: "https://hooks.example.com/signed"},
		},
		Secrets: &domain.NotificationChannelSecrets{WebhookSecret: "wh-hmac-secret"},
	})
	if err != nil || whWithSecret.EncryptedSecret == "" {
		t.Fatalf("Create webhook with secret = (%+v, %v)", whWithSecret, err)
	}
	whCleared, err := repo.UpdateNotificationChannel(ctx, whWithSecret.ID, domain.NotificationChannelWrite{
		Channel: domain.NotificationChannel{
			Name: "Signed Webhook", Type: domain.NotificationChannelTypeWebhook, Enabled: true,
			Config: domain.NotificationChannelConfig{WebhookURL: "https://hooks.example.com/signed"},
		},
		ClearSecret: true,
	})
	if err != nil || whCleared.EncryptedSecret != "" {
		t.Fatalf("Update webhook ClearSecret = (%+v, %v)", whCleared, err)
	}
	emNoSecret, err := repo.CreateNotificationChannel(ctx, domain.NotificationChannelWrite{
		Channel: domain.NotificationChannel{
			ID: "ch-em-plain", Name: "Plain SMTP", Type: domain.NotificationChannelTypeEmail, Enabled: true,
			Config: domain.NotificationChannelConfig{
				SMTPHost: "smtp.example.com", SMTPPort: 25,
				SMTPFrom: "noc@example.com", SMTPTo: []string{"ops@example.com"},
				SMTPTLSMode: domain.SMTPTLSModeNone,
			},
		},
		ClearSecret: true,
	})
	if err != nil || emNoSecret.EncryptedSecret != "" {
		t.Fatalf("Create email without secret = (%+v, %v)", emNoSecret, err)
	}

	em, err := repo.CreateNotificationChannel(ctx, domain.NotificationChannelWrite{
		Channel: domain.NotificationChannel{
			ID: "ch-em-sec", Name: "SMTP Auth", Type: domain.NotificationChannelTypeEmail, Enabled: true,
			Config: domain.NotificationChannelConfig{
				SMTPHost: "smtp.example.com", SMTPPort: 587, SMTPUsername: "noc",
				SMTPFrom: "noc@example.com", SMTPTo: []string{"ops@example.com"},
				SMTPTLSMode: domain.SMTPTLSModeStartTLS,
			},
		},
		Secrets: &domain.NotificationChannelSecrets{SMTPPassword: "smtp-password-1"},
	})
	if err != nil || em.EncryptedSecret == "" {
		t.Fatalf("Create email with secret = (%+v, %v)", em, err)
	}

	// Email with smtp_tls_mode=none rejects keeping existing stored secret.
	if _, err := repo.UpdateNotificationChannel(ctx, em.ID, domain.NotificationChannelWrite{
		Channel: domain.NotificationChannel{
			Name: "SMTP Auth", Type: domain.NotificationChannelTypeEmail, Enabled: true,
			Config: domain.NotificationChannelConfig{
				SMTPHost: "smtp.example.com", SMTPPort: 25,
				SMTPFrom: "noc@example.com", SMTPTo: []string{"ops@example.com"},
				SMTPTLSMode: domain.SMTPTLSModeNone,
			},
		},
	}); err == nil {
		t.Fatal("email tls=none with preserved secret expected error")
	}

	// ClearSecret on email clears encrypted_secret cleanly.
	emCleared, err := repo.UpdateNotificationChannel(ctx, em.ID, domain.NotificationChannelWrite{
		Channel: domain.NotificationChannel{
			Name: "SMTP Relay", Type: domain.NotificationChannelTypeEmail, Enabled: true,
			Config: domain.NotificationChannelConfig{
				SMTPHost: "smtp.example.com", SMTPPort: 25,
				SMTPFrom: "noc@example.com", SMTPTo: []string{"ops@example.com"},
				SMTPTLSMode: domain.SMTPTLSModeNone,
			},
		},
		ClearSecret: true,
	})
	if err != nil || emCleared.EncryptedSecret != "" {
		t.Fatalf("Update email ClearSecret = (%+v, %v)", emCleared, err)
	}
	if row, _ := store.getChannel(em.ID); row.encryptedSecret != "" {
		t.Fatalf("persisted email encrypted_secret not cleared: %q", row.encryptedSecret)
	}

	// Slack create + cache populate + DeleteNotificationChannel invalidates cache.
	slackURL := "https://hooks.slack.com/services/T000/B000/SECRET"
	sl, err := repo.CreateNotificationChannel(ctx, domain.NotificationChannelWrite{
		Channel: domain.NotificationChannel{
			ID: "ch-sl", Name: "NOC Slack", Type: domain.NotificationChannelTypeSlack, Enabled: true,
			Config: domain.NotificationChannelConfig{SlackChannel: "#noc"},
		},
		Secrets: &domain.NotificationChannelSecrets{SlackWebhookURL: slackURL},
	})
	if err != nil {
		t.Fatalf("Create slack error = %v", err)
	}
	decSlack, err := repo.DecryptNotificationChannelSecrets(ctx, sl)
	if err != nil || decSlack.SlackWebhookURL != slackURL {
		t.Fatalf("Decrypt slack = (%+v, %v)", decSlack, err)
	}
	if len(repo.secrets.entries) != 1 {
		t.Fatalf("expected 1 cached slack entry, got %d", len(repo.secrets.entries))
	}
	if err := repo.DeleteNotificationChannel(ctx, sl.ID); err != nil {
		t.Fatalf("Delete slack error = %v", err)
	}
	if len(repo.secrets.entries) != 0 {
		t.Fatalf("DeleteNotificationChannel did not invalidate secret cache: %d remain", len(repo.secrets.entries))
	}
	if err := repo.DeleteNotificationChannel(ctx, "missing"); !errors.Is(err, domain.ErrNotificationChannelNotFound) {
		t.Fatalf("Delete(missing) error = %v, want ErrNotificationChannelNotFound", err)
	}

	// Decrypt guardrails.
	if _, err := repo.DecryptNotificationChannelSecrets(ctx, nil); err == nil {
		t.Fatal("Decrypt(nil) expected error")
	}
	if emptySec, err := repo.DecryptNotificationChannelSecrets(ctx, &domain.NotificationChannel{ID: "x"}); err != nil || !emptySec.IsEmpty() {
		t.Fatalf("Decrypt(empty) = (%+v, %v)", emptySec, err)
	}
	if _, err := repo.DecryptNotificationChannelSecrets(ctx, &domain.NotificationChannel{ID: "x", EncryptedSecret: "not-an-envelope"}); err == nil {
		t.Fatal("Decrypt(non-envelope) expected error")
	}
}

// --- 4. Alert Rules & Built-in Protection ---

func TestMonitoringAlertingRepo_RuleCRUDFiltersAndRBAC(t *testing.T) {
	store, repo := newAlertMemStore(t, nil)
	ctx := context.Background()

	if _, err := repo.CreateAlertRule(ctx, nil); err == nil {
		t.Fatal("CreateAlertRule(nil) expected error")
	}

	// Custom rule forces is_builtin=false, builtin_version=0, and avoids reserved builtin- UID prefix.
	created, err := repo.CreateAlertRule(ctx, &domain.AlertRule{
		Name:                "Builtin CPU High",
		Description:         "100%_edge\\node",
		RuleGroup:           "custom",
		Kind:                domain.AlertRuleKindMetric,
		QueryExpr:           "theia_device_cpu_utilization_percent",
		Condition:           domain.AlertCondition{Operator: domain.AlertConditionOpGT, Threshold: float64Ptr(90)},
		EvalIntervalSeconds: 60,
		Severity:            domain.AlertSeverityCritical,
		Enabled:             true,
		IsBuiltin:           true,
		BuiltinVersion:      7,
		CreatedBy:           strPtr("user-1"),
		UpdatedBy:           strPtr("user-2"),
	})
	if err != nil {
		t.Fatalf("CreateAlertRule() error = %v", err)
	}
	if created.IsBuiltin || created.BuiltinVersion != 0 || strings.HasPrefix(created.UID, "builtin-") {
		t.Fatalf("CreateAlertRule failed to enforce custom flags/UID: %+v", created)
	}
	if created.CreatedByUsername != "alice" || created.UpdatedByUsername != "bob" {
		t.Fatalf("creator/updater usernames mismatch: %+v", created)
	}

	// Duplicate UID maps 23505 -> ErrAlertRuleConflict.
	dup := validCustomMetricRule(created.UID, "Dup Rule")
	if _, err := repo.CreateAlertRule(ctx, dup); !errors.Is(err, domain.ErrAlertRuleConflict) {
		t.Fatalf("duplicate CreateAlertRule error = %v, want ErrAlertRuleConflict", err)
	}

	// Seed a system-restricted built-in rule.
	store.putRule(alertRuleMemRow{
		id: "builtin-sys", uid: "builtin-sys", name: "Theia Down", ruleGroup: "theia_runtime_alerts",
		kind: "metric", queryExpr: "up", isBuiltin: true, builtinVersion: 1,
		enabled: false, requiredPermission: domain.PermissionMonitoringSystemRead,
	})

	// nil AllowedPerms returns all; empty map hides system rule; true entry unlocks it.
	all, err := repo.ListAlertRules(ctx, domain.AlertRuleListFilter{})
	if err != nil || len(all) != 2 || all[0].ID != "builtin-sys" {
		t.Fatalf("ListAlertRules(all) = (%+v, %v)", all, err)
	}
	publicOnly, err := repo.ListAlertRules(ctx, domain.AlertRuleListFilter{AllowedPerms: map[string]bool{}})
	if err != nil || len(publicOnly) != 1 || publicOnly[0].ID != created.ID {
		t.Fatalf("ListAlertRules(empty perms) = (%+v, %v)", publicOnly, err)
	}
	withSys, err := repo.ListAlertRules(ctx, domain.AlertRuleListFilter{AllowedPerms: map[string]bool{
		domain.PermissionMonitoringSystemRead: true,
		domain.PermissionAlertsManage:         false,
	}})
	if err != nil || len(withSys) != 2 {
		t.Fatalf("ListAlertRules(system perm) = (%d, %v)", len(withSys), err)
	}

	// Escaped ILIKE search plus enabled/is_builtin/kind/group filters.
	store.resetTrace()
	enabledTrue := true
	isBuiltinFalse := false
	filtered, err := repo.ListAlertRules(ctx, domain.AlertRuleListFilter{
		Kind:      domain.AlertRuleKindMetric,
		Group:     "custom",
		Enabled:   &enabledTrue,
		IsBuiltin: &isBuiltinFalse,
		Search:    `100%_edge\node`,
	})
	if err != nil || len(filtered) != 1 || filtered[0].ID != created.ID {
		t.Fatalf("ListAlertRules(filtered) = (%+v, %v)", filtered, err)
	}
	if _, ok := findRecordedCall(store.queryCalls, "ESCAPE '\\'"); !ok {
		t.Fatal("ListAlertRules(search) missing ESCAPE '\\'")
	}

	// GetByUID lowercases and trims.
	byUID, err := repo.GetAlertRuleByUID(ctx, "  "+strings.ToUpper(created.UID)+"  ")
	if err != nil || byUID.ID != created.ID {
		t.Fatalf("GetAlertRuleByUID() = (%+v, %v)", byUID, err)
	}
	if _, err := repo.GetAlertRuleByID(ctx, "missing"); !errors.Is(err, domain.ErrAlertRuleNotFound) {
		t.Fatalf("GetAlertRuleByID(missing) = %v", err)
	}
	if _, err := repo.GetAlertRuleByUID(ctx, "missing"); !errors.Is(err, domain.ErrAlertRuleNotFound) {
		t.Fatalf("GetAlertRuleByUID(missing) = %v", err)
	}

	// SetAlertRuleEnabled and UpdateAlertRuleEvalStatus.
	toggled, err := repo.SetAlertRuleEnabled(ctx, created.ID, false, strPtr("user-2"))
	if err != nil || toggled.Enabled || toggled.UpdatedByUsername != "bob" {
		t.Fatalf("SetAlertRuleEnabled() = (%+v, %v)", toggled, err)
	}
	if _, err := repo.SetAlertRuleEnabled(ctx, "missing", true, nil); !errors.Is(err, domain.ErrAlertRuleNotFound) {
		t.Fatalf("SetAlertRuleEnabled(missing) = %v", err)
	}
	evalAt := time.Date(2026, 12, 31, 6, 30, 0, 0, time.UTC)
	if err := repo.UpdateAlertRuleEvalStatus(ctx, created.ID, evalAt, "  vm timeout  "); err != nil {
		t.Fatalf("UpdateAlertRuleEvalStatus() error = %v", err)
	}
	afterEval, _ := repo.GetAlertRuleByID(ctx, created.ID)
	if afterEval.LastEvalAt == nil || !afterEval.LastEvalAt.Equal(evalAt) || afterEval.LastEvalError != "vm timeout" {
		t.Fatalf("UpdateAlertRuleEvalStatus did not persist: %+v", afterEval)
	}
	if err := repo.UpdateAlertRuleEvalStatus(ctx, "missing", evalAt, "err"); !errors.Is(err, domain.ErrAlertRuleNotFound) {
		t.Fatalf("UpdateAlertRuleEvalStatus(missing) = %v", err)
	}

	// Custom rule full update preserves UID when empty.
	updated, err := repo.UpdateAlertRule(ctx, created.ID, &domain.AlertRule{
		UID:                 "  ",
		Name:                "Custom CPU Renamed",
		RuleGroup:           "custom",
		Kind:                domain.AlertRuleKindMetric,
		QueryExpr:           "theia_device_cpu_utilization_percent",
		Condition:           domain.AlertCondition{Operator: domain.AlertConditionOpGTE, Threshold: float64Ptr(95)},
		EvalIntervalSeconds: 30,
		Severity:            domain.AlertSeverityWarning,
		Enabled:             true,
		IsBuiltin:           true,
		BuiltinVersion:      3,
		UpdatedBy:           strPtr("user-1"),
	})
	if err != nil {
		t.Fatalf("UpdateAlertRule(custom) error = %v", err)
	}
	if updated.UID != created.UID || updated.Name != "Custom CPU Renamed" || updated.IsBuiltin || updated.BuiltinVersion != 0 {
		t.Fatalf("UpdateAlertRule(custom) mismatch: %+v", updated)
	}
}

func TestMonitoringAlertingRepo_BuiltinProtectionAndSync(t *testing.T) {
	store, repo := newAlertMemStore(t, nil)
	ctx := context.Background()

	// Seed a custom rule with a colliding UID to verify sync never overwrites it.
	store.putRule(alertRuleMemRow{
		id: "custom-collide", uid: "builtin-collide", name: "User Custom",
		ruleGroup: "custom", kind: "metric", queryExpr: "custom_metric",
		isBuiltin: false, builtinVersion: 0, enabled: true,
	})

	// Reject non-builtin payload before acquiring lock or executing SQL.
	store.resetTrace()
	if err := repo.SyncBuiltinAlertRules(ctx, []domain.AlertRule{
		*validCustomMetricRule("not-builtin", "Oops"),
	}); err == nil {
		t.Fatal("SyncBuiltinAlertRules(non-builtin) expected error")
	}
	if len(store.execCalls) != 0 {
		t.Fatal("SyncBuiltinAlertRules executed SQL despite invalid payload")
	}

	b1 := validBuiltinMetricRule("builtin-device-down", "Device Down v1", 1)
	b1.Condition = domain.AlertCondition{Operator: domain.AlertConditionOpGT, Threshold: float64Ptr(80), ResolveThreshold: float64Ptr(70)}
	b1.DatasourceID = strPtr("ds-vm-1")
	b1.ChannelIDs = []string{"ch-1"}
	b1.Enabled = true

	collide := validBuiltinMetricRule("builtin-collide", "Should Not Overwrite", 5)

	store.resetTrace()
	if err := repo.SyncBuiltinAlertRules(ctx, []domain.AlertRule{b1, collide}); err != nil {
		t.Fatalf("SyncBuiltinAlertRules(initial) error = %v", err)
	}
	wantLock := monitoringAlertRulesBuiltinSyncLockKey()
	if !reflect.DeepEqual(store.advisoryLocks, []int64{wantLock}) {
		t.Fatalf("advisoryLocks = %v, want [%d]", store.advisoryLocks, wantLock)
	}
	if len(store.events) == 0 || store.events[0] != "E:SELECT pg_advisory_xact_lock($1)" {
		t.Fatalf("expected advisory lock as first statement, got %v", store.events)
	}
	if customRow, _ := store.getRule("custom-collide"); customRow.isBuiltin || customRow.name != "User Custom" {
		t.Fatalf("SyncBuiltinAlertRules overwrote custom rule: %+v", customRow)
	}

	// DeleteAlertRule rejects built-in with ErrAlertRuleBuiltinProtected without executing DELETE.
	store.resetTrace()
	if err := repo.DeleteAlertRule(ctx, b1.UID); !errors.Is(err, domain.ErrAlertRuleBuiltinProtected) {
		t.Fatalf("DeleteAlertRule(builtin) = %v, want ErrAlertRuleBuiltinProtected", err)
	}
	if len(store.execCalls) != 0 {
		t.Fatal("DeleteAlertRule(builtin) unexpectedly executed write SQL")
	}
	if err := repo.DeleteAlertRule(ctx, "missing"); !errors.Is(err, domain.ErrAlertRuleNotFound) {
		t.Fatalf("DeleteAlertRule(missing) = %v, want ErrAlertRuleNotFound", err)
	}
	if err := repo.DeleteAlertRule(ctx, "custom-collide"); err != nil {
		t.Fatalf("DeleteAlertRule(custom) error = %v", err)
	}

	// UpdateAlertRule allows tuning mutable fields on built-in rule.
	existing, err := repo.GetAlertRuleByUID(ctx, b1.UID)
	if err != nil {
		t.Fatal(err)
	}
	tuned := *existing
	tuned.Enabled = false
	tuned.ChannelIDs = []string{"ch-ops", "ch-pager"}
	tuned.ForSeconds = 300
	tuned.ResolveForSeconds = 120
	tuned.RepeatIntervalSeconds = 7200
	tuned.Severity = domain.AlertSeverityWarning
	tuned.NotifyOnResolve = false
	tuned.Annotations = map[string]string{"summary": "Custom summary"}
	tuned.Condition.Threshold = float64Ptr(92)
	tuned.Condition.ResolveThreshold = float64Ptr(80)
	tuned.UpdatedBy = strPtr("user-2")

	afterTune, err := repo.UpdateAlertRule(ctx, existing.ID, &tuned)
	if err != nil {
		t.Fatalf("UpdateAlertRule(builtin mutable fields) error = %v", err)
	}
	if afterTune.Enabled ||
		!reflect.DeepEqual(afterTune.ChannelIDs, []string{"ch-ops", "ch-pager"}) ||
		afterTune.ForSeconds != 300 ||
		afterTune.ResolveForSeconds != 120 ||
		afterTune.RepeatIntervalSeconds != 7200 ||
		afterTune.Severity != domain.AlertSeverityWarning ||
		afterTune.NotifyOnResolve ||
		afterTune.Annotations["summary"] != "Custom summary" ||
		afterTune.Condition.Threshold == nil || *afterTune.Condition.Threshold != 92 ||
		afterTune.Condition.ResolveThreshold == nil || *afterTune.Condition.ResolveThreshold != 80 ||
		afterTune.UpdatedByUsername != "bob" {
		t.Fatalf("built-in mutable fields not updated: %+v", afterTune)
	}

	// UpdateAlertRule rejects mutating every immutable field on built-in rule with ErrAlertRuleBuiltinProtected.
	immutableCases := []struct {
		name   string
		mutate func(*domain.AlertRule)
	}{
		{"uid", func(r *domain.AlertRule) { r.UID = "builtin-other" }},
		{"name", func(r *domain.AlertRule) { r.Name = "Renamed Builtin" }},
		{"description", func(r *domain.AlertRule) { r.Description = "Changed description" }},
		{"rule_group", func(r *domain.AlertRule) { r.RuleGroup = "other_group" }},
		{"kind", func(r *domain.AlertRule) { r.Kind = domain.AlertRuleKindLog }},
		{"query_expr", func(r *domain.AlertRule) { r.QueryExpr = "other_metric" }},
		{"datasource_id", func(r *domain.AlertRule) { r.DatasourceID = strPtr("ds-other") }},
		{"eval_interval_seconds", func(r *domain.AlertRule) { r.EvalIntervalSeconds = 120 }},
		{"labels", func(r *domain.AlertRule) { r.Labels = map[string]string{"team": "other"} }},
		{"required_permission", func(r *domain.AlertRule) { r.RequiredPermission = domain.PermissionMonitoringSystemRead }},
		{"condition.operator", func(r *domain.AlertRule) { r.Condition.Operator = domain.AlertConditionOpLT }},
	}
	for _, tc := range immutableCases {
		store.resetTrace()
		bad := *afterTune
		tc.mutate(&bad)
		if _, err := repo.UpdateAlertRule(ctx, existing.ID, &bad); !errors.Is(err, domain.ErrAlertRuleBuiltinProtected) {
			t.Fatalf("mutating immutable %s: got %v, want ErrAlertRuleBuiltinProtected", tc.name, err)
		}
		if len(store.execCalls) != 0 {
			t.Fatalf("mutating immutable %s unexpectedly executed SQL", tc.name)
		}
	}

	// SyncBuiltinAlertRules with same version is a no-op.
	if err := repo.SyncBuiltinAlertRules(ctx, []domain.AlertRule{
		validBuiltinMetricRule("builtin-device-down", "Same Version Should Not Write", 1),
	}); err != nil {
		t.Fatal(err)
	}
	afterSame, _ := repo.GetAlertRuleByUID(ctx, b1.UID)
	if afterSame.Name != "Device Down v1" || afterSame.BuiltinVersion != 1 {
		t.Fatalf("same builtin_version overwrote row: %+v", afterSame)
	}

	// SyncBuiltinAlertRules with higher version upgrades definition while preserving operator
	// enabled, channel_ids_json, and datasource_id.
	b2 := validBuiltinMetricRule("builtin-device-down", "Device Down v2", 2)
	b2.QueryExpr = "theia_device_up_v2"
	b2.Enabled = true
	b2.ChannelIDs = []string{"ch-should-not-overwrite"}
	b2.DatasourceID = strPtr("ds-should-not-overwrite")
	b2.Severity = domain.AlertSeverityInfo
	if err := repo.SyncBuiltinAlertRules(ctx, []domain.AlertRule{b2}); err != nil {
		t.Fatalf("SyncBuiltinAlertRules(upgrade) error = %v", err)
	}
	upgraded, _ := repo.GetAlertRuleByUID(ctx, b1.UID)
	if upgraded.Name != "Device Down v2" || upgraded.QueryExpr != "theia_device_up_v2" || upgraded.BuiltinVersion != 2 || upgraded.Severity != domain.AlertSeverityInfo {
		t.Fatalf("higher builtin_version did not upgrade definition: %+v", upgraded)
	}
	if upgraded.Enabled != false {
		t.Fatalf("SyncBuiltinAlertRules overwrote operator enabled flag: got %v, want false", upgraded.Enabled)
	}
	if !reflect.DeepEqual(upgraded.ChannelIDs, []string{"ch-ops", "ch-pager"}) {
		t.Fatalf("SyncBuiltinAlertRules overwrote operator channel_ids: got %v", upgraded.ChannelIDs)
	}
	if upgraded.DatasourceID == nil || *upgraded.DatasourceID != "ds-vm-1" {
		t.Fatalf("SyncBuiltinAlertRules overwrote operator datasource_id: got %v, want ds-vm-1", upgraded.DatasourceID)
	}
}

// --- 5. Silences, Alert Instances, and Alert History ---

func TestMonitoringAlertingRepo_Silences(t *testing.T) {
	store, repo := newAlertMemStore(t, nil)
	ctx := context.Background()

	store.putRule(alertRuleMemRow{
		id: "rule-1", uid: "cpu-high", name: "CPU High", ruleGroup: "custom", kind: "metric", queryExpr: "cpu",
	})

	if _, err := repo.CreateAlertSilence(ctx, nil); err == nil {
		t.Fatal("CreateAlertSilence(nil) expected error")
	}

	now := time.Now().UTC()
	active, err := repo.CreateAlertSilence(ctx, &domain.AlertSilence{
		ID:        "sil-active",
		Comment:   "Active maintenance",
		RuleID:    strPtr("rule-1"),
		DeviceID:  strPtr("dev-1"),
		AreaID:    strPtr("area-1"),
		Matchers:  []domain.AlertLabelMatcher{{Name: "severity", Operator: domain.AlertMatcherOpEQ, Value: "warning"}},
		StartsAt:  now.Add(-10 * time.Minute),
		EndsAt:    now.Add(1 * time.Hour),
		CreatedBy: strPtr("user-1"),
	})
	if err != nil {
		t.Fatalf("CreateAlertSilence(active) error = %v", err)
	}
	if !active.Active || active.RuleName != "CPU High" || active.DeviceHostname != "core-rtr-01" || active.AreaName != "POP North" || active.CreatedByUsername != "alice" {
		t.Fatalf("active silence joins/status mismatch: %+v", active)
	}

	future, err := repo.CreateAlertSilence(ctx, &domain.AlertSilence{
		ID:       "sil-future",
		Comment:  "Upcoming window",
		DeviceID: strPtr("dev-2"),
		StartsAt: now.Add(30 * time.Minute),
		EndsAt:   now.Add(2 * time.Hour),
	})
	if err != nil || future.Active {
		t.Fatalf("CreateAlertSilence(future) = (%+v, %v)", future, err)
	}

	ended, err := repo.CreateAlertSilence(ctx, &domain.AlertSilence{
		ID:       "sil-ended",
		Comment:  "Past window",
		RuleID:   strPtr("rule-1"),
		StartsAt: now.Add(-2 * time.Hour),
		EndsAt:   now.Add(-1 * time.Hour),
	})
	if err != nil || ended.Active {
		t.Fatalf("CreateAlertSilence(ended) = (%+v, %v)", ended, err)
	}

	// Default list (IncludeExpired=false, ActiveOnly=false): active + future.
	nonExpired, err := repo.ListAlertSilences(ctx, domain.AlertSilenceListFilter{})
	if err != nil || len(nonExpired) != 2 {
		t.Fatalf("ListAlertSilences(default) = (%d, %v), want 2", len(nonExpired), err)
	}
	// ActiveOnly: only active.
	onlyActive, err := repo.ListAlertSilences(ctx, domain.AlertSilenceListFilter{ActiveOnly: true})
	if err != nil || len(onlyActive) != 1 || onlyActive[0].ID != "sil-active" {
		t.Fatalf("ListAlertSilences(ActiveOnly) = (%+v, %v)", onlyActive, err)
	}
	// IncludeExpired: all 3.
	all, err := repo.ListAlertSilences(ctx, domain.AlertSilenceListFilter{IncludeExpired: true})
	if err != nil || len(all) != 3 {
		t.Fatalf("ListAlertSilences(IncludeExpired) = (%d, %v), want 3", len(all), err)
	}
	// Scoped filters.
	byScope, err := repo.ListAlertSilences(ctx, domain.AlertSilenceListFilter{
		IncludeExpired: true, RuleID: "rule-1", DeviceID: "dev-1", AreaID: "area-1",
	})
	if err != nil || len(byScope) != 1 || byScope[0].ID != "sil-active" {
		t.Fatalf("ListAlertSilences(scoped) = (%+v, %v)", byScope, err)
	}

	// ListActiveAlertSilences honors explicit timestamp.
	atFuture, err := repo.ListActiveAlertSilences(ctx, now.Add(45*time.Minute))
	if err != nil || len(atFuture) != 2 {
		t.Fatalf("ListActiveAlertSilences(future) = (%d, %v), want 2", len(atFuture), err)
	}

	// ExpireAlertSilence sets expired_at idempotently via COALESCE.
	firstExpire := now.Truncate(time.Second)
	expired, err := repo.ExpireAlertSilence(ctx, "sil-active", firstExpire)
	if err != nil || expired.ExpiredAt == nil || !expired.ExpiredAt.Equal(firstExpire) || expired.Active {
		t.Fatalf("ExpireAlertSilence() = (%+v, %v)", expired, err)
	}
	expiredAgain, err := repo.ExpireAlertSilence(ctx, "sil-active", firstExpire.Add(10*time.Minute))
	if err != nil || expiredAgain.ExpiredAt == nil || !expiredAgain.ExpiredAt.Equal(firstExpire) {
		t.Fatalf("second ExpireAlertSilence overwrote expired_at: %+v", expiredAgain)
	}
	if _, err := repo.ExpireAlertSilence(ctx, "missing", now); !errors.Is(err, domain.ErrAlertSilenceNotFound) {
		t.Fatalf("ExpireAlertSilence(missing) = %v", err)
	}

	// After expiring sil-active, ActiveOnly is empty.
	afterExpireActive, err := repo.ListAlertSilences(ctx, domain.AlertSilenceListFilter{ActiveOnly: true})
	if err != nil || len(afterExpireActive) != 0 {
		t.Fatalf("expected 0 active silences after expire, got %d (err=%v)", len(afterExpireActive), err)
	}

	if _, err := repo.GetAlertSilenceByID(ctx, "missing"); !errors.Is(err, domain.ErrAlertSilenceNotFound) {
		t.Fatalf("GetAlertSilenceByID(missing) = %v", err)
	}
	if err := repo.DeleteAlertSilence(ctx, "sil-ended"); err != nil {
		t.Fatalf("DeleteAlertSilence() error = %v", err)
	}
	if err := repo.DeleteAlertSilence(ctx, "missing"); !errors.Is(err, domain.ErrAlertSilenceNotFound) {
		t.Fatalf("DeleteAlertSilence(missing) = %v", err)
	}
}

func TestMonitoringAlertingRepo_AlertInstances(t *testing.T) {
	store, repo := newAlertMemStore(t, nil)
	ctx := context.Background()

	store.putRule(alertRuleMemRow{
		id: "rule-pub", uid: "cpu-high", name: "CPU High", ruleGroup: "device", kind: "metric", queryExpr: "cpu",
	})
	store.putRule(alertRuleMemRow{
		id: "rule-sys", uid: "builtin-sys", name: "Theia Down", ruleGroup: "runtime", kind: "metric", queryExpr: "up",
		isBuiltin: true, builtinVersion: 1, requiredPermission: domain.PermissionMonitoringSystemRead,
	})

	if _, err := repo.UpsertAlertInstance(ctx, nil); err == nil {
		t.Fatal("UpsertAlertInstance(nil) expected error")
	}
	if _, err := repo.UpsertAlertInstance(ctx, &domain.AlertInstance{RuleID: "rule-pub"}); err == nil {
		t.Fatal("UpsertAlertInstance(empty fingerprint) expected error")
	}

	baseTime := time.Date(2026, 12, 31, 6, 0, 0, 0, time.UTC)
	pendingAt := baseTime.Add(-2 * time.Minute)
	firingAt := baseTime.Add(-1 * time.Minute)

	inst, err := repo.UpsertAlertInstance(ctx, &domain.AlertInstance{
		RuleID:       "rule-pub",
		Fingerprint:  "fp-1",
		State:        domain.AlertInstanceStatePending,
		Severity:     domain.AlertSeverityWarning,
		DeviceID:     strPtr("dev-1"),
		Summary:      "CPU 90%_core\\1",
		Labels:       map[string]string{"hostname": "core-rtr-01"},
		Annotations:  map[string]string{"description": "Sustained CPU spike"},
		Value:        float64Ptr(90.5),
		PendingSince: &pendingAt,
		LastEvalAt:   baseTime,
	})
	if err != nil {
		t.Fatalf("UpsertAlertInstance(insert) error = %v", err)
	}
	if inst.Hostname != "core-rtr-01" || inst.Description != "Sustained CPU spike" || inst.RuleName != "CPU High" {
		t.Fatalf("UpsertAlertInstance(insert) join/mapping mismatch: %+v", inst)
	}

	// Upserting same (rule_id, fingerprint) updates in place.
	instUpd, err := repo.UpsertAlertInstance(ctx, &domain.AlertInstance{
		RuleID:       "rule-pub",
		Fingerprint:  "fp-1",
		State:        domain.AlertInstanceStateFiring,
		Severity:     domain.AlertSeverityCritical,
		DeviceID:     strPtr("dev-1"),
		Summary:      "CPU 97%_core\\1",
		Value:        float64Ptr(97.2),
		PendingSince: &pendingAt,
		FiringSince:  &firingAt,
		LastEvalAt:   baseTime.Add(time.Minute),
		Silenced:     true,
	})
	if err != nil || instUpd.ID != inst.ID || instUpd.State != domain.AlertInstanceStateFiring || !instUpd.Silenced {
		t.Fatalf("UpsertAlertInstance(update) = (%+v, %v)", instUpd, err)
	}

	// MarkAlertInstanceNotified updates last_notified_at.
	notifiedAt := baseTime.Add(2 * time.Minute)
	if err := repo.MarkAlertInstanceNotified(ctx, "rule-pub", "fp-1", notifiedAt); err != nil {
		t.Fatalf("MarkAlertInstanceNotified() error = %v", err)
	}
	byRule, err := repo.ListAlertInstancesByRule(ctx, "rule-pub")
	if err != nil || len(byRule) != 1 || byRule[0].LastNotifiedAt == nil || !byRule[0].LastNotifiedAt.Equal(notifiedAt) {
		t.Fatalf("ListAlertInstancesByRule after notify = (%+v, %v)", byRule, err)
	}

	// Insert system instance and stale/fresh resolved instances for filtering & cleanup tests.
	staleResolved := baseTime.Add(-48 * time.Hour)
	freshResolved := baseTime.Add(-30 * time.Minute)
	if _, err := repo.UpsertAlertInstance(ctx, &domain.AlertInstance{
		RuleID: "rule-sys", Fingerprint: "fp-sys", State: domain.AlertInstanceStateFiring,
		Severity: domain.AlertSeverityCritical, Summary: "Runtime down", LastEvalAt: baseTime,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.UpsertAlertInstance(ctx, &domain.AlertInstance{
		RuleID: "rule-pub", Fingerprint: "fp-stale", State: domain.AlertInstanceStateResolved,
		Severity: domain.AlertSeverityWarning, Summary: "Old resolved", ResolvedAt: &staleResolved, LastEvalAt: baseTime,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.UpsertAlertInstance(ctx, &domain.AlertInstance{
		RuleID: "rule-pub", Fingerprint: "fp-fresh", State: domain.AlertInstanceStateResolved,
		Severity: domain.AlertSeverityWarning, Summary: "Fresh resolved", ResolvedAt: &freshResolved, LastEvalAt: baseTime,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.UpsertAlertInstance(ctx, &domain.AlertInstance{
		RuleID: "rule-pub", Fingerprint: "fp-nil-resolved", State: domain.AlertInstanceStateResolved,
		Severity: domain.AlertSeverityWarning, Summary: "Nil resolved_at", LastEvalAt: baseTime,
	}); err != nil {
		t.Fatal(err)
	}

	// RBAC + state + silenced + escaped search filtering.
	silencedTrue := true
	filtered, err := repo.ListAlertInstances(ctx, domain.AlertInstanceListFilter{
		States:       []domain.AlertInstanceState{domain.AlertInstanceStateFiring},
		Severity:     domain.AlertSeverityCritical,
		DeviceID:     "dev-1",
		Silenced:     &silencedTrue,
		Search:       `97%_core\1`,
		AllowedPerms: map[string]bool{},
	})
	if err != nil || len(filtered) != 1 || filtered[0].Fingerprint != "fp-1" {
		t.Fatalf("ListAlertInstances(filtered) = (%+v, %v)", filtered, err)
	}
	publicFiring, err := repo.ListAlertInstances(ctx, domain.AlertInstanceListFilter{
		States:       []domain.AlertInstanceState{domain.AlertInstanceStateFiring},
		AllowedPerms: map[string]bool{},
	})
	if err != nil || len(publicFiring) != 1 || publicFiring[0].RuleID != "rule-pub" {
		t.Fatalf("ListAlertInstances(public RBAC) = (%+v, %v)", publicFiring, err)
	}

	// DeleteStaleResolvedAlertInstances removes only fp-stale.
	deletedStale, err := repo.DeleteStaleResolvedAlertInstances(ctx, baseTime.Add(-24*time.Hour))
	if err != nil || deletedStale != 1 {
		t.Fatalf("DeleteStaleResolvedAlertInstances() = (%d, %v), want (1, nil)", deletedStale, err)
	}
	remaining, err := repo.ListAlertInstancesByRule(ctx, "rule-pub")
	if err != nil || len(remaining) != 3 {
		t.Fatalf("expected 3 remaining rule-pub instances, got %d (err=%v)", len(remaining), err)
	}

	// DeleteAlertInstance removes only target fingerprint.
	if err := repo.DeleteAlertInstance(ctx, "rule-pub", "fp-fresh"); err != nil {
		t.Fatalf("DeleteAlertInstance() error = %v", err)
	}
	remaining, err = repo.ListAlertInstancesByRule(ctx, "rule-pub")
	if err != nil || len(remaining) != 2 {
		t.Fatalf("expected 2 remaining rule-pub instances after delete, got %d", len(remaining))
	}
}

func TestMonitoringAlertingRepo_AlertHistoryRBACPaginationAndPrune(t *testing.T) {
	store, repo := newAlertMemStore(t, nil)
	ctx := context.Background()

	store.putRule(alertRuleMemRow{
		id: "rule-pub", uid: "cpu-high", name: "CPU High", ruleGroup: "device", kind: "metric", queryExpr: "cpu",
	})
	store.putRule(alertRuleMemRow{
		id: "rule-sys", uid: "builtin-sys", name: "Theia Down", ruleGroup: "runtime", kind: "metric", queryExpr: "up",
		isBuiltin: true, builtinVersion: 1, requiredPermission: domain.PermissionMonitoringSystemRead,
	})

	if err := repo.AppendAlertHistory(ctx, nil); err == nil {
		t.Fatal("AppendAlertHistory(nil) expected error")
	}

	now := time.Date(2026, 12, 31, 6, 0, 0, 0, time.UTC)
	cutoff90d := now.Add(-90 * 24 * time.Hour)

	events := []*domain.AlertHistoryEvent{
		{
			ID: "h-old-91d", RuleID: strPtr("rule-pub"), RuleUID: "cpu-high", RuleName: "CPU High",
			Fingerprint: "fp-1", EventType: domain.AlertHistoryEventFiring, State: "firing",
			Severity: domain.AlertSeverityWarning, DeviceID: strPtr("dev-1"), Summary: "Old 91d",
			CreatedAt: cutoff90d.Add(-24 * time.Hour),
		},
		{
			ID: "h-edge-90d", RuleID: strPtr("rule-pub"), RuleUID: "cpu-high", RuleName: "CPU High",
			Fingerprint: "fp-1", EventType: domain.AlertHistoryEventResolved, PreviousState: "firing", State: "resolved",
			Severity: domain.AlertSeverityWarning, DeviceID: strPtr("dev-1"), Summary: "Exact 90d boundary",
			CreatedAt: cutoff90d,
		},
		{
			ID: "h-pub-sent", RuleID: strPtr("rule-pub"), RuleUID: "cpu-high", RuleName: "CPU High",
			Fingerprint: "fp-2", EventType: domain.AlertHistoryEventNotificationSent, State: "firing",
			Severity: domain.AlertSeverityCritical, DeviceID: strPtr("dev-2"), Summary: "Sent 100%_core",
			Value: float64Ptr(98.1), Labels: map[string]string{"env": "prod"},
			Details:   map[string]any{"channel": "NOC Telegram"},
			CreatedAt: now.Add(-2 * time.Hour),
		},
		{
			ID: "h-sys-secret", RuleID: strPtr("rule-sys"), RuleUID: "builtin-sys", RuleName: "Theia Down",
			Fingerprint: "fp-sys", EventType: domain.AlertHistoryEventFiring, State: "firing",
			Severity: domain.AlertSeverityCritical, Summary: "Internal runtime down",
			CreatedAt: now.Add(-1 * time.Hour),
		},
		{
			ID: "h-orphan", RuleID: nil, RuleUID: "deleted-rule", RuleName: "Deleted Rule",
			Fingerprint: "fp-old", EventType: domain.AlertHistoryEventNotificationFailed, State: "firing",
			Severity: domain.AlertSeverityInfo, Summary: "Orphaned event",
			CreatedAt: now.Add(-30 * time.Minute),
		},
	}
	for _, ev := range events {
		if err := repo.AppendAlertHistory(ctx, ev); err != nil {
			t.Fatalf("AppendAlertHistory(%s) error = %v", ev.ID, err)
		}
	}

	// Default limit (50) and negative offset clamped to 0.
	allPage, err := repo.ListAlertHistory(ctx, domain.AlertHistoryListFilter{Limit: 0, Offset: -5})
	if err != nil {
		t.Fatalf("ListAlertHistory(defaults) error = %v", err)
	}
	if allPage.Limit != defaultAlertHistoryListLimit || allPage.Offset != 0 || allPage.Total != 5 || len(allPage.Items) != 5 {
		t.Fatalf("default page mismatch: %+v", allPage)
	}
	if allPage.Items[0].ID != "h-orphan" || allPage.Items[4].ID != "h-old-91d" {
		t.Fatalf("unexpected history ordering: first=%s last=%s", allPage.Items[0].ID, allPage.Items[4].ID)
	}

	// Max limit clamped to 500.
	clampedPage, err := repo.ListAlertHistory(ctx, domain.AlertHistoryListFilter{Limit: 5000})
	if err != nil || clampedPage.Limit != maxAlertHistoryListLimit {
		t.Fatalf("limit clamp mismatch: page=%+v err=%v", clampedPage, err)
	}

	// RBAC: empty AllowedPerms hides h-sys-secret while keeping public and orphaned events.
	publicPage, err := repo.ListAlertHistory(ctx, domain.AlertHistoryListFilter{
		AllowedPerms: map[string]bool{},
		Limit:        2,
		Offset:       1,
	})
	if err != nil {
		t.Fatalf("ListAlertHistory(public RBAC) error = %v", err)
	}
	if publicPage.Total != 4 || len(publicPage.Items) != 2 || publicPage.Items[0].ID != "h-pub-sent" || publicPage.Items[1].ID != "h-edge-90d" {
		t.Fatalf("RBAC pagination mismatch: total=%d items=%+v", publicPage.Total, publicPage.Items)
	}
	if publicPage.Items[0].Hostname != "edge-sw-02" || publicPage.Items[0].Details["channel"] != "NOC Telegram" {
		t.Fatalf("history join/details mismatch: %+v", publicPage.Items[0])
	}

	// With monitoring:system:read, h-sys-secret is visible.
	sysPage, err := repo.ListAlertHistory(ctx, domain.AlertHistoryListFilter{
		AllowedPerms: map[string]bool{domain.PermissionMonitoringSystemRead: true},
		RuleID:       "rule-sys",
	})
	if err != nil || sysPage.Total != 1 || sysPage.Items[0].ID != "h-sys-secret" {
		t.Fatalf("ListAlertHistory(system perm) = (%+v, %v)", sysPage, err)
	}

	// Time window, event_type, severity, device_id, and escaped ILIKE search filters.
	since := now.Add(-3 * time.Hour)
	until := now.Add(-1 * time.Hour)
	store.resetTrace()
	searchPage, err := repo.ListAlertHistory(ctx, domain.AlertHistoryListFilter{
		DeviceID:  "dev-2",
		EventType: domain.AlertHistoryEventNotificationSent,
		Severity:  domain.AlertSeverityCritical,
		Since:     &since,
		Until:     &until,
		Search:    "100%_core",
	})
	if err != nil || searchPage.Total != 1 || searchPage.Items[0].ID != "h-pub-sent" {
		t.Fatalf("ListAlertHistory(filtered) = (%+v, %v)", searchPage, err)
	}
	if _, ok := findRecordedCall(store.queryCalls, "ESCAPE '\\'"); !ok {
		t.Fatal("ListAlertHistory(search) missing ESCAPE '\\'")
	}

	// PruneAlertHistory deletes strictly older than 90d cutoff, keeping exact boundary.
	pruned, err := repo.PruneAlertHistory(ctx, cutoff90d)
	if err != nil || pruned != 1 {
		t.Fatalf("PruneAlertHistory(90d) = (%d, %v), want (1, nil)", pruned, err)
	}
	afterPrune, err := repo.ListAlertHistory(ctx, domain.AlertHistoryListFilter{})
	if err != nil || afterPrune.Total != 4 {
		t.Fatalf("expected 4 remaining history events after 90d prune, got %d (err=%v)", afterPrune.Total, err)
	}
	if afterPrune.Items[len(afterPrune.Items)-1].ID != "h-edge-90d" {
		t.Fatalf("expected exact 90d boundary row preserved, got %s", afterPrune.Items[len(afterPrune.Items)-1].ID)
	}
}

func TestMonitoringAlertingRepo_ChannelUpdateSecretNormalizationGuards(t *testing.T) {
	keyring := mustTestKeyring(t, "kid-alert", map[string]string{
		"kid-alert": "monitoring-alerting-channel-secret-key",
	})
	_, repo := newAlertMemStore(t, keyring)
	ctx := context.Background()

	wh, err := repo.CreateNotificationChannel(ctx, domain.NotificationChannelWrite{
		Channel: domain.NotificationChannel{
			ID: "ch-wh-sec", Name: "Ops Webhook", Type: domain.NotificationChannelTypeWebhook, Enabled: true,
			Config: domain.NotificationChannelConfig{WebhookURL: "https://hooks.example.com/alerts"},
		},
		Secrets: &domain.NotificationChannelSecrets{WebhookAuthHeader: "Bearer original-secret"},
	})
	if err != nil {
		t.Fatalf("CreateNotificationChannel(webhook) error = %v", err)
	}
	if wh.EncryptedSecret == "" {
		t.Fatal("expected non-empty EncryptedSecret")
	}

	// clear_secret=true combined with non-empty secrets must be rejected.
	if _, err := repo.UpdateNotificationChannel(ctx, wh.ID, domain.NotificationChannelWrite{
		Channel:     domain.NotificationChannel{Name: "Ops Webhook", Type: domain.NotificationChannelTypeWebhook, Enabled: true, Config: wh.Config},
		Secrets:     &domain.NotificationChannelSecrets{WebhookAuthHeader: "Bearer new"},
		ClearSecret: true,
	}); err == nil {
		t.Fatal("UpdateNotificationChannel(clear_secret + non-empty secrets) expected error")
	}

	// Whitespace-only secret on webhook must be rejected (never silently wiping or bypassing).
	if _, err := repo.UpdateNotificationChannel(ctx, wh.ID, domain.NotificationChannelWrite{
		Channel: domain.NotificationChannel{Name: "Ops Webhook", Type: domain.NotificationChannelTypeWebhook, Enabled: true, Config: wh.Config},
		Secrets: &domain.NotificationChannelSecrets{WebhookAuthHeader: "   "},
	}); err == nil {
		t.Fatal("UpdateNotificationChannel(whitespace-only webhook secret) expected error")
	}

	// Cross-type secret field on webhook must be rejected (never silently wiping or bypassing).
	if _, err := repo.UpdateNotificationChannel(ctx, wh.ID, domain.NotificationChannelWrite{
		Channel: domain.NotificationChannel{Name: "Ops Webhook", Type: domain.NotificationChannelTypeWebhook, Enabled: true, Config: wh.Config},
		Secrets: &domain.NotificationChannelSecrets{SMTPPassword: "unrelated-smtp-pass"},
	}); err == nil {
		t.Fatal("UpdateNotificationChannel(cross-type secret on webhook) expected error")
	}

	// Non-nil empty NotificationChannelSecrets{} preserves existing ciphertext without wiping.
	preserved, err := repo.UpdateNotificationChannel(ctx, wh.ID, domain.NotificationChannelWrite{
		Channel: domain.NotificationChannel{Name: "Ops Webhook Updated", Type: domain.NotificationChannelTypeWebhook, Enabled: true, Config: wh.Config},
		Secrets: &domain.NotificationChannelSecrets{},
	})
	if err != nil {
		t.Fatalf("UpdateNotificationChannel(empty secrets struct) error = %v", err)
	}
	if preserved.EncryptedSecret != wh.EncryptedSecret {
		t.Fatalf("UpdateNotificationChannel(empty secrets struct) altered ciphertext: got %q want %q", preserved.EncryptedSecret, wh.EncryptedSecret)
	}
}

func TestMonitoringAlertingRepo_AlertHistoryPostDeletionRBAC(t *testing.T) {
	store, repo := newAlertMemStore(t, nil)
	ctx := context.Background()

	// Create a custom system-scoped rule, append history, then delete the rule (rule_id becomes NULL).
	sysRule, err := repo.CreateAlertRule(ctx, &domain.AlertRule{
		ID:                 "rule-custom-sys",
		UID:                "custom-sys-log-rule",
		Name:               "Custom Backend Log Rule",
		RuleGroup:          "custom",
		Kind:               domain.AlertRuleKindLog,
		Condition:          domain.AlertCondition{Operator: domain.AlertConditionOpGT, Threshold: float64Ptr(1), LogSourceType: "theia_backend", LogSeverities: []string{"error"}},
		Severity:           domain.AlertSeverityCritical,
		RequiredPermission: domain.PermissionMonitoringSystemRead,
		Enabled:            true,
	})
	if err != nil {
		t.Fatalf("CreateAlertRule(system) error = %v", err)
	}

	now := time.Date(2026, 12, 31, 7, 0, 0, 0, time.UTC)
	if err := repo.AppendAlertHistory(ctx, &domain.AlertHistoryEvent{
		ID: "h-sys-deleted-rule", RuleID: strPtr(sysRule.ID), RuleUID: sysRule.UID, RuleName: sysRule.Name,
		Fingerprint: "fp-del-1", EventType: domain.AlertHistoryEventFiring, State: "firing",
		Severity: domain.AlertSeverityCritical, Summary: "Sensitive backend error",
		CreatedAt: now.Add(-2 * time.Minute),
	}); err != nil {
		t.Fatalf("AppendAlertHistory(before delete) error = %v", err)
	}
	if err := repo.DeleteAlertRule(ctx, sysRule.ID); err != nil {
		t.Fatalf("DeleteAlertRule(system custom) error = %v", err)
	}

	// Also test a direct history row with rule_id = NULL and explicit required_permission = 'monitoring:system:read'.
	if err := repo.AppendAlertHistory(ctx, &domain.AlertHistoryEvent{
		ID: "h-null-rule-sys", RuleID: nil, RuleUID: "orphaned-sys", RuleName: "Orphaned Sys",
		RequiredPermission: domain.PermissionMonitoringSystemRead,
		Fingerprint:        "fp-del-2", EventType: domain.AlertHistoryEventResolved, State: "resolved",
		Severity: domain.AlertSeverityWarning, Summary: "Orphaned system event",
		CreatedAt: now.Add(-1 * time.Minute),
	}); err != nil {
		t.Fatalf("AppendAlertHistory(null rule_id) error = %v", err)
	}

	// Public history row with rule_id = NULL remains visible.
	if err := repo.AppendAlertHistory(ctx, &domain.AlertHistoryEvent{
		ID: "h-null-rule-pub", RuleID: nil, RuleUID: "orphaned-pub", RuleName: "Orphaned Pub",
		Fingerprint: "fp-del-3", EventType: domain.AlertHistoryEventResolved, State: "resolved",
		Severity: domain.AlertSeverityInfo, Summary: "Orphaned public event",
		CreatedAt: now,
	}); err != nil {
		t.Fatalf("AppendAlertHistory(null rule_id public) error = %v", err)
	}

	// Verify the deleted rule's history row truly has rule_id == nil in storage.
	for _, row := range store.history {
		if row.id == "h-sys-deleted-rule" && row.ruleID != nil {
			t.Fatalf("expected rule_id=nil after rule deletion, got %v", row.ruleID)
		}
	}

	// Caller without monitoring:system:read must NOT see either system-gated row.
	publicPage, err := repo.ListAlertHistory(ctx, domain.AlertHistoryListFilter{
		AllowedPerms: map[string]bool{},
	})
	if err != nil {
		t.Fatalf("ListAlertHistory(no system perm) error = %v", err)
	}
	if publicPage.Total != 1 || len(publicPage.Items) != 1 || publicPage.Items[0].ID != "h-null-rule-pub" {
		t.Fatalf("post-deletion RBAC leak: got total=%d items=%+v", publicPage.Total, publicPage.Items)
	}

	// Caller with monitoring:system:read sees all 3 rows.
	sysPage, err := repo.ListAlertHistory(ctx, domain.AlertHistoryListFilter{
		AllowedPerms: map[string]bool{domain.PermissionMonitoringSystemRead: true},
	})
	if err != nil {
		t.Fatalf("ListAlertHistory(with system perm) error = %v", err)
	}
	if sysPage.Total != 3 || len(sysPage.Items) != 3 {
		t.Fatalf("ListAlertHistory(with system perm) got total=%d len=%d, want 3", sysPage.Total, len(sysPage.Items))
	}
}

func TestMonitoringAlertingRepo_ForeignKeyViolationsMapToErrAlertReferenceNotFound(t *testing.T) {
	store, repo := newAlertMemStore(t, nil)
	ctx := context.Background()

	store.fkErrorIDs["missing-ds"] = true
	store.fkErrorIDs["missing-dev"] = true

	// CreateAlertRule with nonexistent datasource_id -> ErrAlertReferenceNotFound.
	badCreate := validCustomMetricRule("fk-create", "FK Create")
	badCreate.DatasourceID = strPtr("missing-ds")
	if _, err := repo.CreateAlertRule(ctx, badCreate); !errors.Is(err, domain.ErrAlertReferenceNotFound) {
		t.Fatalf("CreateAlertRule(23503) error = %v, want ErrAlertReferenceNotFound", err)
	}

	// UpdateAlertRule with nonexistent datasource_id -> ErrAlertReferenceNotFound.
	created, err := repo.CreateAlertRule(ctx, validCustomMetricRule("fk-update", "FK Update"))
	if err != nil {
		t.Fatalf("CreateAlertRule(valid) error = %v", err)
	}
	badUpdate := *created
	badUpdate.DatasourceID = strPtr("missing-ds")
	if _, err := repo.UpdateAlertRule(ctx, created.ID, &badUpdate); !errors.Is(err, domain.ErrAlertReferenceNotFound) {
		t.Fatalf("UpdateAlertRule(23503) error = %v, want ErrAlertReferenceNotFound", err)
	}

	// CreateAlertSilence with nonexistent device_id -> ErrAlertReferenceNotFound.
	now := time.Now().UTC()
	if _, err := repo.CreateAlertSilence(ctx, &domain.AlertSilence{
		Comment:  "Missing device",
		DeviceID: strPtr("missing-dev"),
		StartsAt: now,
		EndsAt:   now.Add(time.Hour),
	}); !errors.Is(err, domain.ErrAlertReferenceNotFound) {
		t.Fatalf("CreateAlertSilence(23503) error = %v, want ErrAlertReferenceNotFound", err)
	}
}

func TestMigrateMonitoringNotificationChannelSecrets_KeyRotation(t *testing.T) {
	oldKeyring := mustTestKeyring(t, "kid-old", map[string]string{
		"kid-old": "old-channel-rotation-secret",
	})
	newKeyring := mustTestKeyring(t, "kid-new", map[string]string{
		"kid-old": "old-channel-rotation-secret",
		"kid-new": "new-channel-rotation-secret",
	})

	payloadJSON := `{"webhook_auth_header":"Bearer rotated-webhook-token"}`
	oldEnvelope, err := oldKeyring.EncryptString(payloadJSON)
	if err != nil {
		t.Fatalf("EncryptString(old) failed: %v", err)
	}
	activeEnvelope, err := newKeyring.EncryptString(`{"telegram_bot_token":"123456:already-active-token-123456"}`)
	if err != nil {
		t.Fatalf("EncryptString(new) failed: %v", err)
	}

	store, _ := newAlertMemStore(t, newKeyring)
	store.putChannel(alertChannelMemRow{
		id: "ch-old", name: "Old Webhook", channelType: string(domain.NotificationChannelTypeWebhook),
		enabled: true, encryptedSecret: oldEnvelope,
	})
	store.putChannel(alertChannelMemRow{
		id: "ch-active", name: "Active Telegram", channelType: string(domain.NotificationChannelTypeTelegram),
		enabled: true, encryptedSecret: activeEnvelope,
	})
	store.putChannel(alertChannelMemRow{
		id: "ch-none", name: "No Secret Webhook", channelType: string(domain.NotificationChannelTypeWebhook),
		enabled: true, encryptedSecret: "",
	})

	updated, err := migrateMonitoringNotificationChannelSecrets(store.db, newKeyring)
	if err != nil {
		t.Fatalf("migrateMonitoringNotificationChannelSecrets() error = %v", err)
	}
	if updated != 1 {
		t.Fatalf("updated = %d, want 1", updated)
	}

	rotatedRow, _ := store.getChannel("ch-old")
	assertEnvelopeWithKeyID(t, rotatedRow.encryptedSecret, "kid-new")
	plaintext, err := newKeyring.DecryptString(rotatedRow.encryptedSecret)
	if err != nil {
		t.Fatalf("DecryptString(rotated) failed: %v", err)
	}
	if plaintext != payloadJSON {
		t.Fatalf("rotated plaintext = %s, want %s", plaintext, payloadJSON)
	}
	var decoded domain.NotificationChannelSecrets
	if err := json.Unmarshal([]byte(plaintext), &decoded); err != nil || decoded.WebhookAuthHeader != "Bearer rotated-webhook-token" {
		t.Fatalf("rotated payload decode = (%+v, %v)", decoded, err)
	}

	activeRow, _ := store.getChannel("ch-active")
	if activeRow.encryptedSecret != activeEnvelope {
		t.Fatal("already-active envelope was unexpectedly rewritten")
	}

	noneRow, _ := store.getChannel("ch-none")
	if noneRow.encryptedSecret != "" {
		t.Fatalf("empty-secret row was unexpectedly modified: %q", noneRow.encryptedSecret)
	}

	// Re-running migration is idempotent.
	updatedSecond, err := migrateMonitoringNotificationChannelSecrets(store.db, newKeyring)
	if err != nil || updatedSecond != 0 {
		t.Fatalf("second migrateMonitoringNotificationChannelSecrets() = (%d, %v), want (0, nil)", updatedSecond, err)
	}

	// Unknown-key / corrupt envelope fails closed without overwriting.
	unknownKeyring := mustTestKeyring(t, "kid-unknown", map[string]string{"kid-unknown": "unknown-channel-secret"})
	unknownEnv, err := unknownKeyring.EncryptString(`{"slack_webhook_url":"https://hooks.slack.com/services/T/B/X"}`)
	if err != nil {
		t.Fatal(err)
	}
	store.putChannel(alertChannelMemRow{
		id: "ch-corrupt", name: "Corrupt Slack", channelType: string(domain.NotificationChannelTypeSlack),
		enabled: true, encryptedSecret: unknownEnv,
	})
	if _, err := migrateMonitoringNotificationChannelSecrets(store.db, newKeyring); err == nil {
		t.Fatal("expected error when rotating envelope encrypted with unknown key")
	}
	corruptRow, _ := store.getChannel("ch-corrupt")
	if corruptRow.encryptedSecret != unknownEnv {
		t.Fatal("failed migration overwrote row ciphertext")
	}
}
