/**
 * Renders link label registry UI behavior for the Theia frontend.
 * Keeps this component's state and interaction boundary explicit for maintainers.
 */
import type { CSSProperties } from 'react';
import type { LinkBadgePresentation, LinkBadgeViewModel } from './linkSemantics';

/** Describes the registered link label contract used by the UI component boundary. */
export interface RegisteredLinkLabel {
  edgeId: string;
  interactive: boolean;
  presentation: LinkBadgePresentation;
}

const EMPTY_LABELS: RegisteredLinkLabel[] = [];
const labelsByEdgeId = new Map<string, RegisteredLinkLabel>();
const listeners = new Set<() => void>();
let snapshotDirty = false;
let snapshot: RegisteredLinkLabel[] = EMPTY_LABELS;
let notificationQueued = false;
let notificationGeneration = 0;

function compareEdgeIds(a: RegisteredLinkLabel, b: RegisteredLinkLabel): number {
  return a.edgeId < b.edgeId ? -1 : a.edgeId > b.edgeId ? 1 : 0;
}

function sameStyle(a: CSSProperties | undefined, b: CSSProperties | undefined): boolean {
  if (a === b) {
    return true;
  }
  if (!a || !b) {
    return false;
  }
  const aRecord = a as Record<string, unknown>;
  const bRecord = b as Record<string, unknown>;
  const aKeys = Object.keys(aRecord);
  const bKeys = Object.keys(bRecord);
  if (aKeys.length !== bKeys.length) {
    return false;
  }
  for (let i = 0; i < aKeys.length; i += 1) {
    const key = aKeys[i]!;
    if (aRecord[key] !== bRecord[key]) {
      return false;
    }
  }
  return true;
}

function sameWarningIndicator(
  a: LinkBadgeViewModel['warningIndicator'],
  b: LinkBadgeViewModel['warningIndicator'],
): boolean {
  if (a === b) {
    return true;
  }
  if (!a || !b) {
    return false;
  }
  return a.text === b.text && a.title === b.title && a.className === b.className;
}

function sameLinkBadgeItem(a: LinkBadgeViewModel, b: LinkBadgeViewModel): boolean {
  if (a === b) {
    return true;
  }
  return (
    a.key === b.key &&
    a.text === b.text &&
    a.title === b.title &&
    a.className === b.className &&
    sameStyle(a.style, b.style) &&
    sameWarningIndicator(a.warningIndicator, b.warningIndicator)
  );
}

function sameRegisteredLinkLabel(a: RegisteredLinkLabel, b: RegisteredLinkLabel): boolean {
  if (a === b) {
    return true;
  }
  if (a.edgeId !== b.edgeId || a.interactive !== b.interactive) {
    return false;
  }

  const pa = a.presentation;
  const pb = b.presentation;
  if (pa === pb) {
    return true;
  }

  if (
    pa.anchor.x !== pb.anchor.x ||
    pa.anchor.y !== pb.anchor.y ||
    pa.opacity !== pb.opacity ||
    pa.scale !== pb.scale ||
    pa.visibility.zoomBand !== pb.visibility.zoomBand ||
    pa.visibility.showRate !== pb.visibility.showRate ||
    pa.visibility.showThroughput !== pb.visibility.showThroughput ||
    pa.semanticState !== pb.semanticState ||
    pa.semanticPriority !== pb.semanticPriority ||
    pa.items.length !== pb.items.length
  ) {
    return false;
  }

  for (let i = 0; i < pa.items.length; i += 1) {
    if (!sameLinkBadgeItem(pa.items[i]!, pb.items[i]!)) {
      return false;
    }
  }

  return true;
}

function notifyLinkLabelListeners(): void {
  for (const listener of Array.from(listeners)) {
    listener();
  }
}

// Coalesce burst registrations/unregistrations within a commit into one microtask notification.
function scheduleLinkLabelNotification(): void {
  if (notificationQueued) {
    return;
  }
  notificationQueued = true;
  const scheduledGeneration = notificationGeneration;
  queueMicrotask(() => {
    if (!notificationQueued || notificationGeneration !== scheduledGeneration) {
      return;
    }
    notificationQueued = false;
    notifyLinkLabelListeners();
  });
}

/** Subscribes to link labels for the UI component boundary. */
export function subscribeLinkLabels(listener: () => void): () => void {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}

/** Returns link label snapshot for the UI component boundary. */
export function getRegisteredLinkLabelsSnapshot(): RegisteredLinkLabel[] {
  if (snapshotDirty) {
    snapshot =
      labelsByEdgeId.size === 0 ? EMPTY_LABELS : [...labelsByEdgeId.values()].sort(compareEdgeIds);
    snapshotDirty = false;
  }
  return snapshot;
}

/** Returns link label snapshot for the UI component boundary. */
export const getLinkLabelSnapshot = getRegisteredLinkLabelsSnapshot;

/** Registers link label for the UI component boundary. */
export function registerLinkLabel(label: RegisteredLinkLabel): void {
  const existing = labelsByEdgeId.get(label.edgeId);
  if (existing && sameRegisteredLinkLabel(existing, label)) {
    return;
  }

  labelsByEdgeId.set(label.edgeId, { ...label });
  snapshotDirty = true;
  scheduleLinkLabelNotification();
}

/** Unregisters link label for the UI component boundary. */
export function unregisterLinkLabel(edgeId: string): void {
  if (!labelsByEdgeId.delete(edgeId)) {
    return;
  }

  snapshotDirty = true;
  scheduleLinkLabelNotification();
}

/** Clears link label registry for the UI component boundary. */
export function clearRegisteredLinkLabels(): void {
  const hadPendingNotification = notificationQueued;
  notificationQueued = false;
  notificationGeneration += 1;

  if (labelsByEdgeId.size === 0 && snapshot === EMPTY_LABELS && !snapshotDirty) {
    if (hadPendingNotification) {
      notifyLinkLabelListeners();
    }
    return;
  }

  labelsByEdgeId.clear();
  snapshot = EMPTY_LABELS;
  snapshotDirty = false;
  notifyLinkLabelListeners();
}

/** Clears link label registry for the UI component boundary. */
export const clearLinkLabelRegistry = clearRegisteredLinkLabels;
