import { fireEvent, render, screen, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { beforeEach, expect, test, vi } from 'vitest';
import type { TraceResult } from '@/lib/api';
import capabilities from '@/mocks/fixtures/capabilities.json';
import { server } from '@/mocks/setup';
import { micros } from './TracePage';

const result: TraceResult = {
  trace_only: true,
  delivered: 1,
  servers: ['n2'],
  summary: 'Would be delivered to 1 subscriber on 1 server',
  hops: [
    {
      server: 'n1',
      steps: [
        {
          type: 'in',
          ts: '2026-12-15T10:00:00.000100Z',
          kind: 0,
          name: 'web',
          acc: 'APP',
          subj: 'orders.1',
        },
        {
          type: 'eg',
          ts: '2026-12-15T10:00:00.000300Z',
          kind: 1,
          name: 'n2',
          hop: '1',
        },
      ],
    },
    {
      server: 'n2',
      hop: '1',
      steps: [
        {
          type: 'in',
          ts: '2026-12-15T10:00:00.001100Z',
          kind: 1,
          acc: 'APP',
          subj: 'orders.1',
        },
        {
          type: 'eg',
          ts: '2026-12-15T10:00:00.001200Z',
          kind: 0,
          name: 'worker',
          sub: 'orders.>',
        },
      ],
    },
  ],
};

let body: unknown;
beforeEach(() => {
  vi.resetModules();
  body = undefined;
  server.use(
    http.post('/api/nats/trace', async ({ request }) => {
      body = await request.json();
      return HttpResponse.json(result);
    })
  );
});

async function open() {
  window.history.pushState({}, '', '/dashboard/trace?subject=orders.1');
  const { default: App } = await import('@/App');
  render(<App />);
}

test('trace only: shows the summary and each hop', async () => {
  await open();
  fireEvent.click(await screen.findByRole('button', { name: 'Trace' }));
  const out = await screen.findByRole('region', { name: 'Trace result' });
  expect(within(out).getByText(result.summary)).toBeTruthy();
  expect(within(out).getByText('Out over route "n2" to hop 1')).toBeTruthy();
  expect(
    within(out).getByText('Out to client "worker" on orders.>')
  ).toBeTruthy();
  expect(within(out).getByText('+1.00ms')).toBeTruthy();
  expect(body).toMatchObject({ subject: 'orders.1', deliver: false });
});

test('a real message needs confirming first', async () => {
  await open();
  fireEvent.click(await screen.findByLabelText(/Trace only/));
  fireEvent.click(screen.getByRole('button', { name: 'Send and trace' }));
  const dialog = await screen.findByRole('alertdialog');
  expect(body).toBeUndefined();
  fireEvent.click(
    within(dialog).getByRole('button', { name: 'Send and trace' })
  );
  await vi.waitFor(() => expect(body).toMatchObject({ deliver: true }));
});

test('older servers see why it is unavailable', async () => {
  server.use(
    http.get('/api/nats/capabilities', () =>
      HttpResponse.json({
        ...capabilities,
        features: {
          ...capabilities.features,
          trace: { ok: false, reason: 'Requires NATS 2.11' },
        },
      })
    )
  );
  await open();
  expect(await screen.findByText('Requires NATS 2.11')).toBeTruthy();
});

test('micros keeps sub-millisecond digits', () => {
  expect(
    micros('2026-12-15T10:00:00.001200999Z') -
      micros('2026-12-15T10:00:00.000100Z')
  ).toBe(1100);
});
