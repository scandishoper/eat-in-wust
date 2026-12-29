import { CatalogLeadRequest, MealFoodChoice, MealSourceInput, MealDishChoice, MealInput, MealOverview, MealPage, MealPhoto, MealRecord, MealSummary } from '../data/models';
import { apiDeleteAuthenticated, apiGetAuthenticated, apiPostAuthenticated, apiPutAuthenticated, ensureApiSession } from './api-client';
import { clearPrivatePhotoCache, privateMealEpoch } from './private-meal-session';
import { recordMealChange } from './meal-record-state';
export { mealRevision, mealChangesSince } from './meal-record-state';
const root = '/me/meal-records';
async function privateRead<T>(read: () => Promise<T>): Promise<T> {
  await ensureApiSession();
  const version = privateMealEpoch(); const result = await read();
  // Initial login also resets the private session; callers can safely retry the read.
  if (version !== privateMealEpoch()) throw new Error('PRIVATE_SESSION_CHANGED');
  return result;
}
export function getMealRecords(month: string, cursor?: string) { return privateRead(() => apiGetAuthenticated<MealPage>(root,{month,cursor})); }
export function getMealRecord(id: string) { return privateRead(() => apiGetAuthenticated<MealRecord>(`${root}/${encodeURIComponent(id)}`)); }
export function getMealSummary(month: string) { return privateRead(() => apiGetAuthenticated<MealSummary>(`${root}/summary`,{month})); }
export function getMealPhotos(month: string, cursor?: string) { return privateRead(() => apiGetAuthenticated<MealPage<MealPhoto>>(`${root}/photos`,{month,cursor})); }
export function getMealOverview(month: string) { return privateRead(() => apiGetAuthenticated<MealOverview>(`${root}/overview`,{month})); }
export function getRecentMealDishes() { return privateRead(() => apiGetAuthenticated<MealDishChoice[]>(`${root}/recent-dishes`)); }
export function getMealCapabilities() { return privateRead(() => apiGetAuthenticated<{openRecords:boolean;commentImport:boolean;catalogLeads:boolean}>(`${root}/capabilities`)); }
export function getRecentMealFoods() { return privateRead(() => apiGetAuthenticated<MealFoodChoice[]>(`${root}/recent-foods`)); }
export async function createOpenMealRecord(source: MealSourceInput, requestKey: string, input: MealInput) {
  const meal=await privateRead(()=>apiPostAuthenticated<MealRecord>(root,{...source,requestKey,...input}));recordMealChange(meal.id,meal);return meal;
}
export async function updateMealSource(id:string, source:MealSourceInput) {
  const meal=await privateRead(()=>apiPutAuthenticated<MealRecord>(`${root}/${encodeURIComponent(id)}/source`,source));recordMealChange(meal.id,meal);return meal;
}
export async function saveCommentAsMeal(commentId:string,requestKey:string,input:Pick<MealInput,'eatenAt'|'verdict'>) {
  const meal=await privateRead(()=>apiPostAuthenticated<MealRecord>(`${root}/from-comment`,{commentId,requestKey,...input}));recordMealChange(meal.id,meal);return meal;
}
const leadRoot='/me/catalog-lead-requests';
export function getCatalogLeadRequests(offset=0){return privateRead(()=>apiGetAuthenticated<{items:CatalogLeadRequest[];nextOffset:number|null}>(leadRoot,{offset}));}
export function submitCatalogLead(input:{type:'STALL'|'DISH';name:string;requestKey:string;locationText?:string;foodName?:string;stallId?:string}){return privateRead(()=>apiPostAuthenticated<CatalogLeadRequest>(leadRoot,input));}
export function withdrawCatalogLead(id:string){return privateRead(()=>apiDeleteAuthenticated(`${leadRoot}/${encodeURIComponent(id)}`));}
export async function createMealRecord(dishId: string, requestKey: string, input: MealInput) {
  const meal=await privateRead(() => apiPostAuthenticated<MealRecord>(root,{dishId,requestKey,...input}));
  recordMealChange(meal.id,meal); return meal;
}
export async function updateMealRecord(id: string, input: MealInput) {
  const meal=await privateRead(() => apiPutAuthenticated<MealRecord>(`${root}/${encodeURIComponent(id)}`,input));
  if (input.mediaIds) clearPrivatePhotoCache();
  recordMealChange(meal.id,meal); return meal;
}
export async function deleteMealRecord(id: string) {
  const result=await privateRead(() => apiDeleteAuthenticated<{deleted: boolean}>(`${root}/${encodeURIComponent(id)}`));
  clearPrivatePhotoCache();
  recordMealChange(id,null); return result;
}
