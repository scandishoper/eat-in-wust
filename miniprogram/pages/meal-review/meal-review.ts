import { MealSummary, PageStatus } from '../../data/models';
import { getMealSummary, mealRevision } from '../../services/food-data-service';
import { ensureApiSession } from '../../services/api-client';
import { observePrivateMealReset } from '../../services/private-meal-session';
import { currentMealMonth } from '../../utils/meal-view';
Page({
  data:{month:currentMealMonth(),monthLabel:'',rangeLabel:'',status:'loading' as PageStatus,summary:null as MealSummary|null},
  onLoad(options:{month?:string}) {const month=/^\d{4}-(0[1-9]|1[0-2])$/.test(options.month||'')?options.month!:currentMealMonth();const [year,number]=month.split('-').map(Number);const days=new Date(Date.UTC(year,number,0)).getUTCDate();const end=month===currentMealMonth()?new Date(Date.now()+8*3600000).toISOString().slice(0,10):`${month}-${days}`;this.setData({month,monthLabel:`我的 ${number} 月饭迹`,rangeLabel:`${month}-01 — ${end}`});this._off=observePrivateMealReset(()=>{this._request=(this._request||0)+1;this.setData({summary:null,status:'error'});});},
  onShow(){if(!this.data.summary||this._revision!==mealRevision()||Date.now()-this._loadedAt>60000)this.load();},onUnload(){this._closed=true;this._off?.();},
  async load(){
    try{await ensureApiSession();}catch{if(!this._closed)this.setData({status:'error'});return;}if(this._closed)return;
    const request=(this._request||0)+1;this._request=request;const revision=mealRevision();if(!this.data.summary)this.setData({status:'loading'});
    try{const summary=await getMealSummary(this.data.month);if(!this._closed&&request===this._request){this._revision=revision;this._loadedAt=Date.now();this.setData({summary,status:summary.total?'normal':'empty'});}}
    catch{if(!this._closed&&request===this._request)this.setData({summary:null,status:'error'});}
  },
  async onPullDownRefresh(){try{await this.load();}finally{wx.stopPullDownRefresh();}},
  open(e:{currentTarget:{dataset:{id:string}}}){wx.navigateTo({url:`/pages/meal-record-detail/meal-record-detail?id=${e.currentTarget.dataset.id}`});},
  allPhotos(){wx.navigateTo({url:`/pages/meal-records/meal-records?month=${this.data.month}&photos=1`});},
  discover(){wx.navigateTo({url:'/pages/random/random'});},
});
