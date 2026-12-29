import { MealPeriod, MealRecord } from '../data/models';
import { MealChange } from '../services/meal-record-state';
export const verdictLabels = {GOOD:'好吃',NORMAL:'一般',BAD:'踩雷'};
export const periodLabels = {BREAKFAST:'早餐',LUNCH:'午餐',DINNER:'晚餐',SNACK:'加餐'};
export const commentLabels = {PENDING_REVIEW:'审核中',PUBLISHED:'已发布',REJECTED:'未通过',DELETED:'已删除'};
export function currentMealMonth() { return new Date(Date.now()+8*3600000).toISOString().slice(0,7); }
export function suggestedMealPeriod(time: string): MealPeriod {
  const hour=Number(time.slice(0,2));
  return hour>=5&&hour<10?'BREAKFAST':hour>=10&&hour<15?'LUNCH':hour>=17&&hour<21?'DINNER':'SNACK';
}
export function mergeMealChanges(records: MealRecord[], changes: MealChange[], month: string) {
  const result=new Map(records.map(record=>[record.id,record]));
  for(const change of changes) {
    result.delete(change.id);
    if(change.record&&mealTimeParts(change.record.eatenAt).date.slice(0,7)===month) result.set(change.id,change.record);
  }
  return Array.from(result.values()).sort((a,b)=>b.eatenAt.localeCompare(a.eatenAt)||b.id.localeCompare(a.id));
}
export function mealTimeParts(time: string) {
  const iso = new Date(new Date(time).getTime()+8*3600000).toISOString(); return {date:iso.slice(0,10),time:iso.slice(11,16)};
}
export function mealView(record: MealRecord) {
  const parts = mealTimeParts(record.eatenAt);
  return {...record,dateLabel:parts.date,timeLabel:[record.mealPeriod ? periodLabels[record.mealPeriod] : '',parts.time].filter(Boolean).join(' · '),
    verdictLabel:record.verdict ? verdictLabels[record.verdict] : '',commentLabel:record.commentStatus ? commentLabels[record.commentStatus] : ''};
}
export function mealGroups(records: MealRecord[]) {
  const result: {date:string;day:string;weekday:string;items: ReturnType<typeof mealView>[]}[] = [];
  for (const record of records) {
    const view = mealView(record); let group = result[result.length-1];
    if (!group || group.date !== view.dateLabel) {
      // Already a Shanghai calendar date; UTC is only used to find its weekday.
      const weekday = new Date(view.dateLabel+'T00:00:00Z').getUTCDay();
      group={date:view.dateLabel,day:view.dateLabel.slice(8),weekday:['周日','周一','周二','周三','周四','周五','周六'][weekday],items:[]};
      result.push(group);
    }
    group.items.push(view);
  }
  return result;
}
/** Cover uses only already loaded private photos; never fetches public dish covers. */
export function mealJournalView(records: MealRecord[], month: string) {
  const [year,number] = month.split('-');
  const monthNames=['一','二','三','四','五','六','七','八','九','十','十一','十二'];
  const coverPhotos = records.filter(record=>record.photos.length>0).slice(0,2).map(record=>record.photos[0]);
  return {groups:mealGroups(records),coverPhotos,monthLabel:`${year}年${Number(number)}月`,editionLabel:`${monthNames[Number(number)-1]}月食事`,monthFolio:`${year} · ${number}`};
}
/** Request key stays in the editor for every retry; unrelated meals get a new key. */
export function mealRequestKey() { return 'xxxxxxxx-xxxx-4xxx-yxxx-xxxxxxxxxxxx'.replace(/[xy]/g,c => {const r=Math.floor(Math.random()*16);return (c==='x'?r:(r&3)|8).toString(16);}); }
