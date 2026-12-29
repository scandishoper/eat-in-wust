import { MealRecord, MealOverview, MealPhoto, PageStatus } from '../../data/models';
import { deleteMealRecord, getMealRecords, getMealOverview, getMealPhotos, mealChangesSince, mealRevision } from '../../services/food-data-service';
import { observePrivateMealReset } from '../../services/private-meal-session';
import { ensureApiSession } from '../../services/api-client';
import { currentMealMonth, mealGroups, mealJournalView, mergeMealChanges } from '../../utils/meal-view';
export function createMealRecordsController() { return {
  suggestions(){wx.navigateTo({url:'/pages/catalog-leads/catalog-leads'});},
  data:{month:currentMealMonth(),currentMonth:currentMealMonth(),status:'loading' as PageStatus,summary:null as MealOverview|null,records:[] as MealRecord[],groups:[] as ReturnType<typeof mealGroups>,nextCursor:null as string|null,loadingMore:false,
    gallery:false,photos:[] as MealPhoto[],photoCursor:null as string|null,photoLoading:false,photoError:false,
    coverPhotos:[] as MealPhoto[],monthLabel:'',editionLabel:'',monthFolio:''},
  onLoad(options:{month?:string;photos?:string}) {
    this._startPhotos=options.photos==='1';
    if(/^\d{4}-(0[1-9]|1[0-2])$/.test(options.month||'')&&options.month!>='2000-01'&&options.month!<=currentMealMonth())this.setData({month:options.month!});
    this.setData(mealJournalView([],this.data.month));
    this._off=observePrivateMealReset(()=>{
      // Session setup itself clears private state before installing the new token.
      // Keep its awaited load valid; requests already issued are invalidated below.
      this._request=(this._request||0)+1;
      this._photoRequest=(this._photoRequest||0)+1;
      this._loaded=false;
      this.setData({records:[],groups:[],coverPhotos:[],summary:null,photos:[],nextCursor:null,photoCursor:null,loadingMore:false,photoLoading:false,photoError:false,status:'error',gallery:false});
    });
  },
  onShow(){this.setData({currentMonth:currentMealMonth()});if(!this._loaded)return this.load();return this.syncChanges();},onUnload(){this._closed=true;this._off?.();this._request=(this._request||0)+1;},
  async load(){
    const intent=(this._loadIntent||0)+1;this._loadIntent=intent;const month=this.data.month;
    try{await ensureApiSession();}catch{if(!this._closed&&intent===this._loadIntent)this.setData({status:'error'});return;}if(this._closed||intent!==this._loadIntent)return;
    const request=(this._request||0)+1;this._request=request;this._loaded=false;const revision=mealRevision();this.setData({status:'loading',records:[],...mealJournalView([],month),summary:null,photos:[],gallery:false,nextCursor:null,photoCursor:null,loadingMore:false,photoLoading:false,photoError:false});
    try {const [page,summary]=await Promise.all([getMealRecords(month),getMealOverview(month)]);if(this._closed||request!==this._request||intent!==this._loadIntent)return;
      this._loaded=true;this._revision=revision;
      this.setData({records:page.items,...mealJournalView(page.items,month),nextCursor:page.nextCursor,summary,status:summary.total?'normal':'empty'});
      if(this._startPhotos){this._startPhotos=false;await this.openPhotos();}
    }catch{if(!this._closed&&request===this._request&&intent===this._loadIntent)this.setData({status:'error'});}
  },
  async syncChanges(){
    const changes=mealChangesSince(this._revision);if(changes===null){await this.load();return;}if(!changes.length)return;
    const request=this._request,revision=mealRevision();
    try{const summary=await getMealOverview(this.data.month);if(this._closed||request!==this._request)return;
      const records=mergeMealChanges(this.data.records,changes,this.data.month);this._revision=revision;
      this.setData({records,...mealJournalView(records,this.data.month),summary,status:summary.total?'normal':'empty'});
      if(this.data.gallery)await this.openPhotos();
    }catch{if(!this._closed&&request===this._request)wx.showToast({title:'更新暂未完成，下拉可重试',icon:'none'});}
  },
  async onPullDownRefresh(){try{await this.load();}finally{wx.stopPullDownRefresh();}},
  chooseMonth(e:{detail:{value:string}}){const month=e.detail.value.slice(0,7);if(!/^\d{4}-(0[1-9]|1[0-2])$/.test(month)||month<'2000-01'||month>currentMealMonth()||month===this.data.month)return;this.setData({month});this.load();},
  changeMonth(e:{currentTarget:{dataset:{step:number}}}){const [year,month]=this.data.month.split('-').map(Number);const date=new Date(Date.UTC(year,month-1+Number(e.currentTarget.dataset.step),1));this.chooseMonth({detail:{value:date.toISOString().slice(0,7)}});},
  async onReachBottom(){
    if(this.data.gallery){await this.loadPhotos();return;}
    if(this.data.status!=='normal'||!this.data.nextCursor||this.data.loadingMore)return;const request=this._request;this.setData({loadingMore:true});
    try{const page=await getMealRecords(this.data.month,this.data.nextCursor);if(this._closed||request!==this._request)return;const known=new Set(this.data.records.map(r=>r.id));const records=[...this.data.records,...page.items.filter(r=>!known.has(r.id))];this.setData({records,...mealJournalView(records,this.data.month),nextCursor:page.nextCursor});}
    catch{if(!this._closed&&request===this._request)wx.showToast({title:'暂时无法加载下一页',icon:'none'});}finally{if(!this._closed&&request===this._request)this.setData({loadingMore:false});}
  },
  open(e:{currentTarget:{dataset:{id:string}}}){wx.navigateTo({url:`/pages/meal-record-detail/meal-record-detail?id=${e.currentTarget.dataset.id}`});},
  review(){wx.navigateTo({url:`/pages/meal-review/meal-review?month=${this.data.month}`});},
  discover(){wx.navigateTo({url:'/pages/random/random'});},
  record(){wx.navigateTo({url:'/pages/meal-record-edit/meal-record-edit'});},
  async more(){const request=this._request;try{const action=await wx.showActionSheet({itemList:this.data.status==='normal'?['我的收录建议','本月饭图']:['我的收录建议']});if(this._closed||request!==this._request)return;if(action.tapIndex===0)this.suggestions();if(action.tapIndex===1)await this.openPhotos();}catch{/* Dismissed. */}},
  async actions(e:{currentTarget:{dataset:{id:string}}}){
    const meal=this.data.records.find(r=>r.id===e.currentTarget.dataset.id);if(!meal)return;const request=this._request;
    try{const action=await wx.showActionSheet({itemList:['再记一次','编辑','删除']});if(this._closed||request!==this._request)return;
      if(action.tapIndex===0)wx.navigateTo({url:`/pages/meal-record-edit/meal-record-edit?repeatId=${meal.id}&fresh=1`});
      if(action.tapIndex===1)wx.navigateTo({url:`/pages/meal-record-edit/meal-record-edit?id=${meal.id}`});
      if(action.tapIndex===2){const answer=await wx.showModal({title:'删除这条饭迹？',content:'已提交的公开点评会保留。',confirmText:'删除'});if(!answer.confirm||this._closed||request!==this._request)return;await deleteMealRecord(meal.id);if(!this._closed&&request===this._request)await this.syncChanges();}
    }catch(error){if(error instanceof Error&&!this._closed)wx.showToast({title:'操作未完成，请重试',icon:'none'});}
  },
  async openPhotos(){this._photoRequest=(this._photoRequest||0)+1;this.setData({gallery:true,photos:[],photoCursor:null,photoError:false,photoLoading:false});await this.loadPhotos(true);},
  closePhotos(){this._photoRequest=(this._photoRequest||0)+1;this.setData({gallery:false,photoLoading:false});},
  async loadPhotos(first=false){if(this.data.photoLoading||(!first&&!this.data.photoCursor))return;const request=this._request,photoRequest=this._photoRequest;this.setData({photoLoading:true,photoError:false});
    try{const page=await getMealPhotos(this.data.month,first?undefined:this.data.photoCursor!);if(this._closed||request!==this._request||photoRequest!==this._photoRequest)return;this.setData({photos:[...(first?[]:this.data.photos),...page.items],photoCursor:page.nextCursor});}
    catch{if(!this._closed&&request===this._request&&photoRequest===this._photoRequest)this.setData({photoError:true});}finally{if(!this._closed&&request===this._request&&photoRequest===this._photoRequest)this.setData({photoLoading:false});}
  },
  retryPhotos(){this.loadPhotos(this.data.photos.length===0);},
  morePhotos(){this.loadPhotos();},
}; }
