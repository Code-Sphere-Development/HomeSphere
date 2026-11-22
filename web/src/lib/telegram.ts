import { request } from './api';

/** The user's Telegram state (internal/api telegram_handlers.go). */
export interface TelegramState {
  configured: boolean;
  bot_username: string;
  linked: boolean;
  linked_at: string | null;
}

export interface TelegramLink {
  code: string;
  expires_at: string;
  bot_username: string;
}

/** The administrator's view of the bot token: never the token itself. */
export interface TelegramAdminState {
  configured: boolean;
  bot_username: string;
  token_invalid: boolean;
}

export const getTelegram = () => request<TelegramState>('GET', '/me/telegram');
export const createTelegramLink = () => request<TelegramLink>('POST', '/me/telegram/link');
export const unlinkTelegram = () => request<void>('DELETE', '/me/telegram');
export const getTelegramAdmin = () => request<TelegramAdminState>('GET', '/admin/notify/telegram');
export const setTelegramToken = (bot_token: string) => request<TelegramAdminState>('PUT', '/admin/notify/telegram', { bot_token });
export const clearTelegramToken = () => request<void>('DELETE', '/admin/notify/telegram');

/** The message that links the chat. */
export function startCommand(code: string): string {
  return `/start ${code}`;
}

/** A t.me link that opens the bot with the code filled in, or '' when the bot's name is not known (usernames are 5 to 32 letters, digits, underscores). */
export function botLink(username: string, code: string): string {
  if (!/^[A-Za-z0-9_]{3,64}$/.test(username) || !/^[A-Za-z0-9]{1,64}$/.test(code)) return '';
  return `https://t.me/${username}?start=${code}`;
}

/** Whether a link code has expired (an unreadable time counts as expired). */
export function codeExpired(expiresAt: string, now: Date): boolean {
  const t = new Date(expiresAt).getTime();
  return !Number.isFinite(t) || t <= now.getTime();
}

/** Whole minutes left until an ISO time (never negative). */
export function minutesLeft(expiresAt: string, now: Date): number {
  const ms = new Date(expiresAt).getTime() - now.getTime();
  return Number.isFinite(ms) ? Math.max(0, Math.ceil(ms / 60000)) : 0;
}
