import { describe, it, expect } from 'vitest';
import { render, screen } from '@testing-library/react';
import { ModelsDiff } from './ModelsDiff';

describe('ModelsDiff', () => {
  it('categorizes models into three groups', () => {
    const systemModels = ['gpt-4', 'gpt-3.5-turbo'];
    const upstreamModels = ['gpt-4', 'gpt-3.5-turbo', 'gpt-4-turbo'];

    render(<ModelsDiff systemModels={systemModels} upstreamModels={upstreamModels} />);

    expect(screen.getByText(/共有模型/)).toBeInTheDocument();
    expect(screen.getByText(/上游侧独有/)).toBeInTheDocument();
    expect(screen.getByText('gpt-4-turbo')).toBeInTheDocument();
  });

  it('handles null upstream models', () => {
    const systemModels = ['gpt-4'];

    render(<ModelsDiff systemModels={systemModels} upstreamModels={null} />);

    expect(screen.getByText('gpt-4')).toBeInTheDocument();
    expect(screen.queryByText(/上游侧独有/)).not.toBeInTheDocument();
  });
});
