/**
 * Docked 440px SidePanel drawer for editing Monitoring Dashboard template variables.
 * Supports up to 30 variables across all 5 canonical types (topology, query, datasource,
 * custom, textbox), ordering, identifier validation, and shared All/multi/hide options.
 */
import { useEffect, useId, useMemo, useState } from 'react';
import type {
  DashboardTopologySource,
  DashboardVariable,
  DashboardVariableType,
} from '../../../../api/monitoringDashboards';
import type { MonitoringDatasource } from '../../../../api/monitoringDatasources';
import { MaterialIcon } from '../../../MaterialIcon';
import { SidePanel } from '../../../SidePanel';
import { Badge, Button, EmptyState, FormField, IconButton, Input, Select } from '../../../ui';

const MAX_VARIABLES = 30;
const VARIABLE_NAME_PATTERN = /^[a-zA-Z_][a-zA-Z0-9_]*$/;
const ALL_SENTINEL = '__all__';

const VARIABLE_TYPES: ReadonlyArray<{ value: DashboardVariableType; label: string }> = [
  { value: 'topology', label: 'Topology' },
  { value: 'query', label: 'Query' },
  { value: 'datasource', label: 'Datasource' },
  { value: 'custom', label: 'Custom' },
  { value: 'textbox', label: 'Textbox' },
];

const TOPOLOGY_SOURCES: ReadonlyArray<{ value: DashboardTopologySource; label: string }> = [
  { value: 'device', label: 'Device' },
  { value: 'area', label: 'Area' },
  { value: 'vendor', label: 'Vendor' },
  { value: 'map', label: 'Map' },
];

export interface VariablesEditorDrawerProps {
  open: boolean;
  variables: DashboardVariable[];
  datasources?: MonitoringDatasource[];
  onClose: () => void;
  onApply: (variables: DashboardVariable[]) => void;
}

interface EditableOption {
  id: string;
  label: string;
  value: string;
}

let optionRowSeq = 0;

function createEditableOption(label = '', value = ''): EditableOption {
  optionRowSeq += 1;
  return { id: `opt-${optionRowSeq}`, label, value };
}

interface VariableFormState {
  name: string;
  label: string;
  type: DashboardVariableType;
  topology_source: DashboardTopologySource;
  datasource_kind: 'metrics' | 'logs';
  datasource_uid: string;
  query: string;
  refresh_on_time_change: boolean;
  options: EditableOption[];
  multi: boolean;
  include_all: boolean;
  all_value: string;
  default_value: string;
  hide: boolean;
}

function cloneVariable(variable: DashboardVariable): DashboardVariable {
  return {
    ...variable,
    ...(variable.options
      ? { options: variable.options.map((opt) => ({ label: opt.label, value: opt.value })) }
      : {}),
  };
}

function createEmptyFormState(): VariableFormState {
  return {
    name: '',
    label: '',
    type: 'topology',
    topology_source: 'device',
    datasource_kind: 'metrics',
    datasource_uid: '',
    query: '',
    refresh_on_time_change: false,
    options: [createEditableOption()],
    multi: false,
    include_all: true,
    all_value: '',
    default_value: ALL_SENTINEL,
    hide: false,
  };
}

function variableToFormState(variable: DashboardVariable): VariableFormState {
  return {
    name: variable.name ?? '',
    label: variable.label ?? '',
    type: variable.type,
    topology_source: variable.topology_source ?? 'device',
    datasource_kind: variable.datasource_kind ?? 'metrics',
    datasource_uid: variable.datasource_uid ?? '',
    query: variable.query ?? '',
    refresh_on_time_change: Boolean(variable.refresh_on_time_change),
    options:
      variable.options && variable.options.length > 0
        ? variable.options.map((opt) => createEditableOption(opt.label, opt.value))
        : [createEditableOption()],
    multi: Boolean(variable.multi),
    include_all: Boolean(variable.include_all),
    all_value: variable.all_value ?? '',
    default_value: variable.default_value ?? '',
    hide: Boolean(variable.hide),
  };
}

