/**
 * Exercises EncryptionKeyOnboardingModal behavior so one-time bootstrap secrets are shown and acknowledged safely.
 */
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { EncryptionKeyOnboardingModal } from './EncryptionKeyOnboardingModal';

const fetchEncryptionKeyStatusMock = vi.fn();
const acknowledgeEncryptionKeyMock = vi.fn();

vi.mock('../api/client', () => ({
  fetchEncryptionKeyStatus: (signal?: AbortSignal) => fetchEncryptionKeyStatusMock(signal),
  acknowledgeEncryptionKey: () => acknowledgeEncryptionKeyMock(),
}));

const pendingKeyStatus = {
  active_key_id: 'k-20261018-11223344',
  key_ids: ['k-20261018-11223344'],
  acknowledged: false,
  managed_by_env: false,
  pending_secret: 'super-secret-value-12345',
  env_snippet:
    'THEIA_ENCRYPTION_KEY_ID=k-20261018-11223344\nTHEIA_ENCRYPTION_KEYS=k-20261018-11223344=super-secret-value-12345',
};

describe('EncryptionKeyOnboardingModal', () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  afterEach(() => {
    vi.useRealTimers();
    vi.restoreAllMocks();
  });

  it('does not render when key is already acknowledged', async () => {
    fetchEncryptionKeyStatusMock.mockResolvedValueOnce({
      active_key_id: 'k-20261018-11223344',
      key_ids: ['k-20261018-11223344'],
      acknowledged: true,
      managed_by_env: false,
    });

    render(<EncryptionKeyOnboardingModal enabled={true} />);

    await waitFor(() => {
      expect(fetchEncryptionKeyStatusMock).toHaveBeenCalledOnce();
    });
    expect(screen.queryByText('Save Your Credential Encryption Key')).not.toBeInTheDocument();
  });

  it('renders pending secret with glossary-aligned copy and hides modal after acknowledgement', async () => {
    fetchEncryptionKeyStatusMock.mockResolvedValueOnce(pendingKeyStatus);
    acknowledgeEncryptionKeyMock.mockResolvedValueOnce({
      active_key_id: 'k-20261018-11223344',
      key_ids: ['k-20261018-11223344'],
      acknowledged: true,
      managed_by_env: false,
    });

    render(<EncryptionKeyOnboardingModal enabled={true} />);

    await waitFor(() => {
      expect(screen.getByText('Save Your Credential Encryption Key')).toBeInTheDocument();
    });
    expect(screen.getByText(/super-secret-value-12345/)).toBeInTheDocument();
    expect(
      screen.getByRole('button', { name: 'Download Credential Encryption Key File (.txt)' }),
    ).toBeInTheDocument();
    expect(screen.queryByText(/Recovery File/i)).not.toBeInTheDocument();

    const confirmBtn = screen.getByRole('button', { name: 'I Saved the Key' });
    expect(confirmBtn).toBeDisabled();

    fireEvent.click(screen.getByRole('checkbox'));
    expect(confirmBtn).not.toBeDisabled();

    fireEvent.click(confirmBtn);

    await waitFor(() => {
      expect(acknowledgeEncryptionKeyMock).toHaveBeenCalledOnce();
      expect(screen.queryByText('Save Your Credential Encryption Key')).not.toBeInTheDocument();
    });
  });

  it('does not re-fetch on inline onStatusChange changes, passes AbortSignal, and clears secret when disabled', async () => {
    let resolveSecondFetch: ((value: typeof pendingKeyStatus) => void) | null = null;
    fetchEncryptionKeyStatusMock.mockResolvedValueOnce(pendingKeyStatus).mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          resolveSecondFetch = resolve;
        }),
    );

    const onStatusChange1 = vi.fn();
    const onStatusChange2 = vi.fn();
    const { rerender, unmount } = render(
      <EncryptionKeyOnboardingModal enabled={true} onStatusChange={onStatusChange1} />,
    );

    await waitFor(() => {
      expect(screen.getByText('Save Your Credential Encryption Key')).toBeInTheDocument();
    });
    expect(fetchEncryptionKeyStatusMock).toHaveBeenCalledTimes(1);
    const firstSignal = fetchEncryptionKeyStatusMock.mock.calls[0]?.[0] as AbortSignal;
    expect(firstSignal).toBeInstanceOf(AbortSignal);
    expect(firstSignal.aborted).toBe(false);
    expect(onStatusChange1).toHaveBeenCalledWith(pendingKeyStatus);

    // Re-rendering with a fresh callback must not trigger a second fetch.
    rerender(<EncryptionKeyOnboardingModal enabled={true} onStatusChange={onStatusChange2} />);
    expect(fetchEncryptionKeyStatusMock).toHaveBeenCalledTimes(1);

    // Disabling must clear the retained secret so re-enabling does not flash stale secret before the new fetch settles.
    rerender(<EncryptionKeyOnboardingModal enabled={false} onStatusChange={onStatusChange2} />);
    expect(screen.queryByText('Save Your Credential Encryption Key')).not.toBeInTheDocument();
    expect(firstSignal.aborted).toBe(true);

    rerender(<EncryptionKeyOnboardingModal enabled={true} onStatusChange={onStatusChange2} />);
    expect(fetchEncryptionKeyStatusMock).toHaveBeenCalledTimes(2);
    expect(screen.queryByText(/super-secret-value-12345/)).not.toBeInTheDocument();

    const secondSignal = fetchEncryptionKeyStatusMock.mock.calls[1]?.[0] as AbortSignal;
    expect(secondSignal.aborted).toBe(false);

    unmount();
    expect(secondSignal.aborted).toBe(true);
    // Resolving after abort must be ignored safely.
    resolveSecondFetch?.(pendingKeyStatus);
  });

  it('clears copy timeout on re-click and unmount, and handles plain-HTTP fallback and copy error', async () => {
    const clipboardDescriptor = Object.getOwnPropertyDescriptor(navigator, 'clipboard');
    const execCommandDescriptor = Object.getOwnPropertyDescriptor(document, 'execCommand');
    const execCommandMock = vi.fn(() => true);

    Object.defineProperty(navigator, 'clipboard', {
      configurable: true,
      value: undefined,
    });
    Object.defineProperty(document, 'execCommand', {
      configurable: true,
      value: execCommandMock,
    });

    try {
      fetchEncryptionKeyStatusMock.mockResolvedValueOnce(pendingKeyStatus);
      const { unmount } = render(<EncryptionKeyOnboardingModal enabled={true} />);

      await waitFor(() => {
        expect(screen.getByText('Save Your Credential Encryption Key')).toBeInTheDocument();
      });

      vi.useFakeTimers();

      // Fallback via execCommand succeeds on plain-HTTP when navigator.clipboard is unavailable.
      await act(async () => {
        fireEvent.click(screen.getByRole('button', { name: 'Copy Key' }));
      });
      expect(execCommandMock).toHaveBeenCalledWith('copy');
      expect(screen.getByRole('button', { name: 'Copied!' })).toBeInTheDocument();

      // Re-clicking resets the 2s timer.
      act(() => {
        vi.advanceTimersByTime(1500);
      });
      await act(async () => {
        fireEvent.click(screen.getByRole('button', { name: 'Copied!' }));
      });
      act(() => {
        vi.advanceTimersByTime(1500);
      });
      expect(screen.getByRole('button', { name: 'Copied!' })).toBeInTheDocument();

      act(() => {
        vi.advanceTimersByTime(600);
      });
      expect(screen.getByRole('button', { name: 'Copy Key' })).toBeInTheDocument();

      // If fallback also fails, surface an inline error directing manual copy.
      execCommandMock.mockReturnValueOnce(false);
      await act(async () => {
        fireEvent.click(screen.getByRole('button', { name: 'Copy Key' }));
      });
      expect(screen.getByRole('alert')).toHaveTextContent(/copy the key manually/i);

      // Copy succeeds again, then unmount before 2s -> pending timer is cleared cleanly.
      const clearTimeoutSpy = vi.spyOn(window, 'clearTimeout');
      execCommandMock.mockReturnValueOnce(true);
      await act(async () => {
        fireEvent.click(screen.getByRole('button', { name: 'Copy Key' }));
      });
      const clearCallsBeforeUnmount = clearTimeoutSpy.mock.calls.length;
      unmount();
      expect(clearTimeoutSpy.mock.calls.length).toBeGreaterThan(clearCallsBeforeUnmount);
    } finally {
      if (clipboardDescriptor) {
        Object.defineProperty(navigator, 'clipboard', clipboardDescriptor);
      } else {
        delete (navigator as { clipboard?: unknown }).clipboard;
      }
      if (execCommandDescriptor) {
        Object.defineProperty(document, 'execCommand', execCommandDescriptor);
      } else {
        delete (document as { execCommand?: unknown }).execCommand;
      }
    }
  });

  it('defers URL.revokeObjectURL on download and uses Credential Encryption Key file header', async () => {
    const createObjectURLSpy = vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:mock-key');
    const revokeObjectURLSpy = vi.spyOn(URL, 'revokeObjectURL').mockImplementation(() => undefined);
    const clickSpy = vi
      .spyOn(HTMLAnchorElement.prototype, 'click')
      .mockImplementation(() => undefined);

    fetchEncryptionKeyStatusMock.mockResolvedValueOnce(pendingKeyStatus);
    render(<EncryptionKeyOnboardingModal enabled={true} />);

    await waitFor(() => {
      expect(screen.getByText('Save Your Credential Encryption Key')).toBeInTheDocument();
    });

    vi.useFakeTimers();

    fireEvent.click(
      screen.getByRole('button', { name: 'Download Credential Encryption Key File (.txt)' }),
    );

    expect(createObjectURLSpy).toHaveBeenCalledOnce();
    const blobArg = createObjectURLSpy.mock.calls[0]?.[0] as Blob;
    expect(blobArg).toBeInstanceOf(Blob);
    expect(clickSpy).toHaveBeenCalledOnce();
    expect(revokeObjectURLSpy).not.toHaveBeenCalled();

    act(() => {
      vi.advanceTimersByTime(1000);
    });
    expect(revokeObjectURLSpy).toHaveBeenCalledWith('blob:mock-key');

    vi.useRealTimers();
    const downloadedText = await blobArg.text();
    expect(downloadedText).toContain('# Theia Credential Encryption Key File');
    expect(downloadedText).not.toContain('Recovery File');
  });

  it('moves initial focus into the dialog, traps Tab/Shift+Tab, and does not dismiss on Escape', async () => {
    fetchEncryptionKeyStatusMock.mockResolvedValueOnce(pendingKeyStatus);
    render(<EncryptionKeyOnboardingModal enabled={true} />);

    await waitFor(() => {
      expect(screen.getByRole('dialog')).toBeInTheDocument();
    });

    const copyBtn = screen.getByRole('button', { name: 'Copy Key' });
    const checkbox = screen.getByRole('checkbox');

    // Initial focus moves to the first focusable control inside the dialog.
    expect(copyBtn).toHaveFocus();

    // Shift+Tab from first wraps to last enabled focusable control (checkbox, since submit is disabled).
    fireEvent.keyDown(document, { key: 'Tab', shiftKey: true });
    expect(checkbox).toHaveFocus();

    // Tab from last wraps back to first focusable control.
    fireEvent.keyDown(document, { key: 'Tab' });
    expect(copyBtn).toHaveFocus();

    // Pressing Escape must NOT dismiss the onboarding dialog.
    fireEvent.keyDown(document, { key: 'Escape' });
    expect(screen.getByRole('dialog')).toBeInTheDocument();

    // Memo check.
    expect((EncryptionKeyOnboardingModal as unknown as { $$typeof?: symbol }).$$typeof).toBe(
      Symbol.for('react.memo'),
    );
  });
});
