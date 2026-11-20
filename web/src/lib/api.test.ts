import { afterEach, expect, test, vi } from 'vitest';
import { ApiError, request } from './api';

function respond(status: number, body?: unknown, raw?: string) {
  const fetchMock = vi.fn(async () =>
    new Response(status === 204 ? null : (raw ?? JSON.stringify(body)), {
      status,
      headers: { 'Content-Type': 'application/json' }
    })
  );
  vi.stubGlobal('fetch', fetchMock);
  return fetchMock;
}

async function failure(p: Promise<unknown>): Promise<ApiError> {
  try {
    await p;
  } catch (e) {
    return e as ApiError;
  }
  throw new Error('expected the request to fail');
}

afterEach(() => vi.unstubAllGlobals());

test('request() sends same-origin credentials and a JSON body', async () => {
  const f = respond(200, { ok: true });
  const out = await request<{ ok: boolean }>('POST', '/auth/login', { username: 'a' });
  expect(out).toEqual({ ok: true });
  const [url, init] = f.mock.calls[0] as unknown as [string, RequestInit];
  expect(url).toBe('/api/v1/auth/login');
  expect(init.method).toBe('POST');
  expect(init.credentials).toBe('same-origin');
  expect(init.body).toBe('{"username":"a"}');
  expect((init.headers as Record<string, string>)['Content-Type']).toBe('application/json');
});

test('request() sends no body or content type without a body', async () => {
  const f = respond(200, {});
  await request('GET', '/me');
  const [, init] = f.mock.calls[0] as unknown as [string, RequestInit];
  expect(init.body).toBeUndefined();
  expect((init.headers as Record<string, string>)['Content-Type']).toBeUndefined();
});

test('request() maps the error body to ApiError with code', async () => {
  respond(403, { error: { code: 'account_locked', message: 'locked' } });
  const err = await failure(request('POST', '/auth/login', {}));
  expect(err).toBeInstanceOf(ApiError);
  expect(err.code).toBe('account_locked');
  expect(err.status).toBe(403);
  expect(err.message).toBe('locked');
});

test('request() copes with a non-JSON error body', async () => {
  respond(502, undefined, '<html>bad gateway</html>');
  const err = await failure(request('GET', '/me'));
  expect(err).toBeInstanceOf(ApiError);
  expect(err.code).toBe('unknown');
  expect(err.status).toBe(502);
});

test('request() maps a network failure to ApiError network', async () => {
  vi.stubGlobal('fetch', vi.fn(async () => { throw new TypeError('failed'); }));
  const err = await failure(request('GET', '/me'));
  expect(err).toBeInstanceOf(ApiError);
  expect(err.code).toBe('network');
  expect(err.status).toBe(0);
});

test('request() returns undefined for 204', async () => {
  respond(204);
  expect(await request('POST', '/auth/logout')).toBeUndefined();
});
