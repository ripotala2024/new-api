import { describe, it, expect } from 'vitest';
import { render, screen, fireEvent, within } from '@testing-library/react';
import { useState } from 'react';
import type { ColumnDef, SortingState } from '@tanstack/react-table';
import { DataTable } from './DataTable';

interface Row { id: number; name: string; latency: number; }
const columns: ColumnDef<Row>[] = [
  { accessorKey: 'name', header: '名称' },
  { accessorKey: 'latency', header: '响应', enableSorting: true },
];
const data: Row[] = [
  { id: 1, name: 'A', latency: 300 },
  { id: 2, name: 'B', latency: 100 },
];

function Harness() {
  const [sorting, setSorting] = useState<SortingState>([]);
  return <DataTable columns={columns} data={data} rowKey={(r) => r.id} sorting={sorting} onSortingChange={setSorting} />;
}

describe('DataTable', () => {
  it('renders rows', () => {
    render(<DataTable columns={columns} data={data} rowKey={(r) => r.id} />);
    expect(screen.getByText('A')).toBeInTheDocument();
    expect(screen.getByText('B')).toBeInTheDocument();
  });

  it('sorts when sortable header clicked (number column desc-first)', () => {
    render(<Harness />);
    fireEvent.click(screen.getByText('响应'));
    const rows = screen.getAllByRole('row').slice(1); // skip header
    expect(within(rows[0]).getByText('300')).toBeInTheDocument();
  });

  it('shows skeleton when loading', () => {
    render(<DataTable columns={columns} data={[]} rowKey={(r) => r.id} loading />);
    expect(screen.getByTestId('datatable-skeleton')).toBeInTheDocument();
  });

  it('shows empty state when no data', () => {
    render(<DataTable columns={columns} data={[]} rowKey={(r) => r.id} emptyMessage="无渠道" />);
    expect(screen.getByText('无渠道')).toBeInTheDocument();
  });

  it('renders sub row only for the expanded key', () => {
    const { rerender } = render(
      <DataTable
        columns={columns}
        data={data}
        rowKey={(r) => r.id}
        expandedKey={null}
        renderSubRow={(r) => <div>详情-{r.name}</div>}
      />,
    );
    expect(screen.queryByText('详情-A')).not.toBeInTheDocument();

    rerender(
      <DataTable
        columns={columns}
        data={data}
        rowKey={(r) => r.id}
        expandedKey={1}
        renderSubRow={(r) => <div>详情-{r.name}</div>}
      />,
    );
    expect(screen.getByText('详情-A')).toBeInTheDocument();
    expect(screen.queryByText('详情-B')).not.toBeInTheDocument();
  });
});
