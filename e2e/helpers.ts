/**
 * Helpers shared by the spec files. All specs run in order against one
 * installation (one container, one worker): acceptance.spec.ts sets it up
 * and leaves what the later files need (the administrator's TOTP secret) in
 * a state file, because it lives in another module instance if Playwright
 * restarts the worker between the files.
 */
import { expect, type APIRequestContext, type Browser, type BrowserContext, type Page } from '@playwright/test';
import { mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { currentStep, totpCode } from './totp';

export const BASE = process.env.BASE_URL ?? 'http://127.0.0.1:8080';
export const PASSWORD = 'korrekt-pferd-batterie-abnahme';

// eslint-disable-next-line @typescript-eslint/no-explicit-any
export type Json = any;

export interface Res {
  status: number;
  body: Json;
}

/** An API call with the Origin header the core requires for unsafe methods. */
export async function api(ctx: APIRequestContext, method: string, path: string, data?: unknown, headers: Record<string, string> = {}): Promise<Res> {
  const res = await ctx.fetch(`${BASE}/api/v1${path}`, { method, data, headers: { Origin: BASE, ...headers } });
  const text = await res.text();
  let body: Json = null;
  try {
    body = text ? JSON.parse(text) : null;
  } catch {
    body = text;
  }
  return { status: res.status(), body };
}

/** api, expecting a 2xx answer. */
export async function ok(ctx: APIRequestContext, method: string, path: string, data?: unknown, headers: Record<string, string> = {}): Promise<Json> {
  const r = await api(ctx, method, path, data, headers);
  expect(r.status, `${method} ${path}: ${JSON.stringify(r.body)}`).toBeGreaterThanOrEqual(200);
  expect(r.status, `${method} ${path}: ${JSON.stringify(r.body)}`).toBeLessThan(300);
  return r.body;
}

// --- state shared between the spec files --------------------------------------

const STATE_FILE = join(tmpdir(), 'smarthome-e2e', 'state.json');

interface State {
  totpSecret?: string;
  /** Last TOTP step used per secret. */
  usedStep?: Record<string, number>;
}

function readState(): State {
  try {
    return JSON.parse(readFileSync(STATE_FILE, 'utf8'));
  } catch {
    return {};
  }
}

function updateState(patch: (s: State) => void) {
  const s = readState();
  patch(s);
  mkdirSync(join(tmpdir(), 'smarthome-e2e'), { recursive: true });
  writeFileSync(STATE_FILE, JSON.stringify(s));
}

export function saveTotpSecret(secret: string) {
  updateState((s) => {
    s.totpSecret = secret;
  });
}

export function savedTotpSecret(): string {
  const secret = readState().totpSecret;
  if (!secret) throw new Error('no TOTP secret saved: acceptance.spec.ts (the setup case) has to run first');
  return secret;
}

// The core refuses a TOTP step it has already accepted (replay
// protection) and accepts now ± 1 step: every code is from a step not used
// before, waiting for the next one if needed.
export async function freshCode(secret: string): Promise<string> {
  for (;;) {
    const cur = currentStep();
    const step = Math.max(cur, (readState().usedStep?.[secret] ?? 0) + 1);
    if (step <= cur + 1) {
      updateState((s) => {
        s.usedStep = { ...s.usedStep, [secret]: step };
      });
      return totpCode(secret, step);
    }
    await new Promise((r) => setTimeout(r, 1000));
  }
}

/** A browser context signed in as the administrator "collin" (password and second factor). */
export async function adminContext(browser: Browser): Promise<BrowserContext> {
  const ctx = await browser.newContext();
  await ok(ctx.request, 'POST', '/auth/login', { username: 'collin', password: PASSWORD });
  await ok(ctx.request, 'POST', '/auth/mfa', { code: await freshCode(savedTotpSecret()) });
  return ctx;
}

export function deviceCard(page: Page, name: string) {
  return page.locator('article.card').filter({ has: page.getByRole('heading', { name, exact: true }) });
}
