/**
 * Defines config viewer behavior for the operations dashboard.
 * Keeps table, backup, and device-management responsibilities isolated by module.
 */
import {
  type KeyboardEvent,
  useCallback,
  useEffect,
  useId,
  useMemo,
  useRef,
  useState,
} from 'react';
import {
  backupFileDownloadUrl,
  fetchBackupFileContent,
  fetchLatestBackupJob,
} from '../../api/client';
import type { BackupFile, BackupFileContent, BackupJob } from '../../types/api';
import { copyTextToClipboard } from '../../utils/clipboard';
import { sanitizeDownloadUrl } from '../../utils/downloadUrl';
import { formatTimestamp } from '../../utils/freshness';

interface ConfigViewerProps {
  deviceId: string;
}

const FILE_TYPE_LABELS: Record<string, string> = {
  running: 'Default',
  verbose: 'Verbose',
  compact: 'Compact',
  binary: 'Binary',
};

const FILE_TYPE_ORDER = ['running', 'verbose', 'compact', 'binary'];
const CONFIG_VIRTUALIZE_THRESHOLD = 500;
const CONFIG_LINE_HEIGHT_PX = 18;
const CONFIG_OVERSCAN_LINES = 30;
const CONFIG_DEFAULT_VIEWPORT_PX = 540;

type LoadedBackupContent = {
  fileId: string;
  value: BackupFileContent;
};

function displayFileType(file: BackupFile): string {
  const fileType = file.file_type.trim().toLowerCase();
  if (fileType === 'default') return 'running';
  if (fileType === 'backup') return 'binary';
  if (FILE_TYPE_LABELS[fileType]) return fileType;

  const fileName = file.file_name.trim().toLowerCase();
  if (fileName.endsWith('.backup')) return 'binary';
  if (!fileName.endsWith('.rsc')) return fileType;
  if (/(^|[_\-.])verbose($|[_\-.])/.test(fileName)) return 'verbose';
  if (/(^|[_\-.])compact($|[_\-.])/.test(fileName)) return 'compact';
  return 'running';
}

