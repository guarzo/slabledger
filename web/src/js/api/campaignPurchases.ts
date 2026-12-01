/**
 * Purchase-related API methods: CRUD, price overrides, AI suggestions, cert lookup, quick-add
 */

import type {
  Purchase, Sale, CreateSaleInput,
  QuickAddRequest, SaleByCertResponse, ConfirmReturnRequest, ConfirmedReturnState, DHSaleCheck,
} from '../../types/campaigns';
import type { PriceHint } from '../../types/pricing';
import { APIClient, isAPIError } from './client';

declare module './client' {
  interface APIClient {
    // Purchases
    deletePurchase(campaignId: string, purchaseId: string, confirmFailedListing?: boolean): Promise<void>;

    // Sales
    createSale(campaignId: string, input: CreateSaleInput): Promise<Sale>;
    deleteSale(campaignId: string, purchaseId: string, expectedSaleId?: string): Promise<void>;
    getSaleByCert(cert: string): Promise<SaleByCertResponse>;
    getConfirmedReturnState(purchaseId: string): Promise<ConfirmedReturnState>;
    getDHSaleCheck(purchaseId: string): Promise<DHSaleCheck>;
    confirmPurchaseReturn(purchaseId: string, request: ConfirmReturnRequest): Promise<ConfirmedReturnState>;

    // Quick-add
    quickAddPurchase(campaignId: string, req: QuickAddRequest): Promise<Purchase>;

    // Price override & AI suggestion
    setPriceOverride(purchaseId: string, priceCents: number, source: string): Promise<void>;
    clearPriceOverride(purchaseId: string): Promise<void>;
    acceptAISuggestion(purchaseId: string): Promise<void>;
    dismissAISuggestion(purchaseId: string): Promise<void>;

    // DH listing (manual transition from in_stock to listed)
    listPurchaseOnDH(purchaseId: string): Promise<{ listed: number; synced: number; skipped: number; total: number }>;

    // Bulk sales
    createBulkSales(campaignId: string, saleChannel: string, saleDate: string, items: import('../../types/campaigns').BulkSaleItemInput[]): Promise<import('../../types/campaigns').BulkSaleResult>;

    // Price hints
    savePriceHint(hint: PriceHint): Promise<{ status: string }>;
  }
}

const proto = APIClient.prototype;

proto.deletePurchase = async function (this: APIClient, campaignId: string, purchaseId: string, confirmFailedListing = false): Promise<void> {
  await this.deleteResource(`/campaigns/${encodeURIComponent(campaignId)}/purchases/${encodeURIComponent(purchaseId)}${confirmFailedListing ? '?confirmFailedListing=true' : ''}`);
};

proto.createSale = async function (this: APIClient, campaignId: string, input: CreateSaleInput): Promise<Sale> {
  return this.post<Sale>(`/campaigns/${encodeURIComponent(campaignId)}/sales`, input);
};

proto.deleteSale = async function (this: APIClient, campaignId: string, purchaseId: string, expectedSaleId?: string): Promise<void> {
  const query = expectedSaleId ? `?expectedSaleId=${encodeURIComponent(expectedSaleId)}` : '';
  await this.deleteResource(`/campaigns/${encodeURIComponent(campaignId)}/purchases/${encodeURIComponent(purchaseId)}/sale${query}`);
};

proto.getSaleByCert = async function (this: APIClient, cert: string): Promise<SaleByCertResponse> {
  return this.get<SaleByCertResponse>(`/sales/by-cert/${encodeURIComponent(cert)}`);
};

proto.getConfirmedReturnState = async function (this: APIClient, purchaseId: string): Promise<ConfirmedReturnState> {
  return this.get<ConfirmedReturnState>(`/purchases/${encodeURIComponent(purchaseId)}/confirmed-return`);
};

proto.getDHSaleCheck = async function (this: APIClient, purchaseId: string): Promise<DHSaleCheck> {
  return this.get<DHSaleCheck>(`/purchases/${encodeURIComponent(purchaseId)}/dh-sale-check`);
};

proto.confirmPurchaseReturn = async function (this: APIClient, purchaseId: string, request: ConfirmReturnRequest): Promise<ConfirmedReturnState> {
  const endpoint = `/purchases/${encodeURIComponent(purchaseId)}/confirm-return`;
  if (request.operationId) return this.post<ConfirmedReturnState>(endpoint, request);
  // A new return has no server-issued operation ID yet. A lost response or 5xx
  // may mean the mutation ran; start on the final transport attempt so the hook
  // reads durable state before any further POST. Keyed replays keep normal retry.
  const response = await this.fetchWithRetry(`${this.baseURL}${endpoint}`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(request),
  }, this.maxRetries);
  return response.json();
};

