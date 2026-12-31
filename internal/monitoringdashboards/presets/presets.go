package presets

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"sort"

	"github.com/lollinoo/theia/internal/domain"
)

//go:embed data/*.json
var builtinFS embed.FS

// BuiltinDashboards loads, normalizes, and validates all embedded built-in
// monitoring dashboard presets in deterministic UID order.
func BuiltinDashboards() ([]domain.MonitoringDashboard, error) {
	entries, err := fs.ReadDir(builtinFS, "data")
	if err != nil {
		return nil, fmt.Errorf("read embedded builtin dashboards: %w", err)
	}

	dashboards := make([]domain.MonitoringDashboard, 0, len(entries))
	seenUIDs := make(map[string]struct{}, len(entries))

	for _, entry := range entries {
		if entry.IsDir() || path.Ext(entry.Name()) != ".json" {
			continue
		}

		raw, err := builtinFS.ReadFile(path.Join("data", entry.Name()))
		if err != nil {
			return nil, fmt.Errorf("read embedded dashboard %s: %w", entry.Name(), err)
		}

		var dashboard domain.MonitoringDashboard
		if err := json.Unmarshal(raw, &dashboard); err != nil {
			return nil, fmt.Errorf("unmarshal embedded dashboard %s: %w", entry.Name(), err)
		}

		dashboard.Normalize()
		// Deterministic ID = UID prevents primary-key/UID divergence on concurrent upserts.
		dashboard.ID = dashboard.UID

		if !dashboard.IsBuiltin {
			return nil, fmt.Errorf("embedded dashboard %s must set is_builtin=true", entry.Name())
		}
		if err := dashboard.Validate(); err != nil {
			return nil, fmt.Errorf("validate embedded dashboard %s (%s): %w", entry.Name(), dashboard.UID, err)
		}
		if _, dup := seenUIDs[dashboard.UID]; dup {
			return nil, fmt.Errorf("duplicate embedded dashboard uid %q", dashboard.UID)
		}
		seenUIDs[dashboard.UID] = struct{}{}

		dashboards = append(dashboards, dashboard)
	}

	if len(dashboards) == 0 {
		return nil, errors.New("no embedded builtin dashboards found")
	}

	sort.Slice(dashboards, func(i, j int) bool {
		return dashboards[i].UID < dashboards[j].UID
	})

	return dashboards, nil
}

// EnsureBuiltinDashboards loads all embedded built-in presets and applies
// version-gated upserts through repo.SyncBuiltinDashboards.
func EnsureBuiltinDashboards(ctx context.Context, repo domain.MonitoringDashboardRepository) error {
	if repo == nil {
		return errors.New("monitoring dashboard repository is required")
	}

	dashboards, err := BuiltinDashboards()
	if err != nil {
		return err
	}

	return repo.SyncBuiltinDashboards(ctx, dashboards)
}
