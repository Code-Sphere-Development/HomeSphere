import { request } from './api';

/** healthProblemView of internal/api/health_handlers.go. */
export interface HealthProblem {
  kind: string;
  severity: string;
  capability_id?: string;
  device_id?: string;
  plugin_id?: string;
  since: string;
  detail?: Record<string, unknown> | null;
}

/** healthView (problems: problem before warning, then oldest first). */
export interface HealthReport {
  status: string;
  checked_at: string | null;
  problems: HealthProblem[];
}

export async function loadHealth(): Promise<HealthReport> {
  return request<HealthReport>('GET', '/health');
}
