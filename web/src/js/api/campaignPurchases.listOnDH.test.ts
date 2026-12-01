import { afterEach, expect, it, vi } from 'vitest';
import { APIClient } from './client';
import '../api';

afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

it('prompts, confirms, and retries a stale List-on-DH attempt in the same click', async () => {
  const client = new APIClient('/api');
  const fetcher = vi.fn()
    .mockResolvedValueOnce(new Response(JSON.stringify({
      error: 'An earlier DH attempt on this card never finished. Clear it and list now?',
      code: 'stale_dh_attempt_confirmation_required',
    }), { status: 409 }))
    .mockResolvedValueOnce(new Response(JSON.stringify({ listed: 1, synced: 1, skipped: 0, total: 1 }), { status: 200 }));
  const confirm = vi.spyOn(window, 'confirm').mockReturnValue(true);
  vi.stubGlobal('fetch', fetcher);

  await expect(client.listPurchaseOnDH('purchase/1')).resolves.toEqual({ listed: 1, synced: 1, skipped: 0, total: 1 });

  expect(confirm).toHaveBeenCalledWith('An earlier DH attempt on this card never finished. Clear it and list now?');
  expect(fetcher).toHaveBeenCalledTimes(2);
  expect(fetcher.mock.calls[1][0]).toBe('/api/purchases/purchase%2F1/list-on-dh?confirmStaleAttempt=true');
});

it('returns a confirmed sold item to stock and lists it in the same click', async () => {
  const client = new APIClient('/api');
  const fetcher = vi.fn()
    .mockResolvedValueOnce(new Response(JSON.stringify({
      error: 'DH shows this card as sold. You have it: return it to stock on DH and list?',
      code: 'dh_inventory_sold',
    }), { status: 409 }))
    .mockResolvedValueOnce(new Response(JSON.stringify({ listed: 1, synced: 1, skipped: 0, total: 1 }), { status: 200 }));
  const confirm = vi.spyOn(window, 'confirm').mockReturnValue(true);
  vi.stubGlobal('fetch', fetcher);

  await expect(client.listPurchaseOnDH('purchase/1')).resolves.toEqual({ listed: 1, synced: 1, skipped: 0, total: 1 });

  expect(confirm).toHaveBeenCalledWith('DH shows this card as sold. You have it: return it to stock on DH and list?');
  expect(fetcher).toHaveBeenCalledTimes(2);
  expect(fetcher.mock.calls[1][0]).toBe('/api/purchases/purchase%2F1/list-on-dh?confirmDHSold=true');
});

it('confirms a failed DH listing, then recreates the inventory in the same click', async () => {
  const client = new APIClient('/api');
  const fetcher = vi.fn()
    .mockResolvedValueOnce(new Response(JSON.stringify({
      error: "DH couldn't list this item. Re-create it on DH and list?",
      code: 'dh_inventory_recreate_confirmation_required',
    }), { status: 409 }))
    .mockResolvedValueOnce(new Response(JSON.stringify({ listed: 1, synced: 1, skipped: 0, total: 1 }), { status: 200 }));
  const confirm = vi.spyOn(window, 'confirm').mockReturnValue(true);
  vi.stubGlobal('fetch', fetcher);

  await expect(client.listPurchaseOnDH('purchase/1')).resolves.toEqual({ listed: 1, synced: 1, skipped: 0, total: 1 });

  expect(confirm).toHaveBeenCalledWith("DH couldn't list this item. Re-create it on DH and list?");
  expect(fetcher.mock.calls[1][0]).toBe('/api/purchases/purchase%2F1/list-on-dh?confirmDHRecreate=true');
});

it('does not prompt again when a confirmed sold retry still reports sold', async () => {
  const client = new APIClient('/api');
  const sold = () => Promise.resolve(new Response(JSON.stringify({
    error: 'DH shows this card as sold. You have it: return it to stock on DH and list?',
    code: 'dh_inventory_sold',
  }), { status: 409 }));
  const fetcher = vi.fn().mockImplementation(sold);
  const confirm = vi.spyOn(window, 'confirm').mockReturnValue(true);
  vi.stubGlobal('fetch', fetcher);

  await expect(client.listPurchaseOnDH('purchase/1')).rejects.toMatchObject({ code: 'dh_inventory_sold' });

  expect(confirm).toHaveBeenCalledTimes(1);
  expect(fetcher).toHaveBeenCalledTimes(2);
});

it('does not clear a stale List-on-DH attempt when the user cancels', async () => {
  const client = new APIClient('/api');
  const stale = new Response(JSON.stringify({
    error: 'An earlier DH attempt on this card never finished. Clear it and list now?',
    code: 'stale_dh_attempt_confirmation_required',
  }), { status: 409 });
  const fetcher = vi.fn().mockResolvedValue(stale);
  vi.spyOn(window, 'confirm').mockReturnValue(false);
  vi.stubGlobal('fetch', fetcher);

  await expect(client.listPurchaseOnDH('purchase/1')).rejects.toMatchObject({
    status: 409,
    code: 'stale_dh_attempt_confirmation_required',
  });
  expect(fetcher).toHaveBeenCalledTimes(1);
});

it.each([
  { name: 'DH returns an uncertain 502', first: () => Promise.resolve(new Response(JSON.stringify({ error: 'DH listing uncertain' }), { status: 502 })) },
  { name: 'the connection drops', first: () => Promise.reject(new TypeError('Connection lost')) },
])('does not replay an unkeyed List-on-DH request when $name', async ({ first }) => {
  const client = new APIClient('/api');
  client.retryDelay = 0;
  client.maxRetries = 3;
  const fetcher = vi.fn().mockImplementationOnce(first)
    .mockResolvedValueOnce(new Response(JSON.stringify({ listed: 1 }), { status: 200 }));
  vi.stubGlobal('fetch', fetcher);

  await expect(client.listPurchaseOnDH('purchase/1')).rejects.toThrow();
  expect(fetcher).toHaveBeenCalledTimes(1);
  expect(fetcher.mock.calls[0][0]).toBe('/api/purchases/purchase%2F1/list-on-dh');
  expect(fetcher.mock.calls[0][1].method).toBe('POST');
});
