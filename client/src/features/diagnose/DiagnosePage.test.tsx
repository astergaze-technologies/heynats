import { fireEvent, render, screen, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { beforeEach, expect, test, vi } from 'vitest';
import type { DeliveryReport } from '@/lib/api';
import { server } from '@/mocks/setup';
import { deliveryMarkdown } from './DiagnosePage';

const report: DeliveryReport = {
  subject: 'orders.eu.1',
  target: 'consumer',
  cause: 'delivering',
  checks: [
    {
      id: 'publish',
      title: 'May publish to orders.eu.1',
      status: 'ok',
      detail: 'Checked for user "app".',
    },
    {
      id: 'stream',
      title: 'A stream captures orders.eu.1',
      status: 'ok',
      detail: 'Stream ORDERS stores it.',
    },
    {
      id: 'filter',
      title: 'Consumer proc filter matches orders.eu.1',
      status: 'ok',
      detail: 'The consumer takes this subject.',
    },
    {
      id: 'delivering',
      title: 'Consumer proc is delivering',
      status: 'fail',
      detail:
        'Consumer ORDERS/proc is paused. It delivers nothing until resumed.',
      evidence: [{ label: 'Pending', value: '12', source: 'JetStream' }],
      fixes: [
        {
          label: 'Resume from the CLI',
          cli: 'nats consumer resume ORDERS proc',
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
    http.post('/api/nats/diagnose/delivery', async ({ request }) => {
      body = await request.json();
      return HttpResponse.json(report);
    })
  );
});

async function open(url: string) {
  window.history.pushState({}, '', url);
  const { default: App } = await import('@/App');
  render(<App />);
}

test('consumer target: sends the fields and marks the cause', async () => {
  await open(
    '/dashboard/diagnose?target=consumer&subject=orders.eu.1&stream=ORDERS'
  );
  fireEvent.change(await screen.findByRole('textbox', { name: 'Consumer' }), {
    target: { value: 'proc' },
  });
  fireEvent.click(screen.getByRole('button', { name: 'Check' }));
  const out = await screen.findByRole('region', { name: 'Checks' });
  expect(body).toEqual({
    target: 'consumer',
    subject: 'orders.eu.1',
    stream: 'ORDERS',
    consumer: 'proc',
  });
  expect(within(out).getByText('Most likely cause')).toBeTruthy();
  expect(
    within(out).getByText('Stopped at: Consumer proc is delivering')
  ).toBeTruthy();
  expect(within(out).getAllByLabelText('passed')).toHaveLength(3);
  expect(
    within(out).getByText('nats consumer resume ORDERS proc')
  ).toBeTruthy();
  expect(window.location.search).toContain('consumer=proc');
});

test('a shared link with run=1 checks straight away', async () => {
  await open('/dashboard/diagnose?target=subscriber&subject=orders.eu.1&run=1');
  await screen.findByRole('region', { name: 'Checks' });
  expect(body).toEqual({ target: 'subscriber', subject: 'orders.eu.1' });
});

test('kv target asks for bucket and key', async () => {
  await open('/dashboard/diagnose?target=kv');
  expect(await screen.findByLabelText('Bucket')).toBeTruthy();
  expect(screen.queryByLabelText('Subject')).toBeNull();
  expect(
    (screen.getByRole('button', { name: 'Check' }) as HTMLButtonElement)
      .disabled
  ).toBe(true);
});

test('markdown names the cause and lists fixes', () => {
  const md = deliveryMarkdown(report);
  expect(md).toContain('Most likely cause: Consumer ORDERS/proc is paused');
  expect(md).toContain('- ✗ Consumer proc is delivering');
  expect(md).toContain('`nats consumer resume ORDERS proc`');
});
