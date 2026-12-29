/**
 * Renders device areas section controls within the device configuration workflow.
 * Keeps this section focused on one editable device responsibility.
 */
import { useEffect, useState } from 'react';
import { fetchAreas } from '../../api/client';
import type { Area } from '../../types/api';
import { createAsyncStaleGuard } from '../../utils/asyncStaleGuard';
import { AreaMultiSelect } from '../forms/AreaMultiSelect';
import {
  type DeviceFormModel,
  defaultVirtualNodeColor,
  normalizeVirtualNodeColor,
} from '../forms/deviceFormModels';

interface DeviceAreasSectionProps {
  form: DeviceFormModel;
  areas?: Area[];
  readOnly?: boolean;
  isVirtual?: boolean;
  mapContext?: {
    mapId: string;
    mapName: string;
  };
  onFormChange: (update: Partial<DeviceFormModel>) => void;
  onVirtualChange: (update: Partial<DeviceFormModel['virtual']>) => void;
}

/** Renders the DeviceAreasSection component within the device configuration workflow. */
export function DeviceAreasSection({
  form,
  areas: providedAreas,
  readOnly = false,
  isVirtual,
  mapContext,
  onFormChange,
  onVirtualChange,
}: DeviceAreasSectionProps) {
  const [loadedAreas, setLoadedAreas] = useState<Area[]>([]);
  const areas = providedAreas ?? loadedAreas;

  useEffect(() => {
    if (providedAreas) {
      setLoadedAreas([]);
      return;
    }

    const staleGuard = createAsyncStaleGuard();
    const controller = new AbortController();
    fetchAreas(controller.signal)
      .then((nextAreas) => {
        staleGuard.run(() => setLoadedAreas(nextAreas));
      })
      .catch(() => {
        /* non-fatal */
      });

    return () => {
      staleGuard.cancel();
      controller.abort();
    };
  }, [providedAreas]);

  return (
    <>
      <AreaMultiSelect
        areas={areas}
        selectedAreaIds={form.areaIds}
        disabled={readOnly}
        onChange={(areaIds) => onFormChange({ areaIds })}
      />

      {isVirtual && mapContext && (
        <div className="space-y-1">
          <label
            htmlFor="device-virtual-node-color"
            className="text-xs font-medium uppercase tracking-widest text-on-bg-secondary"
          >
            Virtual node color
          </label>
          <div className="flex items-center gap-2">
            <input
              id="device-virtual-node-color"
              aria-label="Virtual node color"
              type="color"
              value={form.virtual.visualColor ?? defaultVirtualNodeColor}
              disabled={readOnly}
              onChange={(e) =>
                onVirtualChange({ visualColor: normalizeVirtualNodeColor(e.target.value) })
              }
              className="h-10 w-12 shrink-0 cursor-pointer rounded-lg border border-outline-subtle bg-elevated p-1 disabled:cursor-not-allowed disabled:opacity-60"
            />
            <button
              type="button"
              disabled={readOnly}
              onClick={() => onVirtualChange({ visualColor: null })}
              className="rounded-lg bg-surface-high px-3 py-2 text-xs font-medium text-on-bg-secondary transition-colors hover:text-on-bg disabled:cursor-not-allowed disabled:opacity-60"
            >
              Use area/default color
            </button>
          </div>
        </div>
      )}
    </>
  );
}
