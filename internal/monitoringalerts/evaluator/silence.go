package evaluator

// This file implements active alert silence matching across rule, device, area,
// and label matcher scopes with safe regex compilation.

import (
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/lollinoo/theia/internal/domain"
)

const maxCompiledSilenceRegexEntries = 1024

var (
	silenceRegexMu    sync.RWMutex
	silenceRegexCache = make(map[string]*regexp.Regexp)
)

func compileSilenceRegex(pattern string) (*regexp.Regexp, error) {
	silenceRegexMu.RLock()
	re, ok := silenceRegexCache[pattern]
	silenceRegexMu.RUnlock()
	if ok {
		return re, nil
	}

	compiled, err := regexp.Compile(pattern)
	if err != nil {
		return nil, err
	}

	silenceRegexMu.Lock()
	if len(silenceRegexCache) >= maxCompiledSilenceRegexEntries {
		clear(silenceRegexCache)
	}
	silenceRegexCache[pattern] = compiled
	silenceRegexMu.Unlock()
	return compiled, nil
}

type compiledLabelMatcher struct {
	matcher domain.AlertLabelMatcher
	re      *regexp.Regexp
	invalid bool
}

// CompiledSilence holds an AlertSilence with its regex matchers precompiled once per pass.
type CompiledSilence struct {
	Silence  domain.AlertSilence
	matchers []compiledLabelMatcher
}

// CompileSilences precompiles all regex label matchers for a slice of silences so
// matching across many alert candidates avoids per-candidate regexp.Compile overhead.
func CompileSilences(silences []domain.AlertSilence) []CompiledSilence {
	if len(silences) == 0 {
		return nil
	}
	out := make([]CompiledSilence, len(silences))
	for i, s := range silences {
		cs := CompiledSilence{Silence: s}
		if len(s.Matchers) > 0 {
			cs.matchers = make([]compiledLabelMatcher, len(s.Matchers))
			for j, m := range s.Matchers {
				cm := compiledLabelMatcher{matcher: m}
				if m.Operator == domain.AlertMatcherOpRegex || m.Operator == domain.AlertMatcherOpNotRegex {
					re, err := compileSilenceRegex(m.Value)
					if err != nil {
						cm.invalid = true
					} else {
						cm.re = re
					}
				}
				cs.matchers[j] = cm
			}
		}
		out[i] = cs
	}
	return out
}

// MatchSilences evaluates all silences against an alert rule and evaluation candidate
// at timestamp now. A silence matches only when active (starts_at <= now < ends_at and
// expired_at == nil) and every populated scope field (rule_id, device_id, area_id,
// and all label matchers) matches using AND semantics.
func MatchSilences(
	rule domain.AlertRule,
	inst AlertEvaluationCandidate,
	deviceAreaIDs []string,
	silences []domain.AlertSilence,
	now time.Time,
) (bool, []string) {
	if len(silences) == 0 {
		return false, nil
	}
	return MatchCompiledSilences(rule, inst, deviceAreaIDs, CompileSilences(silences), now)
}

// MatchCompiledSilences evaluates precompiled silences against an alert rule and candidate.
func MatchCompiledSilences(
	rule domain.AlertRule,
	inst AlertEvaluationCandidate,
	deviceAreaIDs []string,
	silences []CompiledSilence,
	now time.Time,
) (bool, []string) {
	if len(silences) == 0 {
		return false, nil
	}

	var matchedIDs []string
	for _, cs := range silences {
		if !isSilenceActiveAt(cs.Silence, now) {
			continue
		}
		if !compiledSilenceMatches(rule, inst, deviceAreaIDs, cs) {
			continue
		}
		matchedIDs = append(matchedIDs, cs.Silence.ID)
	}
	if len(matchedIDs) == 0 {
		return false, nil
	}
	sort.Strings(matchedIDs)
	return true, matchedIDs
}

func isSilenceActiveAt(s domain.AlertSilence, now time.Time) bool {
	if s.ExpiredAt != nil {
		return false
	}
	return !now.Before(s.StartsAt) && now.Before(s.EndsAt)
}

func compiledSilenceMatches(
	rule domain.AlertRule,
	inst AlertEvaluationCandidate,
	deviceAreaIDs []string,
	cs CompiledSilence,
) bool {
	s := cs.Silence
	hasRule := s.RuleID != nil && strings.TrimSpace(*s.RuleID) != ""
	hasDevice := s.DeviceID != nil && strings.TrimSpace(*s.DeviceID) != ""
	hasArea := s.AreaID != nil && strings.TrimSpace(*s.AreaID) != ""
	hasMatchers := len(cs.matchers) > 0

	// Defensive guard: a silence with no scopes never suppresses alerts.
	if !hasRule && !hasDevice && !hasArea && !hasMatchers {
		return false
	}

	if hasRule && strings.TrimSpace(*s.RuleID) != rule.ID {
		return false
	}

	if hasDevice {
		if inst.DeviceID == nil || strings.TrimSpace(*inst.DeviceID) != strings.TrimSpace(*s.DeviceID) {
			return false
		}
	}

	if hasArea {
		targetArea := strings.TrimSpace(*s.AreaID)
		if !containsString(deviceAreaIDs, targetArea) {
			return false
		}
	}

	for _, cm := range cs.matchers {
		if !compiledLabelMatcherMatches(cm, rule, inst) {
			return false
		}
	}

	return true
}

func compiledLabelMatcherMatches(cm compiledLabelMatcher, rule domain.AlertRule, inst AlertEvaluationCandidate) bool {
	m := cm.matcher
	val, ok := inst.Labels[m.Name]
	if !ok && rule.Labels != nil {
		val = rule.Labels[m.Name]
	}

	switch m.Operator {
	case domain.AlertMatcherOpEQ:
		return val == m.Value
	case domain.AlertMatcherOpNEQ:
		return val != m.Value
	case domain.AlertMatcherOpRegex:
		if cm.invalid || cm.re == nil {
			return false
		}
		return cm.re.MatchString(val)
	case domain.AlertMatcherOpNotRegex:
		if cm.invalid || cm.re == nil {
			return false
		}
		return !cm.re.MatchString(val)
	default:
		return false
	}
}

func containsString(items []string, target string) bool {
	for _, item := range items {
		if item == target {
			return true
		}
	}
	return false
}
