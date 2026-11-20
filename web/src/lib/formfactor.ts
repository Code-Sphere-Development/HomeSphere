export type FormFactor = 'phone' | 'tablet' | 'desktop';
export type FormFactorOverride = FormFactor | 'auto' | null | undefined;

export const PHONE_MAX = 600;
export const TABLET_MAX = 1024;

/** The layout class for a viewport width; the device's own setting wins. */
export function detect(width: number, override?: FormFactorOverride): FormFactor {
  if (override === 'phone' || override === 'tablet' || override === 'desktop') return override;
  if (width < PHONE_MAX) return 'phone';
  if (width < TABLET_MAX) return 'tablet';
  return 'desktop';
}