/** Renders the ConfigViewer component within the operations dashboard. */
export function ConfigViewer({ deviceId }: ConfigViewerProps) {
  const [job, setJob] = useState<BackupJob | null>(null);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState('');
  const [activeTab, setActiveTab] = useState('running');
  const [content, setContent] = useState<LoadedBackupContent | null>(null);
  const [contentLoading, setContentLoading] = useState(false);
  const [contentError, setContentError] = useState('');
  const [copied, setCopied] = useState(false);
  const [copyError, setCopyError] = useState('');
  const [scrollTop, setScrollTop] = useState(0);
  const [viewportHeight, setViewportHeight] = useState(CONFIG_DEFAULT_VIEWPORT_PX);

  const mountedRef = useRef(false);
  const copiedTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const scrollContainerRef = useRef<HTMLDivElement | null>(null);
  const tabRefs = useRef<Record<string, HTMLButtonElement | null>>({});
  const tabIdPrefix = useId();

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      if (copiedTimerRef.current !== null) {
        clearTimeout(copiedTimerRef.current);
      }
    };
  }, []);

  useEffect(() => {
    let cancelled = false;

    setLoading(true);
    setLoadError('');
    setJob(null);
    setContent(null);
    setContentLoading(false);
    setContentError('');
    setCopyError('');
    setCopied(false);
    setActiveTab('running');

    fetchLatestBackupJob(deviceId)
      .then((data) => {
        if (cancelled) return;

        setJob(data);
        // Default to first available file type
        if (data?.files?.length) {
          const firstType = FILE_TYPE_ORDER.find((t) =>
            data.files.some((f) => displayFileType(f) === t),
          );
          if (firstType) setActiveTab(firstType);
        }
      })
      .catch((err) => {
        if (!cancelled) {
          setLoadError(err instanceof Error ? err.message : 'Failed to load configuration backup');
        }
      })
      .finally(() => {
        if (!cancelled) {
          setLoading(false);
        }
      });

    return () => {
      cancelled = true;
    };
  }, [deviceId]);

  const activeFile: BackupFile | undefined = job?.files?.find(
    (f) => displayFileType(f) === activeTab,
  );
  const activeContent = content && content.fileId === activeFile?.id ? content.value : null;
  const contentText = activeContent?.inline ? activeContent.content : '';
  const fallbackDownloadUrl = activeFile ? backupFileDownloadUrl(activeFile.id) : '';
  const activeDownloadUrl = sanitizeDownloadUrl(activeContent?.download_url, fallbackDownloadUrl);
  const textPreviewUnavailable =
    activeTab !== 'binary' && activeContent !== null && !activeContent.inline;

  const contentLines = useMemo(() => {
    if (!contentText) {
      return [] as string[];
    }
    return contentText.split('\n');
  }, [contentText]);

  const isVirtualized = contentLines.length > CONFIG_VIRTUALIZE_THRESHOLD;

  // Load text content when tab changes
  useEffect(() => {
    setScrollTop(0);
    setCopyError('');
    setCopied(false);
    if (scrollContainerRef.current) {
      scrollContainerRef.current.scrollTop = 0;
    }

    if (!activeFile || activeTab === 'binary') {
      setContent(null);
      setContentLoading(false);
      setContentError('');
      return;
    }

    let cancelled = false;
    const fileId = activeFile.id;
    setContent(null);
    setContentLoading(true);
    setContentError('');
    fetchBackupFileContent(fileId)
      .then((value) => {
        if (!cancelled) {
          setContent({ fileId, value });
        }
      })
      .catch((err) => {
        if (!cancelled) {
          setContent(null);
          setContentError(
            err instanceof Error ? err.message : 'Failed to load backup file content',
          );
        }
      })
      .finally(() => {
        if (!cancelled) {
          setContentLoading(false);
        }
      });

    return () => {
      cancelled = true;
    };
  }, [activeFile?.id, activeTab]);

  useEffect(() => {
    if (!isVirtualized) {
      return;
    }
    const container = scrollContainerRef.current;
    if (!container) {
      return;
    }
    const updateViewportHeight = () => {
      if (container.clientHeight > 0) {
        setViewportHeight(container.clientHeight);
      }
    };
    updateViewportHeight();
    if (typeof ResizeObserver === 'undefined') {
      return;
    }
    const observer = new ResizeObserver(updateViewportHeight);
    observer.observe(container);
    return () => {
      observer.disconnect();
    };
  }, [isVirtualized]);

  const handleScroll = useCallback(() => {
    const container = scrollContainerRef.current;
    if (!container) return;
    setScrollTop(container.scrollTop);
    if (container.clientHeight > 0) {
      setViewportHeight(container.clientHeight);
    }
  }, []);

  const markCopied = () => {
    setCopied(true);
    if (copiedTimerRef.current !== null) {
      clearTimeout(copiedTimerRef.current);
    }
    copiedTimerRef.current = setTimeout(() => {
      if (mountedRef.current) {
        setCopied(false);
      }
      copiedTimerRef.current = null;
    }, 2000);
  };

  const handleCopy = async () => {
    if (!contentText) return;
    setCopyError('');
    try {
      await copyTextToClipboard(contentText);
      if (mountedRef.current) {
        markCopied();
      }
    } catch (err) {
      if (mountedRef.current) {
        setCopied(false);
        setCopyError(err instanceof Error ? err.message : 'Failed to copy configuration');
      }
    }
  };

  const formatSize = (bytes: number) => {
    if (bytes === 0) return '0 B';
    if (bytes < 1024) return `${bytes} B`;
    if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
    return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
  };

  if (loading) {
    return <div className="text-xs text-on-bg-secondary">Loading configuration...</div>;
  }

  if (loadError) {
    return (
      <div
        role="alert"
        className="rounded-md border border-status-down/20 bg-status-down/5 p-3 text-xs text-status-down"
      >
        {loadError}
      </div>
    );
  }

  if (!job?.files?.length) {
    return <div className="text-xs text-on-bg-secondary">No configuration backup available</div>;
  }

  const availableTypes = FILE_TYPE_ORDER.filter((t) =>
    job.files.some((f) => displayFileType(f) === t),
  );

  const handleTabKeyDown = (event: KeyboardEvent<HTMLButtonElement>, index: number) => {
    if (availableTypes.length === 0) return;
    let nextIndex: number | null = null;
    if (event.key === 'ArrowRight') {
      nextIndex = (index + 1) % availableTypes.length;
    } else if (event.key === 'ArrowLeft') {
      nextIndex = (index - 1 + availableTypes.length) % availableTypes.length;
    } else if (event.key === 'Home') {
      nextIndex = 0;
    } else if (event.key === 'End') {
      nextIndex = availableTypes.length - 1;
    }
    if (nextIndex !== null) {
      event.preventDefault();
      const nextType = availableTypes[nextIndex];
      setActiveTab(nextType);
      tabRefs.current[nextType]?.focus();
    }
  };

  const totalLines = contentLines.length;
  const visibleLineCount = Math.max(1, Math.ceil(viewportHeight / CONFIG_LINE_HEIGHT_PX));
  const virtualStartIndex = isVirtualized
    ? Math.max(
        0,
        Math.min(
          Math.floor(scrollTop / CONFIG_LINE_HEIGHT_PX) - CONFIG_OVERSCAN_LINES,
          Math.max(0, totalLines - visibleLineCount),
        ),
      )
    : 0;
  const virtualEndIndex = isVirtualized
    ? Math.min(totalLines, virtualStartIndex + visibleLineCount + CONFIG_OVERSCAN_LINES * 2)
    : totalLines;
  const virtualOffsetY = virtualStartIndex * CONFIG_LINE_HEIGHT_PX;
  const virtualTotalHeight = totalLines * CONFIG_LINE_HEIGHT_PX;

  return (
    <div className="space-y-3 transition-colors duration-200">
      {/* Tab selector */}
      <div role="tablist" aria-label="Backup file formats" className="flex gap-1 pb-2">
        {availableTypes.map((type, index) => (
          <button
            key={type}
            ref={(el) => {
              tabRefs.current[type] = el;
            }}
            id={`${tabIdPrefix}-tab-${type}`}
            type="button"
            role="tab"
            aria-selected={activeTab === type}
            aria-controls={`${tabIdPrefix}-panel-${type}`}
            tabIndex={activeTab === type ? 0 : -1}
            onClick={() => setActiveTab(type)}
            onKeyDown={(event) => handleTabKeyDown(event, index)}
            className={`rounded-md px-2.5 py-1 text-[10px] font-medium transition-colors ${
              activeTab === type
                ? 'bg-primary text-on-primary'
                : 'text-on-bg-secondary hover:text-on-bg hover:bg-elevated'
            }`}
          >
            {FILE_TYPE_LABELS[type] || type}
          </button>
        ))}
      </div>

      {/* Partial success warning */}
      {job.status === 'success' && job.error_message?.startsWith('partial:') && (
        <div className="rounded-md border border-warning/30 bg-warning/10 px-3 py-2 text-[10px] text-warning">
          <div>Some backup types failed to export. Completed files are shown below.</div>
          {job.error_message.replace('partial: ', '').trim() && (
            <div className="mt-1 text-warning">{job.error_message.replace('partial: ', '')}</div>
          )}
        </div>
      )}

      <div
        id={`${tabIdPrefix}-panel-${activeTab}`}
        role="tabpanel"
        aria-labelledby={`${tabIdPrefix}-tab-${activeTab}`}
        className="space-y-3"
      >
        {/* Metadata */}
        {activeFile && (
          <div className="flex items-center justify-between">
            <div className="space-y-0.5">
              <div className="text-[10px] text-on-bg-secondary font-mono">
                {formatTimestamp(activeFile.created_at)} / {formatSize(activeFile.size_bytes)}
              </div>
              {activeFile.file_hash && (
                <div className="text-[10px] text-on-bg-secondary font-mono">
                  SHA-256: {activeFile.file_hash.substring(0, 16)}...
                </div>
              )}
            </div>
            {activeTab === 'binary' ? (
              <a
                href={fallbackDownloadUrl}
                className="rounded-md bg-surface-high px-2.5 py-1 text-[10px] font-medium text-on-bg-secondary hover:text-on-bg hover:bg-elevated transition-colors"
                download
              >
                Download .backup
              </a>
            ) : textPreviewUnavailable ? (
              <a
                href={activeDownloadUrl}
                className="rounded-md bg-surface-high px-2.5 py-1 text-[10px] font-medium text-on-bg-secondary hover:text-on-bg hover:bg-elevated transition-colors"
                download
              >
                Download
              </a>
            ) : (
              <button
                type="button"
                onClick={() => {
                  void handleCopy();
                }}
                disabled={!contentText}
                className="rounded-md bg-surface-high px-2.5 py-1 text-[10px] font-medium text-on-bg-secondary hover:text-on-bg hover:bg-elevated disabled:opacity-50 transition-colors"
              >
                {copied ? 'Copied!' : 'Copy'}
              </button>
            )}
          </div>
        )}

        {copyError && (
          <div
            role="alert"
            className="rounded-md border border-status-down/20 bg-status-down/5 px-3 py-2 text-[10px] text-status-down"
          >
            {copyError}
          </div>
        )}

        {/* Content area */}
        {activeTab === 'binary' ? (
          <div className="rounded-lg bg-surface-high p-4 text-center">
            <div className="text-xs text-on-bg-secondary mb-2">Binary backup file</div>
            <div className="text-[10px] text-on-bg-secondary font-mono mb-3">
              {activeFile?.file_name}
            </div>
            {activeFile && (
              <a
                href={fallbackDownloadUrl}
                className="inline-block rounded-md bg-primary px-3 py-1.5 text-xs font-medium text-on-primary hover:bg-primary-hover transition-colors"
                download
              >
                Download {formatSize(activeFile.size_bytes)}
              </a>
            )}
          </div>
        ) : contentLoading ? (
          <div className="text-xs text-on-bg-secondary">Loading file content...</div>
        ) : contentError ? (
          <div
            role="alert"
            className="rounded-md border border-status-down/20 bg-status-down/5 p-3 text-xs text-status-down"
          >
            {contentError}
          </div>
        ) : textPreviewUnavailable ? (
          <div className="rounded-lg bg-surface-high p-4 text-center">
            <div className="text-xs text-on-bg-secondary mb-3">Preview unavailable</div>
            <a
              href={activeDownloadUrl}
              className="inline-block rounded-md bg-primary px-3 py-1.5 text-xs font-medium text-on-primary hover:bg-primary-hover transition-colors"
              download
            >
              Download {formatSize(activeContent?.size_bytes ?? activeFile?.size_bytes ?? 0)}
            </a>
          </div>
        ) : contentText ? (
          <div
            ref={scrollContainerRef}
            onScroll={isVirtualized ? handleScroll : undefined}
            data-testid="config-viewer-scroll"
            className="rounded-lg bg-surface-high overflow-auto max-h-[calc(100vh-220px)]"
          >
            <pre className="font-mono text-[11px] leading-[18px] p-0 m-0">
              {isVirtualized ? (
                <code className="block relative" style={{ height: `${virtualTotalHeight}px` }}>
                  <div style={{ transform: `translateY(${virtualOffsetY}px)` }}>
                    {contentLines.slice(virtualStartIndex, virtualEndIndex).map((line, offset) => {
                      const lineNumber = virtualStartIndex + offset + 1;
                      return (
                        <div
                          key={lineNumber}
                          data-testid="config-line"
                          className="flex hover:bg-elevated/30"
                          style={{ height: `${CONFIG_LINE_HEIGHT_PX}px` }}
                        >
                          <span className="select-none text-on-bg-secondary text-right pr-3 pl-2 min-w-[3rem]">
                            {lineNumber}
                          </span>
                          <span className="pl-3 pr-3 text-on-bg whitespace-pre">{line}</span>
                        </div>
                      );
                    })}
                  </div>
                </code>
              ) : (
                <code>
                  {contentLines.map((line, index) => {
                    const lineNumber = index + 1;
                    return (
                      <div key={lineNumber} className="flex hover:bg-elevated/30">
                        <span className="select-none text-on-bg-secondary text-right pr-3 pl-2 min-w-[3rem]">
                          {lineNumber}
                        </span>
                        <span className="pl-3 pr-3 text-on-bg whitespace-pre">{line}</span>
                      </div>
                    );
                  })}
                </code>
              )}
            </pre>
          </div>
        ) : (
          <div className="text-xs text-on-bg-secondary">No content available</div>
        )}
      </div>
    </div>
  );
}
