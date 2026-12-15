import { act, fireEvent, render, screen } from '@testing-library/react';
import { beforeEach, expect, test, vi } from 'vitest';
import { perMinute } from './useEvents';

let source: { onmessage?: (e: { data: string }) => void } | undefined;

beforeEach(() => {
  vi.resetModules();
  vi.stubGlobal(
    'EventSource',
    class {
      onmessage?: (e: { data: string }) => void;
      constructor() {
        source = this;
      }
      close() {}
    }
  );
});

async function open(url: string) {
  window.history.pushState({}, '', url);
  const { default: App } = await import('@/App');
  render(<App />);
}

const push = (e: object) =>
  act(() => source?.onmessage?.({ data: JSON.stringify(e) }));

test('lists events newest first and appends live ones', async () => {
  await open('/dashboard/events');
  const rows = await screen.findAllByRole('listitem');
  expect(rows[0].textContent).toContain('hit max deliveries');
  push({
    id: 4,
    type: 'stream.deleted',
    time: new Date().toISOString(),
    stream: 'ORDERS',
    summary: 'Stream ORDERS deleted',
  });
  expect(await screen.findByText('Stream ORDERS deleted')).toBeTruthy();
});

test('filters live in the URL', async () => {
  await open('/dashboard/events?type=client.connect');
  expect(await screen.findByText('worker connected to n1')).toBeTruthy();
  expect(screen.queryByText('Stream ORDERS created')).toBeNull();
  fireEvent.change(screen.getByLabelText('Filter by type'), {
    target: { value: '' },
  });
  expect(await screen.findByText('Stream ORDERS created')).toBeTruthy();
  expect(window.location.search).toBe('');
});

test('pause holds the list and counts what arrived', async () => {
  await open('/dashboard/events');
  await screen.findByText('Stream ORDERS created');
  fireEvent.click(screen.getByRole('button', { name: /Pause/ }));
  push({
    id: 5,
    type: 'stream.deleted',
    time: new Date().toISOString(),
    summary: 'Stream X deleted',
  });
  expect(
    await screen.findByRole('button', { name: 'Resume (1 new)' })
  ).toBeTruthy();
  expect(screen.queryByText('Stream X deleted')).toBeNull();
  fireEvent.click(screen.getByRole('button', { name: /Resume/ }));
  expect(await screen.findByText('Stream X deleted')).toBeTruthy();
});

test('perMinute counts only the last minute', () => {
  const now = Date.parse('2026-12-14T10:01:30Z');
  const at = (t: string) => ({ id: 0, type: 'x', summary: '', time: t });
  expect(
    perMinute([at('2026-12-14T10:00:00Z'), at('2026-12-14T10:01:00Z')], now)
  ).toBe(1);
});
