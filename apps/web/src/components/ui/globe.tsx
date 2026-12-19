import { useEffect, useRef, useState, type PointerEvent as ReactPointerEvent } from 'react';
import createGlobe, { type COBEOptions } from 'cobe';
import { cn } from '@/lib/utils';

const DEVICE_PIXEL_RATIO =
  typeof window === 'undefined' ? 1 : Math.min(window.devicePixelRatio || 1, 2);

/**
 * G8 — cobe globe tuned for the Option A Login showcase.
 *
 * Bright silver-white sphere with a soft silver glow and Mothership Cherry
 * markers so it stands out cleanly against the deep cherry showcase backdrop.
 */
export const GLOBE_CONFIG: COBEOptions = {
  width: 0,
  height: 0,
  phi: 0,
  dark: 0,
  diffuse: 0.4,
  mapSamples: 16000,
  mapBrightness: 1.2,
  theta: 0.25,
  devicePixelRatio: DEVICE_PIXEL_RATIO,
  baseColor: [0.96, 0.97, 0.99],
  markerColor: [0.91, 0.22, 0.36],
  glowColor: [0.92, 0.94, 0.98],
  markers: [
    { id: 'tokyo', location: [35.6762, 139.6503], size: 0.06 },
    { id: 'mumbai', location: [19.076, 72.8777], size: 0.06 },
    { id: 'us-east', location: [39.04, -77.49], size: 0.06 },
    { id: 'frankfurt', location: [50.1109, 8.6821], size: 0.06 },
    { id: 'singapore', location: [1.3521, 103.8198], size: 0.06 },
    { id: 'sao-paulo', location: [-23.5505, -46.6333], size: 0.06 },
    { id: 'london', location: [51.5074, -0.1278], size: 0.06 },
    { id: 'sydney', location: [-33.8688, 151.2093], size: 0.06 },
  ],
};

export interface GlobeProps {
  className?: string;
  config?: Partial<COBEOptions>;
}

/** Static silver/cherry globe used when WebGL or cobe is unavailable. */
export function GlobeFallback({ className }: { className?: string }) {
  const markers = [
    [300, 150],
    [260, 205],
    [115, 150],
    [185, 125],
    [270, 245],
    [145, 285],
    [180, 130],
    [310, 285],
  ] as const;

  return (
    <div
      data-globe-fallback="true"
      aria-hidden="true"
      className={cn(
        'pointer-events-none absolute inset-0 flex items-center justify-center',
        className,
      )}
    >
      <svg viewBox="0 0 400 400" className="h-full w-full" fill="none">
        <circle
          cx="200"
          cy="200"
          r="148"
          fill="#F2F4F7"
          fillOpacity="0.14"
          stroke="#F2F4F7"
          strokeOpacity="0.55"
          strokeWidth="1.5"
        />
        <ellipse
          cx="200"
          cy="200"
          rx="74"
          ry="148"
          stroke="#F2F4F7"
          strokeOpacity="0.35"
          strokeWidth="1"
        />
        <ellipse
          cx="200"
          cy="200"
          rx="148"
          ry="54"
          stroke="#F2F4F7"
          strokeOpacity="0.35"
          strokeWidth="1"
        />
        <ellipse
          cx="200"
          cy="140"
          rx="132"
          ry="22"
          stroke="#F2F4F7"
          strokeOpacity="0.28"
          strokeWidth="1"
        />
        <ellipse
          cx="200"
          cy="260"
          rx="132"
          ry="22"
          stroke="#F2F4F7"
          strokeOpacity="0.28"
          strokeWidth="1"
        />
        {markers.map(([cx, cy]) => (
          <circle key={`${cx}-${cy}`} cx={cx} cy={cy} r="4.5" fill="#E8385C" />
        ))}
      </svg>
    </div>
  );
}

/**
 * Interactive 3D WebGL globe. Drag horizontally to rotate; idle spin pauses
 * under `prefers-reduced-motion: reduce` while manual drag stays available.
 * Environments without WebGL are guarded and render the empty canvas silently.
 */
