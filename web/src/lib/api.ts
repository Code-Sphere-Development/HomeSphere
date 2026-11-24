/** An error answered by the core ({"error":{"code","message"}}) or a failed request. */
export class ApiError extends Error {
  constructor(
    public readonly code: string,
    public readonly status: number,
    message?: string,
    /** The error class of a failing calendar server (calendar_remote), else ''. */
    public readonly errorClass = ''
  ) {
    super(message ?? code);
    this.name = 'ApiError';
  }
}

export const API_BASE = '/api/v1';

export async function request<T>(method: string, path: string, body?: unknown, opts: { signal?: AbortSignal } = {}): Promise<T> {
  if (body === undefined) return send<T>(method, path, undefined, undefined, opts.signal);
  return send<T>(method, path, JSON.stringify(body), 'application/json', opts.signal);
}

/** Sends a raw body (a file) with its own content type; answered like request(). */
export async function requestRaw<T>(method: string, path: string, body: BodyInit, contentType: string): Promise<T> {
  return send<T>(method, path, body, contentType);
}

/** Sends multipart/form-data (the browser sets the boundary); answered like request(). */
export async function requestForm<T>(method: string, path: string, form: FormData): Promise<T> {
  return send<T>(method, path, form);
}

async function send<T>(method: string, path: string, body?: BodyInit, contentType?: string, signal?: AbortSignal): Promise<T> {
  const headers: Record<string, string> = { Accept: 'application/json' };
  const init: RequestInit = { method, credentials: 'same-origin', headers, ...(signal ? { signal } : {}) };
  if (body !== undefined) {
    if (contentType) headers['Content-Type'] = contentType;
    init.body = body;
  }
  let res: Response;
  try {
    res = await fetch(API_BASE + path, init);
  } catch {
    throw new ApiError('network', 0);
  }
  if (!res.ok) {
    let code = 'unknown';
    let message: string | undefined;
    let errorClass = '';
    try {
      const e = (await res.json())?.error;
      if (typeof e?.code === 'string') code = e.code;
      if (typeof e?.message === 'string') message = e.message;
      if (typeof e?.class === 'string') errorClass = e.class;
    } catch {
      // not a JSON error body (e.g. from a proxy)
    }
    throw new ApiError(code, res.status, message, errorClass);
  }
  if (res.status === 204) return undefined as T;
  return (await res.json()) as T;
}