function formStateToVariable(form: VariableFormState): DashboardVariable {
  const name = form.name.trim();
  const label = form.label.trim();
  const defaultValue = form.default_value.trim();
  const allValue = form.all_value.trim();

  const base: DashboardVariable = {
    name,
    type: form.type,
    ...(label ? { label } : {}),
    ...(form.type !== 'textbox' && form.multi ? { multi: true } : {}),
    ...(form.type !== 'textbox' && form.include_all ? { include_all: true } : {}),
    ...(form.type !== 'textbox' && form.include_all && allValue ? { all_value: allValue } : {}),
    ...(defaultValue ? { default_value: defaultValue } : {}),
    ...(form.hide ? { hide: true } : {}),
  };

  switch (form.type) {
    case 'topology':
      return {
        ...base,
        topology_source: form.topology_source,
      };
    case 'query':
      return {
        ...base,
        datasource_kind: form.datasource_kind,
        ...(form.datasource_uid.trim() ? { datasource_uid: form.datasource_uid.trim() } : {}),
        query: form.query.trim(),
        ...(form.refresh_on_time_change ? { refresh_on_time_change: true } : {}),
      };
    case 'datasource':
      return {
        ...base,
        datasource_kind: form.datasource_kind,
      };
    case 'custom': {
      const cleanedOptions = form.options
        .map((opt) => ({
          label: opt.label.trim() || opt.value.trim(),
          value: opt.value.trim() || opt.label.trim(),
        }))
        .filter((opt) => opt.value.length > 0);
      return {
        ...base,
        options: cleanedOptions,
      };
    }
    case 'textbox':
      return base;
  }
}

