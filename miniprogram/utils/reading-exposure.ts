/** A full continuous second; leaving the viewport/hiding the page resets the dwell. */
export function readingExposure(onRead: () => void) {
  let timer: ReturnType<typeof setTimeout> | undefined, done = false;
  const cancel = () => { if (timer) clearTimeout(timer); timer = undefined; };
  return {
    update(ratio: number, active = true) {
      if (!active || ratio < 0.5) { cancel(); return; }
      if (done || timer) return;
      timer = setTimeout(() => { timer = undefined; done = true; onRead(); }, 1000);
    },
    dispose() { done = true; cancel(); },
  };
}