export function Globe({ className, config }: GlobeProps) {
  const canvasRef = useRef<HTMLCanvasElement>(null);
  const phiRef = useRef(0);
  const widthRef = useRef(0);
  const pointerStartXRef = useRef(0);
  const dragOffsetRef = useRef(0);
  const reducedMotionRef = useRef(false);
  const draggingRef = useRef(false);
  const configRef = useRef(config);
  const [dragging, setDragging] = useState(false);
  const [fallback, setFallback] = useState(false);

  configRef.current = config;

  useEffect(() => {
    const canvas = canvasRef.current;
    if (!canvas) return;

    reducedMotionRef.current =
      typeof window.matchMedia === 'function' &&
      window.matchMedia('(prefers-reduced-motion: reduce)').matches;

    // Guard environments without WebGL (Vitest, headless without GPU) before
    // cobe touches the canvas; createGlobe itself is also wrapped in try/catch.
    let hasWebGl = false;
    try {
      hasWebGl = Boolean(canvas.getContext('webgl2') ?? canvas.getContext('webgl'));
    } catch {
      hasWebGl = false;
    }
    if (!hasWebGl) {
      setFallback(true);
      return;
    }

    const merged = { ...GLOBE_CONFIG, ...configRef.current };
    const initialWidth = canvas.offsetWidth || 280;
    widthRef.current = initialWidth;
    phiRef.current = merged.phi;
    canvas.style.opacity = '0';

    let globe: ReturnType<typeof createGlobe> | null = null;
    try {
      globe = createGlobe(canvas, {
        ...merged,
        width: initialWidth,
        height: initialWidth,
        phi: phiRef.current,
      });
    } catch {
      setFallback(true);
      return;
    }

    const fadeTimer = window.setTimeout(() => {
      canvas.style.opacity = '1';
    }, 100);

    let frameId = 0;
    const render = (): void => {
      if (!globe) return;
      if (!reducedMotionRef.current && !draggingRef.current) {
        phiRef.current += 0.004;
      }
      try {
        globe.update({ phi: phiRef.current });
      } catch {
        // Ignore transient WebGL context loss.
      }
      frameId = window.requestAnimationFrame(render);
    };
    frameId = window.requestAnimationFrame(render);

    const updateWidth = (): void => {
      const nextWidth = canvas.offsetWidth;
      if (!nextWidth || nextWidth === widthRef.current) return;
      widthRef.current = nextWidth;
      try {
        globe?.update({ width: nextWidth, height: nextWidth });
      } catch {
        // Ignore transient WebGL context loss.
      }
    };

    let observer: ResizeObserver | null = null;
    if (typeof ResizeObserver !== 'undefined') {
      observer = new ResizeObserver(updateWidth);
      observer.observe(canvas);
    } else {
      window.addEventListener('resize', updateWidth);
    }

    return () => {
      window.clearTimeout(fadeTimer);
      window.cancelAnimationFrame(frameId);
      if (observer) observer.disconnect();
      else window.removeEventListener('resize', updateWidth);
      try {
        globe?.destroy();
      } catch {
        // Ignore destroy errors after a lost context.
      }
    };
  }, []);

  function handlePointerDown(event: ReactPointerEvent<HTMLCanvasElement>): void {
    if (event.pointerType === 'mouse' && event.button !== 0) return;
    pointerStartXRef.current = event.clientX;
    dragOffsetRef.current = 0;
    draggingRef.current = true;
    setDragging(true);
    try {
      event.currentTarget.setPointerCapture(event.pointerId);
    } catch {
      // Pointer capture is best-effort across browsers.
    }
  }

  function handlePointerMove(event: ReactPointerEvent<HTMLCanvasElement>): void {
    if (!draggingRef.current) return;
    const offset = event.clientX - pointerStartXRef.current;
    phiRef.current += (offset - dragOffsetRef.current) * 0.005;
    dragOffsetRef.current = offset;
  }

  function endDrag(event: ReactPointerEvent<HTMLCanvasElement>): void {
    if (!draggingRef.current) return;
    draggingRef.current = false;
    dragOffsetRef.current = 0;
    setDragging(false);
    try {
      if (event.currentTarget.hasPointerCapture(event.pointerId)) {
        event.currentTarget.releasePointerCapture(event.pointerId);
      }
    } catch {
      // Pointer capture is best-effort across browsers.
    }
  }

  return (
    <div className={cn('relative h-full w-full select-none touch-none', className)}>
      <canvas
        ref={canvasRef}
        role="img"
        aria-label="Interactive global infrastructure globe"
        style={{ opacity: 0 }}
        className={cn(
          'h-full w-full touch-none transition-opacity duration-700 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring',
          dragging ? 'cursor-grabbing' : 'cursor-grab',
        )}
        onPointerDown={handlePointerDown}
        onPointerMove={handlePointerMove}
        onPointerUp={endDrag}
        onPointerCancel={endDrag}
        onPointerLeave={endDrag}
      />
      {fallback ? <GlobeFallback /> : null}
    </div>
  );
}
