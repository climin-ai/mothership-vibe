/**
 * Colour maths for the theme contract tests.
 *
 * The values under test are the ones the application actually declares, so this
 * resolves the same formats `index.css` uses — OKLCH, HEX and RGB/RGBA — and
 * composites alpha the way a browser does: **in gamma-encoded sRGB**, not in
 * linear light. Compositing in linear space overstates a translucent border
 * badly (an `oklch(1 0 0 / 15%)` edge over the dark card reads 3.46:1 instead
 * of 1.58:1).
 */

export interface Srgb {
  r: number;
  g: number;
  b: number;
  alpha: number;
}

const clamp01 = (value: number): number => Math.min(1, Math.max(0, value));

function oklchToSrgb(lightness: number, chroma: number, hue: number): Srgb {
  const radians = (hue * Math.PI) / 180;
  const a = chroma * Math.cos(radians);
  const b = chroma * Math.sin(radians);

  const l = lightness + 0.3963377774 * a + 0.2158037573 * b;
  const m = lightness - 0.1055613458 * a - 0.0638541728 * b;
  const s = lightness - 0.0894841775 * a - 1.291485548 * b;

  const l3 = l ** 3;
  const m3 = m ** 3;
  const s3 = s ** 3;

  const linear = {
    r: 4.0767416621 * l3 - 3.3077115913 * m3 + 0.2309699292 * s3,
    g: -1.2684380046 * l3 + 2.6097574011 * m3 - 0.3413193965 * s3,
    b: -0.0041960863 * l3 - 0.7034186147 * m3 + 1.707614701 * s3,
  };

  const gamma = (value: number): number =>
    value <= 0.0031308 ? 12.92 * value : 1.055 * value ** (1 / 2.4) - 0.055;

  return {
    r: clamp01(gamma(linear.r)),
    g: clamp01(gamma(linear.g)),
    b: clamp01(gamma(linear.b)),
    alpha: 1,
  };
}

const OKLCH = /^oklch\(\s*([\d.]+)\s+([\d.]+)\s+([\d.]+)\s*(?:\/\s*([\d.]+)%)?\s*\)$/i;
const HEX = /^#([0-9a-f]{6})$/i;
const RGB = /^rgba?\(\s*(\d{1,3})\s*,\s*(\d{1,3})\s*,\s*(\d{1,3})\s*(?:,\s*([\d.]+)\s*)?\)$/i;

/**
 * Resolve a supported CSS colour, or `null` when the format is not understood.
 *
 * Returning `null` is deliberate: an unsupported value must fail the caller, not
 * silently pass as if it were opaque black.
 */
export function resolveColour(value: string): Srgb | null {
  const text = value.trim();

  const oklch = text.match(OKLCH);
  if (oklch) {
    const colour = oklchToSrgb(Number(oklch[1]), Number(oklch[2]), Number(oklch[3]));
    return { ...colour, alpha: oklch[4] === undefined ? 1 : Number(oklch[4]) / 100 };
  }

  const hex = text.match(HEX);
  if (hex) {
    const packed = Number.parseInt(hex[1] as string, 16);
    return {
      r: ((packed >> 16) & 255) / 255,
      g: ((packed >> 8) & 255) / 255,
      b: (packed & 255) / 255,
      alpha: 1,
    };
  }

  const rgb = text.match(RGB);
  if (rgb) {
    return {
      r: clamp01(Number(rgb[1]) / 255),
      g: clamp01(Number(rgb[2]) / 255),
      b: clamp01(Number(rgb[3]) / 255),
      alpha: rgb[4] === undefined ? 1 : clamp01(Number(rgb[4])),
    };
  }

  return null;
}

/** Composite a possibly translucent colour over an opaque one, in sRGB. */
export function over(foreground: Srgb, background: Srgb): Srgb {
  const alpha = foreground.alpha;
  return {
    r: foreground.r * alpha + background.r * (1 - alpha),
    g: foreground.g * alpha + background.g * (1 - alpha),
    b: foreground.b * alpha + background.b * (1 - alpha),
    alpha: 1,
  };
}

/** WCAG 2.x relative luminance from gamma-encoded sRGB. */
export function luminance({ r, g, b }: Srgb): number {
  const linear = (value: number): number =>
    value <= 0.04045 ? value / 12.92 : ((value + 0.055) / 1.055) ** 2.4;

  return 0.2126 * linear(r) + 0.7152 * linear(g) + 0.0722 * linear(b);
}

/** WCAG contrast ratio between two resolved colours. */
export function contrastRatio(foreground: Srgb, background: Srgb): number {
  const opaqueBackground = { ...background, alpha: 1 };
  const composited = over(foreground, opaqueBackground);

  const first = luminance(composited);
  const second = luminance(opaqueBackground);
  const lighter = Math.max(first, second);
  const darker = Math.min(first, second);

  return (lighter + 0.05) / (darker + 0.05);
}