proto.quickAddPurchase = async function (this: APIClient, campaignId: string, req: QuickAddRequest): Promise<Purchase> {
  return this.post<Purchase>(`/campaigns/${encodeURIComponent(campaignId)}/purchases/quick-add`, req);
};

proto.setPriceOverride = async function (this: APIClient, purchaseId: string, priceCents: number, source: string): Promise<void> {
  const response = await this.fetchWithRetry(
    `${this.baseURL}/purchases/${encodeURIComponent(purchaseId)}/price-override`,
    {
      method: 'PATCH',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ priceCents, source }),
    }
  );
  await this.expectNoContent(response);
};

proto.clearPriceOverride = async function (this: APIClient, purchaseId: string): Promise<void> {
  const response = await this.fetchWithRetry(
    `${this.baseURL}/purchases/${encodeURIComponent(purchaseId)}/price-override`,
    { method: 'DELETE' }
  );
  await this.expectNoContent(response);
};

proto.acceptAISuggestion = async function (this: APIClient, purchaseId: string): Promise<void> {
  const response = await this.fetchWithRetry(
    `${this.baseURL}/purchases/${encodeURIComponent(purchaseId)}/accept-ai-suggestion`,
    { method: 'POST' },
  );
  await this.expectNoContent(response);
};

proto.dismissAISuggestion = async function (this: APIClient, purchaseId: string): Promise<void> {
  const response = await this.fetchWithRetry(
    `${this.baseURL}/purchases/${encodeURIComponent(purchaseId)}/ai-suggestion`,
    { method: 'DELETE' }
  );
  await this.expectNoContent(response);
};

proto.listPurchaseOnDH = async function (this: APIClient, purchaseId: string): Promise<{ listed: number; synced: number; skipped: number; total: number }> {
  const endpoint = `${this.baseURL}/purchases/${encodeURIComponent(purchaseId)}/list-on-dh`;
  const confirmed = { stale: false, sold: false, recreate: false };
  const list = async () => {
    const query = new URLSearchParams();
    if (confirmed.stale) query.set('confirmStaleAttempt', 'true');
    if (confirmed.sold) query.set('confirmDHSold', 'true');
    if (confirmed.recreate) query.set('confirmDHRecreate', 'true');
    const suffix = query.size ? `?${query}` : '';
    // An uncertain response may have dispatched to DH. Never automatically
    // replay this unkeyed mutation; the server retains an attempt for review.
    const response = await this.fetchWithRetry(
      `${endpoint}${suffix}`,
      { method: 'POST', headers: { 'Content-Type': 'application/json' } },
      this.maxRetries,
      { timeoutMs: 90_000 },
    );
    return response.json() as Promise<{ listed: number; synced: number; skipped: number; total: number }>;
  };
  for (;;) {
    try {
      return await list();
    } catch (err) {
      if (!isAPIError(err)) throw err;
      const message = err.data?.error;
      if (err.code === 'stale_dh_attempt_confirmation_required') {
        if (confirmed.stale || typeof window === 'undefined' || !window.confirm(message || 'An earlier DH attempt on this card never finished. Clear it and list now?')) throw err;
        confirmed.stale = true;
        continue;
      }
      if (err.code === 'dh_inventory_recreate_confirmation_required') {
        if (confirmed.recreate || typeof window === 'undefined' || !window.confirm(message || "DH couldn't list this item. Re-create it on DH and list?")) throw err;
        confirmed.recreate = true;
        continue;
      }
      if (err.code === 'dh_inventory_sold') {
        if (confirmed.sold || typeof window === 'undefined' || !window.confirm(message || 'DH shows this card as sold. You have it: return it to stock on DH and list?')) throw err;
        confirmed.sold = true;
        continue;
      }
      throw err;
    }
  }
};

proto.createBulkSales = async function (this: APIClient, campaignId: string, saleChannel: string, saleDate: string, items: import('../../types/campaigns').BulkSaleItemInput[]): Promise<import('../../types/campaigns').BulkSaleResult> {
  return this.post<import('../../types/campaigns').BulkSaleResult>(`/campaigns/${encodeURIComponent(campaignId)}/sales/bulk`, { saleChannel, saleDate, items });
};

proto.savePriceHint = async function (this: APIClient, hint: PriceHint): Promise<{ status: string }> {
  return this.post<{ status: string }>('/price-hints', hint);
};
