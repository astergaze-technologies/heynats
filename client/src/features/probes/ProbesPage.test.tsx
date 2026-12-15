import { fireEvent, render, screen, within } from '@testing-library/react';
import { delay, HttpResponse, http } from 'msw';
import { beforeEach, expect, test, vi } from 'vitest';
import type { ProbeResult } from '@/lib/api';
import { server } from '@/mocks/setup';

const result: ProbeResult = {
  kind: 'request',
  sent: 100,
  ok: 98,
  errors: { timeout: 2 },
  p50_ms: 20.4,
  p90_ms: 22,
  p99_ms: 31.5,
  max_ms: 40,
  min_ms: 19,
  histogram: [
    { up_to_ms: 21.1, count: 60 },
    { up_to_ms: 40, count: 38 },
  ],
  took_ms: 2100,
};

let body: unknown;
beforeEach(() => {
  vi.resetModules();
  body = undefined;
  server.use(
    http.post('/api/nats/probes', async ({ request }) => {
      body = await request.json();
      return HttpResponse.json(result);
    })
  );
});

async function open() {
  window.history.pushState({}, '', '/dashboard/probes');
  const { default: App } = await import('@/App');
  render(<App />);
}

test('request probe shows percentiles, histogram and errors', async () => {
  await open();
  fireEvent.change(await screen.findByLabelText('Subject'), {
    target: { value: 'billing.quote' },
  });
  fireEvent.click(screen.getByRole('button', { name: 'Run probe' }));
  const out = await screen.findByRole('region', { name: 'Probe result' });
  expect(body).toMatchObject({
    kind: 'request',
    subject: 'billing.quote',
    count: 100,
    concurrency: 1,
    timeout_ms: 1000,
  });
  expect(within(out).getByText('20.4 ms')).toBeTruthy();
  expect(within(out).getByText('timeout: 2')).toBeTruthy();
  expect(
    within(out).getByText(/Measured from the HeyNATS host: 98 of 100/)
  ).toBeTruthy();
});

test('jetstream probe asks first and uses a temporary stream', async () => {
  await open();
  fireEvent.click(await screen.findByText('JetStream publish ack'));
  expect(screen.queryByLabelText('Subject')).toBeNull();
  fireEvent.click(screen.getByRole('button', { name: 'Run probe' }));
  const dialog = await screen.findByRole('alertdialog');
  expect(within(dialog).getByText(/temporary memory stream/)).toBeTruthy();
  expect(body).toBeUndefined();
  fireEvent.click(within(dialog).getByRole('button', { name: 'Run probe' }));
  await vi.waitFor(() =>
    expect(body).toMatchObject({ kind: 'jetstream', temp_stream: true })
  );
});

test('cancel aborts a running probe', async () => {
  server.use(
    http.post('/api/nats/probes', async () => {
      await delay('infinite');
      return HttpResponse.json(result);
    })
  );
  await open();
  fireEvent.click(await screen.findByText('Publish round trip'));
  fireEvent.click(screen.getByRole('button', { name: 'Run probe' }));
  fireEvent.click(await screen.findByRole('button', { name: 'Cancel' }));
  expect(await screen.findByText('Probe cancelled.')).toBeTruthy();
});
