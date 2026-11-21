// Colour conversions between Matter's ColorControl values and "#rrggbb"
// (same formulas as the Zigbee plugin, cmd/plugin-zigbee/state.go).

const hexColor = /^#[0-9a-f]{6}$/;

export function isHexColor(v: unknown): v is string {
  return typeof v === "string" && hexColor.test(v.toLowerCase());
}

function clamp(v: number, lo: number, hi: number): number {
  return Math.min(Math.max(v, lo), hi);
}

export function rgbHex(r: number, g: number, b: number): string {
  const c = (v: number) => Math.round(clamp(v, 0, 255)).toString(16).padStart(2, "0");
  return `#${c(r)}${c(g)}${c(b)}`;
}

function gamma(v: number): number {
  return v <= 0.0031308 ? 12.92 * v : 1.055 * Math.pow(v, 1 / 2.4) - 0.055;
}

function ungamma(v: number): number {
  return v <= 0.04045 ? v / 12.92 : Math.pow((v + 0.055) / 1.055, 2.4);
}

function parseHex(hex: string): [number, number, number] {
  const h = hex.toLowerCase();
  return [parseInt(h.slice(1, 3), 16), parseInt(h.slice(3, 5), 16), parseInt(h.slice(5, 7), 16)];
}

/** CIE 1931 x/y (at full brightness) to sRGB. */
export function xyToHex(x: number, y: number): string {
  if (y <= 0) return "#000000";
  const z = 1 - x - y;
  const bigX = x / y;
  const bigZ = z / y;
  let r = bigX * 1.656492 - 0.354851 - bigZ * 0.255038;
  let g = -bigX * 0.707196 + 1.655397 + bigZ * 0.036152;
  let b = bigX * 0.051713 - 0.121364 + bigZ * 1.01153;
  r = Math.max(r, 0);
  g = Math.max(g, 0);
  b = Math.max(b, 0);
  const m = Math.max(r, g, b);
  if (m > 1) {
    r /= m;
    g /= m;
    b /= m;
  }
  return rgbHex(gamma(r) * 255, gamma(g) * 255, gamma(b) * 255);
}

/** The inverse of xyToHex up to brightness; undefined for black or an invalid colour. */
export function hexToXY(hex: string): { x: number; y: number } | undefined {
  if (!isHexColor(hex)) return undefined;
  const [r, g, b] = parseHex(hex).map((v) => ungamma(v / 255)) as [number, number, number];
  const bigX = r * 0.664511 + g * 0.154324 + b * 0.162028;
  const bigY = r * 0.283881 + g * 0.668433 + b * 0.047685;
  const bigZ = r * 0.000088 + g * 0.07231 + b * 0.986039;
  const sum = bigX + bigY + bigZ;
  if (sum === 0) return undefined;
  return { x: bigX / sum, y: bigY / sum };
}

/** Hue (0-360) and saturation (0-100) at full value to sRGB. */
export function hsToHex(h: number, s: number): string {
  const hh = (((h % 360) + 360) % 360) / 60;
  const c = clamp(s / 100, 0, 1);
  const x = c * (1 - Math.abs((hh % 2) - 1));
  const m = 1 - c;
  let rgb: [number, number, number];
  switch (Math.floor(hh)) {
    case 0:
      rgb = [c, x, 0];
      break;
    case 1:
      rgb = [x, c, 0];
      break;
    case 2:
      rgb = [0, c, x];
      break;
    case 3:
      rgb = [0, x, c];
      break;
    case 4:
      rgb = [x, 0, c];
      break;
    default:
      rgb = [c, 0, x];
  }
  return rgbHex((rgb[0] + m) * 255, (rgb[1] + m) * 255, (rgb[2] + m) * 255);
}

/** sRGB to hue (0-360) and saturation (0-100); brightness is dropped. */
export function hexToHS(hex: string): { h: number; s: number } | undefined {
  if (!isHexColor(hex)) return undefined;
  const [r, g, b] = parseHex(hex).map((v) => v / 255) as [number, number, number];
  const max = Math.max(r, g, b);
  const min = Math.min(r, g, b);
  const d = max - min;
  let h = 0;
  if (d > 0) {
    if (max === r) h = 60 * (((g - b) / d) % 6);
    else if (max === g) h = 60 * ((b - r) / d + 2);
    else h = 60 * ((r - g) / d + 4);
  }
  if (h < 0) h += 360;
  const s = max === 0 ? 0 : (d / max) * 100;
  return { h, s };
}
