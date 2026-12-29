import { MealRecord } from '../data/models';
import { observePrivateMealReset } from './private-meal-session';

// Session-only change log. Used to update mounted timelines without losing their cursor/scroll.
export interface MealChange { revision: number; id: string; record: MealRecord | null }
let revision = 0;
let changes: MealChange[] = [];
const drafts = new Map<string, unknown>();
observePrivateMealReset(() => { revision++; changes=[]; drafts.clear(); });
export function mealRevision() { return revision; }
export function recordMealChange(id: string, record: MealRecord | null) {
  changes.push({revision:++revision,id,record});
  if (changes.length > 100) changes.shift();
}
export function mealChangesSince(since: number) {
  if (since === revision) return [];
  if (!changes.length || since < changes[0].revision-1) return null;
  return changes.filter(change => change.revision > since);
}
export function readMealDraft<T>(key: string): T | undefined {
  const value = drafts.get(key);
  return value ? JSON.parse(JSON.stringify(value)) : undefined;
}
export function saveMealDraft(key: string, value: unknown) {
  drafts.delete(key); drafts.set(key,JSON.parse(JSON.stringify(value)));
  if (drafts.size > 5) drafts.delete(drafts.keys().next().value!);
}
export function clearMealDraft(key: string) { drafts.delete(key); }
