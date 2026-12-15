import { fireEvent, render, screen, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { beforeEach, expect, test, vi } from 'vitest';
import { server } from '@/mocks/setup';

beforeEach(() => vi.resetModules());

async function open() {
  window.history.pushState({}, '', '/dashboard/dead-letters');
  const { default: App } = await import('@/App');
  render(<App />);
}

test('lists dead letters and inspects one', async () => {
  await open();
  expect(await screen.findByText('orders.eu.created')).toBeTruthy();
  expect(screen.getByText('no longer in stream')).toBeTruthy();
  expect(
    (screen.getByLabelText('Select ORDERS/7') as HTMLInputElement).disabled
  ).toBe(true);
  expect(screen.getByText(/only since HeyNATS started listening/)).toBeTruthy();

  fireEvent.click(screen.getByText('orders.eu.created'));
  const msg = screen.getByRole('region', { name: 'Message' });
  expect(within(msg).getByText('Tenant')).toBeTruthy();
});

test('republishes the selected message after confirming', async () => {
  let body: unknown;
  server.use(
    http.post('/api/nats/dead-letters/republish', async ({ request }) => {
      body = await request.json();
      return HttpResponse.json({ done: 1, failed: [] });
    })
  );
  await open();
  fireEvent.click(await screen.findByLabelText('Select ORDERS/42'));
  fireEvent.click(screen.getByRole('button', { name: 'Republish' }));
  const dialog = await screen.findByRole('alertdialog');
  fireEvent.change(within(dialog).getByPlaceholderText('original subject'), {
    target: { value: 'orders.retry' },
  });
  fireEvent.click(within(dialog).getByRole('button', { name: 'Republish' }));
  await vi.waitFor(() =>
    expect(body).toEqual({
      items: [{ stream: 'ORDERS', seq: 42 }],
      subject: 'orders.retry',
    })
  );
});

test('capture history previews the stream before creating it', async () => {
  let created = false;
  server.use(
    http.post('/api/nats/dead-letters/capture', () => {
      created = true;
      return HttpResponse.json({ captured: true });
    })
  );
  await open();
  fireEvent.click(
    await screen.findByRole('button', { name: /Capture history/ })
  );
  const dialog = await screen.findByRole('alertdialog');
  expect(
    within(dialog).getByText('$JS.EVENT.ADVISORY.CONSUMER.MAX_DELIVERIES.>')
  ).toBeTruthy();
  expect(within(dialog).getByText(/kept 30 days, up to 64/)).toBeTruthy();
  expect(created).toBe(false);
  fireEvent.click(
    within(dialog).getByRole('button', { name: 'Create stream' })
  );
  await vi.waitFor(() => expect(created).toBe(true));
});
