import { renderToString } from 'react-dom/server';
import { describe, expect, it } from 'vitest';
import { GLOBE_CONFIG, Globe, GlobeFallback } from '../../components/ui/globe';

describe('G8 cobe login globe', () => {
  it('tunes the bright silver-white palette and global infrastructure markers', () => {
    expect(GLOBE_CONFIG.dark).toBe(0);
    expect(GLOBE_CONFIG.diffuse).toBe(0.4);
    expect(GLOBE_CONFIG.mapSamples).toBe(16000);
    expect(GLOBE_CONFIG.mapBrightness).toBe(1.2);
    expect(GLOBE_CONFIG.theta).toBe(0.25);
    expect(GLOBE_CONFIG.baseColor).toEqual([0.96, 0.97, 0.99]);
    expect(GLOBE_CONFIG.markerColor).toEqual([0.91, 0.22, 0.36]);
    expect(GLOBE_CONFIG.glowColor).toEqual([0.92, 0.94, 0.98]);
    expect(GLOBE_CONFIG.markers?.map((marker) => marker.id)).toEqual([
      'tokyo',
      'mumbai',
      'us-east',
      'frankfurt',
      'singapore',
      'sao-paulo',
      'london',
      'sydney',
    ]);
    expect(GLOBE_CONFIG.markers?.find((marker) => marker.id === 'us-east')?.location).toEqual([
      39.04, -77.49,
    ]);
  });

  it('renders its accessible canvas on the server without WebGL or window', () => {
    const html = renderToString(<Globe className="h-56 w-56" />);
    expect(html).toContain('<canvas');
    expect(html).toContain('aria-label="Interactive global infrastructure globe"');
    expect(html).toContain('h-56 w-56');
  });

  it('renders a static visual fallback when WebGL is unavailable', () => {
    const html = renderToString(<GlobeFallback />);
    expect(html).toContain('data-globe-fallback');
    expect(html).toContain('aria-hidden="true"');
    expect(html).toContain('<svg');
    expect(html).toContain('stroke="#F2F4F7"');
  });

  it('accepts partial cobe overrides without throwing during render', () => {
    const html = renderToString(<Globe config={{ phi: 1.2, theta: 0.4 }} />);
    expect(html).toContain('Interactive global infrastructure globe');
  });
});
