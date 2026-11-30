import { request } from './api';

export interface SignalLink {
  number: string;
  linked_at: string;
}
export interface SignalState {
  configured: boolean;
  link: SignalLink | null;
}
export interface SignalConfig {
  api_url: string;
  sender: string;
}

export const getSignal = () => request<SignalState>('GET', '/me/signal');
export const startSignalLink = (number: string) => request<{ expires_at: string }>('POST', '/me/signal', { number });
export const confirmSignalLink = (code: string) => request<{ link: SignalLink }>('POST', '/me/signal/confirm', { code });
export const unlinkSignal = () => request('DELETE', '/me/signal');
export const getSignalAdmin = async () => (await request<{ config: SignalConfig | null }>('GET', '/admin/notify/signal')).config;
export const setSignalAdmin = async (c: SignalConfig) => (await request<{ config: SignalConfig }>('PUT', '/admin/notify/signal', c)).config;
export const clearSignalAdmin = () => request('DELETE', '/admin/notify/signal');
