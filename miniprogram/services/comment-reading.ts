import { apiPostExistingSession, hasApiSession, observeApiLogout } from './api-client';

const queued = new Set<string>(), sent = new Set<string>();
const listeners = new Set<() => void>();
let timer: ReturnType<typeof setTimeout> | undefined;
let epoch = 0, day = '', discussion = false;
function shanghaiDay() { return new Date(Date.now() + 8 * 3600_000).toISOString().slice(0, 10); }
observeApiLogout(() => { epoch++; queued.clear(); sent.clear(); if (timer) clearTimeout(timer); timer = undefined; for (const fn of listeners) fn(); });
export function setDiscussionReading(value: boolean) { discussion = value; for (const fn of listeners) fn(); }
export function isReadingContextAllowed(inDiscussion: boolean) { return inDiscussion === discussion; }
export function observeReadingContext(fn: () => void) { listeners.add(fn); return () => { listeners.delete(fn); }; }
export function queueCommentRead(id: string) {
  if (!hasApiSession() || !id) return;
  const current = shanghaiDay();
  if (day !== current) { queued.clear(); sent.clear(); day = current; }
  if (sent.has(id) || queued.has(id)) return;
  queued.add(id);
  if (!timer) timer = setTimeout(flush, 2000);
}
async function flush() {
  timer = undefined;
  const ids = Array.from(queued).slice(0, 30), version = epoch, batchDay = day;
  ids.forEach(id => { queued.delete(id); sent.add(id); });
  try {
    const result = await apiPostExistingSession('/comments/reads', { commentIds: ids });
    if (!result && version === epoch && batchDay === day) ids.forEach(id => sent.delete(id));
  } catch { if (version === epoch && batchDay === day) ids.forEach(id => sent.delete(id)); }
  // No endless telemetry retries; a later genuine exposure can try again.
  if (version === epoch && queued.size && !timer) timer = setTimeout(flush, 2000);
}
