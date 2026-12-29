// What is on screen of a folder reads again by itself: nothing tells the screen
// when an editor or another program writes there.

const EVERY = 4000;

/** Calls `tick` every few seconds while the window is seen; the result stops it. */
export function everyFew(tick: () => void): () => void {
  const timer = setInterval(() => document.hidden || tick(), EVERY);
  return () => clearInterval(timer);
}
