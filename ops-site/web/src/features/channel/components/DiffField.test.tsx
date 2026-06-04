import { describe, it, expect } from 'vitest';
import { render, screen } from '@testing-library/react';
import { DiffField } from './DiffField';

describe('DiffField', () => {
  it('renders equal values without badges', () => {
    render(<DiffField label="Region" systemValue="us-east-1" upstreamValue="us-east-1" />);

    expect(screen.getByText('Region')).toBeInTheDocument();
    const values = screen.getAllByText('us-east-1');
    expect(values).toHaveLength(2);
    values.forEach(value => {
      expect(value).toHaveClass('text-gray-900');
      expect(value).not.toHaveClass('text-red-600');
    });
    expect(screen.queryByText('系统侧独有')).not.toBeInTheDocument();
  });

  it('renders conflict with red text', () => {
    render(<DiffField label="Region" systemValue="us-east-1" upstreamValue="eu-west-1" />);

    const systemValue = screen.getByText('us-east-1');
    const upstreamValue = screen.getByText('eu-west-1');

    expect(systemValue).toHaveClass('text-red-600');
    expect(upstreamValue).toHaveClass('text-red-600');
  });

  it('renders system-only with badge', () => {
    render(<DiffField label="MaxTokens" systemValue={null} upstreamValue="4096" />);

    expect(screen.getByText('4096')).toBeInTheDocument();
    expect(screen.getByText('—')).toBeInTheDocument();
    expect(screen.getByText('上游侧独有')).toBeInTheDocument();
  });

  it('renders upstream unavailable with tooltip', () => {
    render(<DiffField label="Region" systemValue="us-east-1" upstreamValue={null} />);

    expect(screen.getByText('us-east-1')).toBeInTheDocument();
    expect(screen.getByText(/unavailable/)).toBeInTheDocument();
    const helpIcon = screen.getByText(/unavailable/).querySelector('svg');
    expect(helpIcon).toBeInTheDocument();
  });
});
