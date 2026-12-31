package evaluator

// This file implements pure, reflection-free template interpolation for alert rule
// annotations (summary, description, and custom keys) expanding {{ $labels.<key> }}
// and {{ $value }} without text/template or panic risk.

import (
	"math"
	"strconv"
	"strings"

	"github.com/lollinoo/theia/internal/domain"
)

// RenderTemplate expands {{ $labels.<key> }} and {{ $value }} expressions in tmpl
// without reflection or error paths. Missing labels expand to "", nil/non-finite
// values expand to "", and unrecognized or unclosed placeholders are preserved verbatim.
func RenderTemplate(tmpl string, labels map[string]string, value *float64) string {
	if tmpl == "" || !strings.Contains(tmpl, "{{") {
		return tmpl
	}

	var b strings.Builder
	b.Grow(len(tmpl))

	pos := 0
	for pos < len(tmpl) {
		openIdx := strings.Index(tmpl[pos:], "{{")
		if openIdx < 0 {
			b.WriteString(tmpl[pos:])
			break
		}
		openAbs := pos + openIdx
		b.WriteString(tmpl[pos:openAbs])

		closeRel := strings.Index(tmpl[openAbs+2:], "}}")
		if closeRel < 0 {
			b.WriteString(tmpl[openAbs:])
			break
		}
		closeAbs := openAbs + 2 + closeRel
		expr := strings.TrimSpace(tmpl[openAbs+2 : closeAbs])

		if replacement, ok := resolveTemplateExpr(expr, labels, value); ok {
			b.WriteString(replacement)
		} else {
			b.WriteString(tmpl[openAbs : closeAbs+2])
		}
		pos = closeAbs + 2
	}

	return b.String()
}

func resolveTemplateExpr(expr string, labels map[string]string, value *float64) (string, bool) {
	if expr == "$value" {
		return formatTemplateValue(value), true
	}
	if strings.HasPrefix(expr, "$labels.") {
		key := strings.TrimSpace(expr[len("$labels."):])
		if key == "" {
			return "", true
		}
		if labels == nil {
			return "", true
		}
		return labels[key], true
	}
	return "", false
}

func formatTemplateValue(value *float64) string {
	if value == nil {
		return ""
	}
	v := *value
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return ""
	}
	if v == 0 {
		return "0"
	}
	absV := math.Abs(v)
	if v == math.Trunc(v) && absV < 1e15 {
		return strconv.FormatFloat(v, 'f', 0, 64)
	}
	if absV >= 0.01 && absV < 1e12 {
		rounded := math.Round(v*100) / 100
		if rounded == 0 {
			return "0"
		}
		return strconv.FormatFloat(rounded, 'f', -1, 64)
	}
	return strconv.FormatFloat(v, 'g', 4, 64)
}

// renderRuleAnnotations expands all annotations on rule and extracts canonical summary and description.
func renderRuleAnnotations(rule domain.AlertRule, labels map[string]string, value *float64) (map[string]string, string, string) {
	rendered := make(map[string]string, len(rule.Annotations))
	for k, v := range rule.Annotations {
		rendered[k] = RenderTemplate(v, labels, value)
	}

	summary := strings.TrimSpace(rendered["summary"])
	if summary == "" {
		summary = strings.TrimSpace(rule.Name)
	}
	description := strings.TrimSpace(rendered["description"])
	return rendered, summary, description
}