/** Renders the docked 440px drawer for managing dashboard template variables. */
export function VariablesEditorDrawer({
  open,
  variables,
  datasources = [],
  onClose,
  onApply,
}: VariablesEditorDrawerProps) {
  const idPrefix = useId();
  const [draftVariables, setDraftVariables] = useState<DashboardVariable[]>([]);
  // null = list view, -1 = creating new variable, >= 0 = editing index in draftVariables
  const [editingIndex, setEditingIndex] = useState<number | null>(null);
  const [formState, setFormState] = useState<VariableFormState>(createEmptyFormState);
  const [formError, setFormError] = useState<string | null>(null);

  useEffect(() => {
    if (!open) {
      return;
    }
    setDraftVariables(variables.map(cloneVariable));
    setEditingIndex(null);
    setFormState(createEmptyFormState());
    setFormError(null);
  }, [open, variables]);

  const matchingDatasources = useMemo(
    () => datasources.filter((ds) => ds.kind === formState.datasource_kind),
    [datasources, formState.datasource_kind],
  );

  const datasourceVariableRefs = useMemo(
    () =>
      draftVariables
        .filter((v, idx) => v.type === 'datasource' && idx !== editingIndex)
        .map((v) => `$${v.name}`),
    [draftVariables, editingIndex],
  );

  const openNewForm = () => {
    if (draftVariables.length >= MAX_VARIABLES) {
      return;
    }
    setEditingIndex(-1);
    setFormState(createEmptyFormState());
    setFormError(null);
  };

  const openEditForm = (index: number) => {
    const target = draftVariables[index];
    if (!target) {
      return;
    }
    setEditingIndex(index);
    setFormState(variableToFormState(target));
    setFormError(null);
  };

  const cancelItemForm = () => {
    setEditingIndex(null);
    setFormError(null);
  };

  const moveVariable = (index: number, direction: -1 | 1) => {
    const nextIndex = index + direction;
    if (nextIndex < 0 || nextIndex >= draftVariables.length) {
      return;
    }
    setDraftVariables((prev) => {
      const next = [...prev];
      const [item] = next.splice(index, 1);
      next.splice(nextIndex, 0, item);
      return next;
    });
  };

  const deleteVariable = (index: number) => {
    setDraftVariables((prev) => prev.filter((_, idx) => idx !== index));
  };

  const handleSaveVariable = () => {
    const trimmedName = formState.name.trim();
    if (!trimmedName) {
      setFormError('Variable name is required.');
      return;
    }
    if (!VARIABLE_NAME_PATTERN.test(trimmedName)) {
      setFormError(
        'Name must start with a letter or underscore and use only letters, digits, and underscores.',
      );
      return;
    }
    const duplicate = draftVariables.some(
      (item, idx) => idx !== editingIndex && item.name === trimmedName,
    );
    if (duplicate) {
      setFormError(`Variable "$${trimmedName}" already exists.`);
      return;
    }
    if (formState.type === 'query' && !formState.query.trim()) {
      setFormError('Query expression is required for query variables.');
      return;
    }

    const nextVar = formStateToVariable(formState);
    if (formState.type === 'custom' && (!nextVar.options || nextVar.options.length === 0)) {
      setFormError('Add at least one custom option with a value.');
      return;
    }

    setDraftVariables((prev) => {
      if (editingIndex === null || editingIndex < 0) {
        return [...prev, nextVar];
      }
      return prev.map((item, idx) => (idx === editingIndex ? nextVar : item));
    });
    setEditingIndex(null);
    setFormError(null);
  };

  const handleOptionChange = (index: number, field: 'label' | 'value', value: string) => {
    setFormState((prev) => ({
      ...prev,
      options: prev.options.map((opt, idx) => (idx === index ? { ...opt, [field]: value } : opt)),
    }));
  };

  const handleAddOption = () => {
    setFormState((prev) => ({
      ...prev,
      options: [...prev.options, createEditableOption()],
    }));
  };

  const handleRemoveOption = (index: number) => {
    setFormState((prev) => ({
      ...prev,
      options:
        prev.options.length > 1
          ? prev.options.filter((_, idx) => idx !== index)
          : [createEditableOption()],
    }));
  };

  const handleApplyAll = () => {
    onApply(draftVariables.map(cloneVariable));
  };

  const isEditingForm = editingIndex !== null;

  return (
    <SidePanel
      open={open}
      onClose={onClose}
      title="Dashboard Variables"
      testId="variables-editor-drawer"
    >
      <div className="flex min-h-full flex-col gap-4">
        {!isEditingForm ? (
          <>
            <div className="flex items-center justify-between gap-2">
              <div className="flex items-center gap-2">
                <MaterialIcon name="tune" size={16} className="text-on-bg-secondary" />
                <span className="text-xs font-medium text-on-bg-secondary">
                  Configured Variables
                </span>
                <Badge mono tone="neutral">
                  {draftVariables.length} / {MAX_VARIABLES}
                </Badge>
              </div>
              <Button
                variant="secondary"
                size="sm"
                leftIcon={<MaterialIcon name="add" size={14} />}
                disabled={draftVariables.length >= MAX_VARIABLES}
                onClick={openNewForm}
              >
                Add Variable
              </Button>
            </div>

            {draftVariables.length === 0 ? (
              <EmptyState
                icon="tune"
                title="No variables configured"
                description="Add template variables to filter panels dynamically by device, area, vendor, datasource, or query values."
                action={
                  <Button
                    variant="secondary"
                    size="sm"
                    leftIcon={<MaterialIcon name="add" size={14} />}
                    onClick={openNewForm}
                  >
                    Add Variable
                  </Button>
                }
              />
            ) : (
              <ul className="flex flex-col gap-2">
                {draftVariables.map((variable, index) => (
                  <li
                    key={variable.name}
                    className="flex items-center justify-between gap-2 rounded-lg border border-outline bg-surface-container px-3 py-2"
                  >
                    <div className="min-w-0 flex-1">
                      <div className="flex flex-wrap items-center gap-1.5">
                        <span className="truncate font-mono theia-tabular text-xs font-semibold text-on-bg">
                          ${variable.name}
                        </span>
                        <Badge tone="neutral">{variable.type}</Badge>
                        {variable.multi && <Badge tone="primary">multi</Badge>}
                        {variable.include_all && <Badge tone="neutral">all</Badge>}
                        {variable.hide && <Badge tone="neutral">hidden</Badge>}
                      </div>
                      {variable.label && (
                        <p className="mt-0.5 truncate text-xs text-on-bg-secondary">
                          {variable.label}
                        </p>
                      )}
                    </div>

                    <div className="flex shrink-0 items-center gap-1">
                      <IconButton
                        size="sm"
                        aria-label={`Move ${variable.name} up`}
                        title="Move up"
                        disabled={index === 0}
                        onClick={() => moveVariable(index, -1)}
                      >
                        <MaterialIcon name="expand_less" size={16} />
                      </IconButton>
                      <IconButton
                        size="sm"
                        aria-label={`Move ${variable.name} down`}
                        title="Move down"
                        disabled={index === draftVariables.length - 1}
                        onClick={() => moveVariable(index, 1)}
                      >
                        <MaterialIcon name="expand_more" size={16} />
                      </IconButton>
                      <IconButton
                        size="sm"
                        aria-label={`Edit ${variable.name}`}
                        title="Edit variable"
                        onClick={() => openEditForm(index)}
                      >
                        <MaterialIcon name="edit" size={15} />
                      </IconButton>
                      <IconButton
                        size="sm"
                        aria-label={`Delete ${variable.name}`}
                        title="Delete variable"
                        onClick={() => deleteVariable(index)}
                      >
                        <MaterialIcon name="delete" size={15} />
                      </IconButton>
                    </div>
                  </li>
                ))}
              </ul>
            )}

            <div className="mt-auto flex items-center justify-end gap-2 border-t border-outline pt-4">
              <Button variant="secondary" size="sm" onClick={onClose}>
                Cancel
              </Button>
              <Button
                variant="primary"
                size="sm"
                leftIcon={<MaterialIcon name="check" size={14} />}
                onClick={handleApplyAll}
              >
                Apply Variables
              </Button>
            </div>
          </>
        ) : (
          <div className="flex min-h-full flex-col gap-3.5">
            <div className="flex items-center justify-between border-b border-outline pb-2.5">
              <h3 className="text-xs font-semibold uppercase tracking-wider text-on-bg-secondary">
                {editingIndex === -1 ? 'New Variable' : 'Edit Variable'}
              </h3>
              <Badge tone="neutral">{formState.type}</Badge>
            </div>

            <FormField
              label="Variable Name"
              htmlFor={`${idPrefix}-name`}
              required
              hint="Referenced in queries as $name. Must match ^[a-zA-Z_][a-zA-Z0-9_]*$."
              error={formError}
            >
              <Input
                id={`${idPrefix}-name`}
                mono
                value={formState.name}
                placeholder="device_id"
                hasError={Boolean(formError)}
                onChange={(e) => {
                  setFormState((prev) => ({ ...prev, name: e.target.value }));
                  if (formError) setFormError(null);
                }}
              />
            </FormField>

            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <FormField label="Label" htmlFor={`${idPrefix}-label`}>
                <Input
                  id={`${idPrefix}-label`}
                  value={formState.label}
                  placeholder="Optional display label"
                  onChange={(e) => setFormState((prev) => ({ ...prev, label: e.target.value }))}
                />
              </FormField>

              <FormField label="Type" htmlFor={`${idPrefix}-type`}>
                <Select
                  id={`${idPrefix}-type`}
                  value={formState.type}
                  onChange={(e) => {
                    const nextType = e.target.value as DashboardVariableType;
                    setFormState((prev) => ({
                      ...prev,
                      type: nextType,
                      ...(nextType === 'textbox' ? { multi: false, include_all: false } : {}),
                    }));
                    if (formError) setFormError(null);
                  }}
                >
                  {VARIABLE_TYPES.map((opt) => (
                    <option key={opt.value} value={opt.value}>
                      {opt.label}
                    </option>
                  ))}
                </Select>
              </FormField>
            </div>

            {formState.type === 'topology' && (
              <FormField label="Topology Source" htmlFor={`${idPrefix}-topology-source`}>
                <Select
                  id={`${idPrefix}-topology-source`}
                  value={formState.topology_source}
                  onChange={(e) =>
                    setFormState((prev) => ({
                      ...prev,
                      topology_source: e.target.value as DashboardTopologySource,
                    }))
                  }
                >
                  {TOPOLOGY_SOURCES.map((opt) => (
                    <option key={opt.value} value={opt.value}>
                      {opt.label}
                    </option>
                  ))}
                </Select>
              </FormField>
            )}

            {(formState.type === 'query' || formState.type === 'datasource') && (
              <FormField label="Datasource Kind" htmlFor={`${idPrefix}-ds-kind`}>
                <Select
                  id={`${idPrefix}-ds-kind`}
                  value={formState.datasource_kind}
                  onChange={(e) =>
                    setFormState((prev) => ({
                      ...prev,
                      datasource_kind: e.target.value as 'metrics' | 'logs',
                    }))
                  }
                >
                  <option value="metrics">Metrics</option>
                  <option value="logs">Logs</option>
                </Select>
              </FormField>
            )}

            {formState.type === 'query' && (
              <>
                <FormField
                  label="Datasource"
                  htmlFor={`${idPrefix}-ds-uid`}
                  hint="Leave default to use the primary configured datasource for this kind."
                >
                  <Select
                    id={`${idPrefix}-ds-uid`}
                    mono
                    value={formState.datasource_uid}
                    onChange={(e) =>
                      setFormState((prev) => ({ ...prev, datasource_uid: e.target.value }))
                    }
                  >
                    <option value="">Default ({formState.datasource_kind})</option>
                    {matchingDatasources.map((ds) => (
                      <option key={ds.uid} value={ds.uid}>
                        {ds.name} ({ds.uid})
                      </option>
                    ))}
                    {datasourceVariableRefs.map((ref) => (
                      <option key={ref} value={ref}>
                        Variable: {ref}
                      </option>
                    ))}
                    {formState.datasource_uid &&
                      !matchingDatasources.some((ds) => ds.uid === formState.datasource_uid) &&
                      !datasourceVariableRefs.includes(formState.datasource_uid) && (
                        <option value={formState.datasource_uid}>{formState.datasource_uid}</option>
                      )}
                  </Select>
                </FormField>

                <FormField
                  label="Query"
                  htmlFor={`${idPrefix}-query`}
                  required
                  hint="e.g. label_values(theia_interface_rx_bytes_total, if_name)"
                >
                  <Input
                    id={`${idPrefix}-query`}
                    mono
                    value={formState.query}
                    placeholder="label_values(up, instance)"
                    onChange={(e) => {
                      setFormState((prev) => ({ ...prev, query: e.target.value }));
                      if (formError) setFormError(null);
                    }}
                  />
                </FormField>

                <label className="flex cursor-pointer items-center gap-2 text-xs text-on-bg">
                  <input
                    type="checkbox"
                    checked={formState.refresh_on_time_change}
                    onChange={(e) =>
                      setFormState((prev) => ({
                        ...prev,
                        refresh_on_time_change: e.target.checked,
                      }))
                    }
                    className="h-3.5 w-3.5 rounded border-outline accent-primary"
                  />
                  <span>Refresh options when time range changes</span>
                </label>
              </>
            )}

            {formState.type === 'custom' && (
              <div className="flex flex-col gap-2">
                <div className="flex items-center justify-between">
                  <span className="text-xs font-medium text-on-bg-secondary">Custom Options</span>
                  <Button
                    variant="subtle"
                    size="xs"
                    leftIcon={<MaterialIcon name="add" size={13} />}
                    onClick={handleAddOption}
                  >
                    Add Option
                  </Button>
                </div>
                <div className="flex flex-col gap-2">
                  {formState.options.map((opt, idx) => (
                    <div key={opt.id} className="flex items-center gap-1.5">
                      <Input
                        aria-label={`Option ${idx + 1} label`}
                        placeholder="Label"
                        value={opt.label}
                        onChange={(e) => handleOptionChange(idx, 'label', e.target.value)}
                      />
                      <Input
                        aria-label={`Option ${idx + 1} value`}
                        mono
                        placeholder="Value"
                        value={opt.value}
                        onChange={(e) => handleOptionChange(idx, 'value', e.target.value)}
                      />
                      <IconButton
                        size="sm"
                        aria-label={`Remove option ${idx + 1}`}
                        onClick={() => handleRemoveOption(idx)}
                      >
                        <MaterialIcon name="delete" size={14} />
                      </IconButton>
                    </div>
                  ))}
                </div>
              </div>
            )}

            <div className="flex flex-col gap-2 rounded-lg border border-outline bg-surface-container p-3">
              <span className="text-[11px] font-semibold uppercase tracking-wider text-on-bg-secondary">
                Selection & Visibility
              </span>

              {formState.type !== 'textbox' && (
                <>
                  <label className="flex cursor-pointer items-center gap-2 text-xs text-on-bg">
                    <input
                      type="checkbox"
                      checked={formState.multi}
                      onChange={(e) =>
                        setFormState((prev) => ({ ...prev, multi: e.target.checked }))
                      }
                      className="h-3.5 w-3.5 rounded border-outline accent-primary"
                    />
                    <span>Allow multiple values (multi)</span>
                  </label>

                  <label className="flex cursor-pointer items-center gap-2 text-xs text-on-bg">
                    <input
                      type="checkbox"
                      checked={formState.include_all}
                      onChange={(e) =>
                        setFormState((prev) => ({ ...prev, include_all: e.target.checked }))
                      }
                      className="h-3.5 w-3.5 rounded border-outline accent-primary"
                    />
                    <span>Include All option</span>
                  </label>

                  {formState.include_all && (
                    <FormField
                      label="Custom All Value"
                      htmlFor={`${idPrefix}-all-value`}
                      hint="Optional regex or value substituted when All is selected."
                    >
                      <Input
                        id={`${idPrefix}-all-value`}
                        mono
                        value={formState.all_value}
                        placeholder=".*"
                        onChange={(e) =>
                          setFormState((prev) => ({ ...prev, all_value: e.target.value }))
                        }
                      />
                    </FormField>
                  )}
                </>
              )}

              <FormField label="Default Value" htmlFor={`${idPrefix}-default-value`}>
                <div className="flex items-center gap-2">
                  <Input
                    id={`${idPrefix}-default-value`}
                    mono
                    value={formState.default_value}
                    placeholder={formState.include_all ? ALL_SENTINEL : 'Optional default'}
                    onChange={(e) =>
                      setFormState((prev) => ({ ...prev, default_value: e.target.value }))
                    }
                  />
                  {formState.type !== 'textbox' && formState.include_all && (
                    <Button
                      variant={formState.default_value === ALL_SENTINEL ? 'primary' : 'subtle'}
                      size="sm"
                      className="font-mono theia-tabular shrink-0"
                      onClick={() =>
                        setFormState((prev) => ({
                          ...prev,
                          default_value: prev.default_value === ALL_SENTINEL ? '' : ALL_SENTINEL,
                        }))
                      }
                    >
                      {ALL_SENTINEL}
                    </Button>
                  )}
                </div>
              </FormField>

              <label className="flex cursor-pointer items-center gap-2 text-xs text-on-bg">
                <input
                  type="checkbox"
                  checked={formState.hide}
                  onChange={(e) => setFormState((prev) => ({ ...prev, hide: e.target.checked }))}
                  className="h-3.5 w-3.5 rounded border-outline accent-primary"
                />
                <span>Hide from variable bar</span>
              </label>
            </div>

            <div className="mt-auto flex items-center justify-end gap-2 border-t border-outline pt-4">
              <Button variant="secondary" size="sm" onClick={cancelItemForm}>
                Back to List
              </Button>
              <Button
                variant="primary"
                size="sm"
                leftIcon={<MaterialIcon name="check" size={14} />}
                onClick={handleSaveVariable}
              >
                {editingIndex === -1 ? 'Add Variable' : 'Update Variable'}
              </Button>
            </div>
          </div>
        )}
      </div>
    </SidePanel>
  );
}
