import { useEffect, useState } from 'react';

/**
 * Media query matching desktop / wide-landscape viewports where the chat
 * conversation history sidebar is docked persistently beside the chat canvas.
 * Portrait viewports (e.g. mobile, portrait tablets, vertical monitors) and
 * narrow landscape viewports (e.g. mobile landscape, split-screen windows)
 * continue to use the slide-over drawer.
 */
export const WIDE_LANDSCAPE_HISTORY_MEDIA_QUERY = '(min-width: 1024px) and (orientation: landscape)';

export function useMediaQuery(query: string): boolean {
  const [matches, setMatches] = useState(() =>
    typeof window !== 'undefined' && typeof window.matchMedia === 'function'
      ? window.matchMedia(query).matches
      : false
  );

  useEffect(() => {
    if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') return;
    const mq = window.matchMedia(query);
    const onChange = (e: MediaQueryListEvent) => setMatches(e.matches);
    setMatches(mq.matches);
    mq.addEventListener('change', onChange);
    return () => mq.removeEventListener('change', onChange);
  }, [query]);

  return matches;
}

export function useIsWideLandscape(): boolean {
  return useMediaQuery(WIDE_LANDSCAPE_HISTORY_MEDIA_QUERY);
}
