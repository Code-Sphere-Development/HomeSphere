export const LANGUAGES: string[];
export const MAP_PATH: string;
export function mapStyle(dark: boolean, language: string): {
  glyphs: string;
  sprite: { id: string; url: string }[];
  sources: Record<string, { type: string; url?: string }>;
  layers: { id: string; type: string; layout?: Record<string, unknown>; paint?: Record<string, unknown> }[];
};
export function writeMapStyles(dir: string): void;
