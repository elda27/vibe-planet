export type ScrollDirection = 'up' | 'down' | 'top';

export interface ScrollMetrics {
  scrollTop: number;
  scrollHeight: number;
  clientHeight: number;
}

export interface ScrollDirectionTrackerOptions {
  /** Scroll positions at or below this value always emit 'top'. */
  topThreshold?: number;
  /** Minimum scrollTop before emitting 'down' (hiding the app bar). */
  minHideScrollTop?: number;
  /** Accumulated downward scroll distance required to emit 'down'. */
  hideThreshold?: number;
  /** Accumulated upward scroll distance required to emit 'up'. */
  showThreshold?: number;
  /** Minimum total scrollable distance (scrollHeight - clientHeight) required before allowing 'down'. */
  minScrollableDistance?: number;
  /** Distance from bottom within which small upward deltas (e.g. rubber-band bounce) are ignored. */
  bottomBounceZone?: number;
  /** Larger upward threshold required when starting inside the bottom bounce zone. */
  bottomBounceThreshold?: number;
}

/**
 * Tracks scroll direction with layout-resize suppression, overscroll clamping,
 * accumulated-delta hysteresis, and programmatic-scroll suppression so auto-hiding
 * app bars never oscillate due to container resizing or scroll clamping.
 */
export class ScrollDirectionTracker {
  private readonly topThreshold: number;
  private readonly minHideScrollTop: number;
  private readonly hideThreshold: number;
  private readonly showThreshold: number;
  private readonly minScrollableDistance: number;
  private readonly bottomBounceZone: number;
  private readonly bottomBounceThreshold: number;

  private initialized = false;
  private lastScrollTop = 0;
  private anchorScrollTop = 0;
  private lastDir: 'up' | 'down' | null = null;
  private lastClientHeight = 0;
  private lastScrollHeight = 0;
  private ignoreDownUntil = 0;

  constructor(options: ScrollDirectionTrackerOptions = {}) {
    this.topThreshold = options.topThreshold ?? 16;
    this.minHideScrollTop = options.minHideScrollTop ?? 64;
    this.hideThreshold = options.hideThreshold ?? 24;
    this.showThreshold = options.showThreshold ?? 24;
    this.minScrollableDistance = options.minScrollableDistance ?? 140;
    this.bottomBounceZone = options.bottomBounceZone ?? 16;
    this.bottomBounceThreshold = options.bottomBounceThreshold ?? 48;
  }

  reset() {
    this.initialized = false;
    this.lastScrollTop = 0;
    this.anchorScrollTop = 0;
    this.lastDir = null;
    this.lastClientHeight = 0;
    this.lastScrollHeight = 0;
    this.ignoreDownUntil = 0;
  }

  sync(metrics: ScrollMetrics) {
    const maxScroll = Math.max(0, metrics.scrollHeight - metrics.clientHeight);
    const st = Math.max(0, Math.min(metrics.scrollTop, maxScroll));
    this.initialized = true;
    this.lastScrollTop = st;
    this.anchorScrollTop = st;
    this.lastDir = null;
    this.lastClientHeight = metrics.clientHeight;
    this.lastScrollHeight = metrics.scrollHeight;
  }

  suppressDown(durationMs: number, now = performance.now()) {
    this.ignoreDownUntil = Math.max(this.ignoreDownUntil, now + durationMs);
  }

  update(metrics: ScrollMetrics, now = performance.now()): ScrollDirection | null {
    const maxScroll = Math.max(0, metrics.scrollHeight - metrics.clientHeight);
    const st = Math.max(0, Math.min(metrics.scrollTop, maxScroll));

    if (!this.initialized) {
      this.initialized = true;
      this.lastScrollTop = st;
      this.anchorScrollTop = st;
      this.lastDir = null;
      this.lastClientHeight = metrics.clientHeight;
      this.lastScrollHeight = metrics.scrollHeight;
      return null;
    }

    const sizeChanged =
      metrics.clientHeight !== this.lastClientHeight ||
      metrics.scrollHeight !== this.lastScrollHeight;
    this.lastClientHeight = metrics.clientHeight;
    this.lastScrollHeight = metrics.scrollHeight;

    if (sizeChanged) {
      // Container height (e.g. AppBar animation) or content height changed.
      // Resync baseline so browser scrollTop clamping or scroll anchoring never triggers a flip.
      this.lastScrollTop = st;
      this.anchorScrollTop = st;
      this.lastDir = null;
      return null;
    }

    const step = st - this.lastScrollTop;
    this.lastScrollTop = st;

    if (st <= this.topThreshold) {
      this.anchorScrollTop = st;
      this.lastDir = null;
      return 'top';
    }

    if (step === 0) {
      return null;
    }

    const stepDir: 'up' | 'down' = step > 0 ? 'down' : 'up';
    if (stepDir !== this.lastDir) {
      this.lastDir = stepDir;
      this.anchorScrollTop = st - step;
    }

    const accum = Math.abs(st - this.anchorScrollTop);

    if (stepDir === 'down') {
      if (now < this.ignoreDownUntil) {
        this.anchorScrollTop = st;
        return null;
      }
      if (
        accum >= this.hideThreshold &&
        st > this.minHideScrollTop &&
        maxScroll >= this.minScrollableDistance
      ) {
        this.anchorScrollTop = st;
        return 'down';
      }
      return null;
    }

    // stepDir === 'up'
    const nearBottom = maxScroll - st < this.bottomBounceZone;
    const requiredUp = nearBottom ? this.bottomBounceThreshold : this.showThreshold;
    if (accum >= requiredUp) {
      this.anchorScrollTop = st;
      return 'up';
    }

    return null;
  }
}
