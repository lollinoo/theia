/**
 * Exercises Theia's canonical Pine Spec Sheet UI primitives (Button, Badge, StatusBadge,
 * FormControls, Sheet, Tabs, Feedback) to ensure accessibility and styling contracts hold.
 */
import { fireEvent, render, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import {
  AreaTag,
  Badge,
  Button,
  EmptyState,
  FormField,
  IconButton,
  InlineNotice,
  Input,
  PageHeader,
  Select,
  Sheet,
  SheetHeader,
  Skeleton,
  SpecRow,
  StatusBadge,
  StatusGlyph,
  Tabs,
  Textarea,
  toneForOperationalStatus,
} from './index';

describe('Theia UI design system primitives', () => {
  it('renders Button variants, sizes, and loading lock state', () => {
    const onClick = vi.fn();
    const { rerender } = render(
      <Button variant="primary" size="sm" onClick={onClick}>
        Save
      </Button>,
    );

    const btn = screen.getByRole('button', { name: 'Save' });
    expect(btn.className).toContain('bg-primary');
    fireEvent.click(btn);
    expect(onClick).toHaveBeenCalledTimes(1);

    rerender(
      <Button variant="danger" loading onClick={onClick}>
        Delete
      </Button>,
    );
    const loadingBtn = screen.getByRole('button', { name: 'Delete' });
    expect(loadingBtn).toBeDisabled();
    expect(loadingBtn).toHaveAttribute('aria-busy', 'true');
  });

  it('renders IconButton with active highlight', () => {
    render(
      <IconButton aria-label="Edit mode" active>
        E
      </IconButton>,
    );
    const button = screen.getByRole('button', { name: 'Edit mode' });
    expect(button.className).toContain('text-primary');
  });

  it('renders distinct color-blind-safe StatusGlyph shapes and StatusBadge tones', () => {
    const statuses = ['up', 'warning', 'probing', 'critical', 'down', 'unknown'] as const;
    for (const status of statuses) {
      const { container, unmount } = render(<StatusBadge status={status} label={status} />);
      expect(container.querySelector('svg')).not.toBeNull();
      expect(screen.getByText(status)).toBeInTheDocument();
      unmount();
    }

    expect(toneForOperationalStatus('active')).toBe('ok');
    expect(toneForOperationalStatus('expired')).toBe('warning');
    expect(toneForOperationalStatus('revoked')).toBe('down');
    expect(toneForOperationalStatus('unmonitored')).toBe('neutral');

    const { container } = render(
      <>
        <StatusGlyph status="up" />
        <Badge mono>10.0.0.1</Badge>
        <AreaTag name="Core POP" color="#3cc496" />
      </>,
    );
    expect(container.querySelector('circle')).not.toBeNull();
    expect(screen.getByText('10.0.0.1')).toBeInTheDocument();
    expect(screen.getByText('Core POP')).toBeInTheDocument();
  });

  it('renders accessible FormControls and FormField error states', () => {
    render(
      <FormField label="Router IP" htmlFor="router-ip" error="Invalid IPv4" required>
        <Input id="router-ip" mono hasError defaultValue="999.1.1.1" />
      </FormField>,
    );

    const input = screen.getByLabelText(/Router IP/);
    expect(input).toHaveAttribute('aria-invalid', 'true');
    expect(input.className).toContain('font-mono');
    expect(screen.getByRole('alert')).toHaveTextContent('Invalid IPv4');

    render(
      <FormField label="Profile" htmlFor="profile-select" hint="Optional override">
        <Select id="profile-select" defaultValue="v2c">
          <option value="v2c">SNMP v2c</option>
        </Select>
      </FormField>,
    );
    expect(screen.getByText('Optional override')).toBeInTheDocument();

    render(<Textarea aria-label="Notes" mono defaultValue="Backhaul link" />);
    expect(screen.getByLabelText('Notes').className).toContain('font-mono');
  });

  it('renders Sheet, SheetHeader, SpecRow, and PageHeader primitives', () => {
    render(
      <div>
        <PageHeader title="Topology Hub" description="Saved maps and areas" />
        <Sheet>
          <SheetHeader title="Router Specs" description="Live hardware metadata" />
          <SpecRow label="Management IP" value="10.20.0.1" mono />
        </Sheet>
      </div>,
    );

    expect(screen.getByRole('heading', { name: 'Topology Hub' })).toBeInTheDocument();
    expect(screen.getByRole('heading', { name: 'Router Specs' })).toBeInTheDocument();
    expect(screen.getByText('10.20.0.1').className).toContain('font-mono');
  });

  it('supports keyboard navigation across Tabs', () => {
    const onChange = vi.fn();
    render(
      <Tabs
        ariaLabel="Admin sections"
        activeId="overview"
        onChange={onChange}
        tabs={[
          { id: 'overview', label: 'Overview' },
          { id: 'users', label: 'Users', badge: 4 },
          { id: 'audit', label: 'Audit Logs' },
        ]}
      />,
    );

    const overviewTab = screen.getByRole('tab', { name: 'Overview' });
    fireEvent.keyDown(overviewTab, { key: 'ArrowRight' });
    expect(onChange).toHaveBeenCalledWith('users');

    fireEvent.keyDown(overviewTab, { key: 'End' });
    expect(onChange).toHaveBeenCalledWith('audit');

    fireEvent.keyDown(overviewTab, { key: 'Home' });
    expect(onChange).toHaveBeenCalledWith('overview');
  });

  it('renders InlineNotice, EmptyState, and Skeleton feedback components', () => {
    const { container } = render(
      <div>
        <InlineNotice tone="error" title="Backup failed">
          Device unreachable via SFTP.
        </InlineNotice>
        <InlineNotice tone="ok">Settings saved.</InlineNotice>
        <EmptyState
          title="No saved maps"
          description="Create a saved map to curate operational views."
          action={<Button variant="primary">Create map</Button>}
        />
        <Skeleton className="h-4 w-32" />
      </div>,
    );

    expect(screen.getByRole('alert')).toHaveTextContent('Backup failed');
    expect(screen.getByRole('status')).toHaveTextContent('Settings saved.');
    expect(screen.getByText('No saved maps')).toBeInTheDocument();
    expect(container.querySelector('.animate-pulse')).not.toBeNull();
  });
});
