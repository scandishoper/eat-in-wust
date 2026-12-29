import { MealFoodChoice, MealSourceInput, MealVerdict, MealPeriod, PageStatus, StallSearchResult } from '../../data/models';
import { createOpenMealRecord, getMealCapabilities, getDishDetail, getMealRecord, getRecentMealFoods, searchDishes, searchStalls, updateMealRecord, updateMealSource, getMyRating, setRating, updateRating, createComment } from '../../services/food-data-service';
import { favoriteService } from '../../services/favorite-service';
import { apiDownloadMealPhoto, ensureApiSession } from '../../services/api-client';
import { compressAndUploadMealImage, PendingMedia } from '../../services/media-service';
import { observePrivateMealReset, privateMealEpoch, retainPrivateFile } from '../../services/private-meal-session';
import { clearMealDraft, readMealDraft, saveMealDraft } from '../../services/meal-record-state';
import { mealRequestKey, mealTimeParts, periodLabels, suggestedMealPeriod } from '../../utils/meal-view';

interface EditorPhoto extends PendingMedia { remoteUrl?: string; displayUrl?: string; share?:boolean }
Page({
  data: {
    status:'loading' as PageStatus,id:'',dishId:'',dishName:'',locationText:'',image:'',date:'',time:'',today:'',periodLabel:'',
    verdict:null as MealVerdict|null,mealPeriod:null as MealPeriod|null,note:'',noteLength:0,photos:[] as EditorPhoto[],
    saving:false,errorMessage:'',requestKey:'',timeExpanded:false,noteExpanded:false,restored:false,
    keyword:'',choices:[] as MealFoodChoice[],choiceTab:'recent',choiceStatus:'loading' as PageStatus,
    custom:false,foodName:'',shopName:'',customLocation:'',stallId:'',stallKeyword:'',stalls:[] as StallSearchResult[],stallStatus:'empty' as PageStatus,
    linkedCommentId:'',openEnabled:false,share:false,publicText:'',score:0,shareKey:'',savedId:'',shareFailed:false,
  },
  onLoad(options:{id?:string;dishId?:string;fresh?:string;repeatId?:string;share?:string}) {
    this._draftKey=options.id?`edit:${options.id}`:options.dishId?`new:${options.dishId}`:'new';
    this._fresh=options.fresh==='1';
    this._repeatId=options.repeatId;this._shareRequested=options.share==='1';
    this.setData({id:options.id||'',dishId:options.dishId||'',requestKey:mealRequestKey(),shareKey:mealRequestKey()});
    this._off=observePrivateMealReset(()=>{
      if(this._epoch===undefined)return;
      this._invalid=true;this._dirty=false;clearTimeout(this._searchTimer);wx.disableAlertBeforeUnload?.();
      this.setData({status:'error',note:'',photos:[],dishName:'',locationText:'',choices:[],publicText:'',foodName:'',shopName:'',customLocation:'',savedId:'',shareFailed:false,stalls:[],errorMessage:'登录状态已改变，请重新打开饭迹'});
    });
    this.load();
  },
  onHide(){this.keepDraft();},
  onUnload(){this.keepDraft();this._closed=true;this._off?.();clearTimeout(this._searchTimer);clearTimeout(this._stallTimer);},
  async load() {
    if(this._invalid)return;
    this.setData({status:'loading',errorMessage:''});
    try {
      await ensureApiSession();this._epoch=privateMealEpoch();
      if(this._closed)return;
      this.setData({today:mealTimeParts(new Date().toISOString()).date});
      const capabilities=await getMealCapabilities().catch(()=>({openRecords:false}));if(!this.active())return;
      this.setData({openEnabled:capabilities.openRecords});
      const draft=this._fresh?undefined:readMealDraft<any>(this._draftKey);this._fresh=false;
      // Revalidate edit ownership/existence, without blocking on photo downloads.
      if(this.data.id||this._repeatId) {
        const meal=await getMealRecord(this.data.id||this._repeatId);if(!this.active())return;
        this.setData({dishId:meal.dishId||'',custom:!meal.dishId,foodName:meal.dishName,shopName:meal.stallName,customLocation:meal.customLocation||'',stallId:meal.stallId||'',dishName:meal.dishName,locationText:meal.locationText,linkedCommentId:this.data.id?meal.linkedCommentId||'':''});
        this._originalSource=this.source();
        const parts=mealTimeParts(meal.eatenAt);
        if(this.data.id)this.setData({...parts,note:meal.note,noteLength:Array.from(meal.note).length,
          verdict:meal.verdict,mealPeriod:meal.mealPeriod,noteExpanded:!!meal.note,
          photos:meal.photos.map(photo=>({localPath:`media:${photo.id}`,mediaId:photo.id,state:'success',remoteUrl:photo.mediumUrl,displayUrl:photo.displayUrl}))});
        else {const now=mealTimeParts(new Date().toISOString());this.setData({...now,mealPeriod:suggestedMealPeriod(now.time)});}
      } else {
        const parts=mealTimeParts(new Date().toISOString());this.setData({...parts,mealPeriod:suggestedMealPeriod(parts.time)});
        if(this.data.dishId)await this.loadDish(this.data.dishId);
      }
      if(!this.active())return;
      if(draft){this.setData({...draft,photos:draft.photos.map((photo:EditorPhoto)=>({...photo,state:photo.state==='success'?'success':'failed'})),restored:true});this.markDirty();}
      if(this._shareRequested&&this.data.dishId&&!this.data.linkedCommentId)this.setData({share:true});
      if(this.data.dishId)await this.loadRating();
      if(draft?.score&&this.active())this.setData({score:draft.score});
      this.setData({status:'normal',periodLabel:this.data.mealPeriod?periodLabels[this.data.mealPeriod]:''});
      if(!this.data.dishId&&!this.data.custom)this.loadChoices();
    } catch {if(!this._closed&&!this._invalid)this.setData({status:'error',errorMessage:'饭迹暂时无法打开，请重试'});}
  },
  active(){return !this._closed&&!this._invalid&&this._epoch===privateMealEpoch();},
  async loadDish(id:string){
    const dish=await getDishDetail(id);if(!dish)throw Error('DISH_NOT_FOUND');if(!this.active())return;
    this.setData({dishId:id,custom:false,stallId:dish.stallId,dishName:dish.name,locationText:dish.locationText,image:dish.image||'',score:0});await this.loadRating();
  },
  async loadRating(){const dishId=this.data.dishId;if(!dishId)return;try{const rating=await getMyRating(dishId);if(this.active()&&this.data.dishId===dishId){this._rating=rating;this.setData({score:rating?.score||0});}}catch{/* Sharing will retry the rating read before saving. */}},
  source():MealSourceInput {return this.data.dishId?{dishId:this.data.dishId}:this.data.stallId?{stallId:this.data.stallId,foodName:this.data.foodName.trim()}:{foodName:this.data.foodName.trim(),shopName:this.data.shopName.trim(),locationText:this.data.customLocation.trim()};},
  customEntry(){if(!this.data.openEnabled||this.data.linkedCommentId||this.data.savedId)return;this.setData({custom:true,dishId:'',foodName:'',shopName:'',stallId:'',customLocation:'',share:false,publicText:''});this.markDirty();},
  changeFood(){if(this.data.saving||this.data.savedId||this.data.linkedCommentId)return;this.setData({dishId:'',custom:false,share:false,publicText:'',photos:this.data.photos.map(p=>({...p,share:false}))});this.loadChoices();},
  onCustomField(e:{detail:{value:string};currentTarget:{dataset:{field:string}}}){if(this.data.saving||this.data.savedId)return;const field=e.currentTarget.dataset.field;if(!['foodName','shopName','customLocation'].includes(field))return;this.setData({[field]:Array.from(e.detail.value).slice(0,field==='customLocation'?120:80).join('')});this.markDirty();},
  async onStallSearch(e:{detail:{value:string}}){this.setData({stallKeyword:e.detail.value});clearTimeout(this._stallTimer);const key=e.detail.value.trim();this._stallTimer=setTimeout(async()=>{if(!key){this.setData({stalls:[],stallStatus:'empty'});return;}this.setData({stallStatus:'loading'});try{const stalls=await searchStalls(key);if(this.active()&&this.data.stallKeyword.trim()===key)this.setData({stalls,stallStatus:stalls.length?'normal':'empty'});}catch{if(this.active())this.setData({stallStatus:'error'});}},400);},
  selectStall(e:{currentTarget:{dataset:{id:string}}}){const stall=this.data.stalls.find(s=>s.id===e.currentTarget.dataset.id);if(!stall)return;this.setData({stallId:stall.id,shopName:stall.name,stalls:[],stallKeyword:'',customLocation:''});this.markDirty();},
  clearStall(){if(!this.data.saving&&!this.data.savedId){this.setData({stallId:'',shopName:''});this.markDirty();}},
  async selectDish(e:{currentTarget:{dataset:{id?:string;record?:string}}}) {
    if(this._selecting)return;this._selecting=true;
    try{const {id,record}=e.currentTarget.dataset;if(id)await this.loadDish(id);else if(record){const meal=await getMealRecord(record);if(this.active())this.setData({custom:true,dishId:'',foodName:meal.dishName,shopName:meal.stallName,stallId:meal.stallId||'',customLocation:meal.customLocation||''});}if(this.active())this.markDirty();}
    catch{if(this.active())wx.showToast({title:'菜品暂时不可用，请重新选择',icon:'none'});}
    finally{this._selecting=false;}
  },
  choiceTab(e:{currentTarget:{dataset:{tab:string}}}){this.setData({choiceTab:e.currentTarget.dataset.tab,keyword:''});clearTimeout(this._searchTimer);this.loadChoices();},
  onSearch(e:{detail:{value:string}}){this.setData({keyword:e.detail.value});clearTimeout(this._searchTimer);this._choiceRequest=(this._choiceRequest||0)+1;this._searchTimer=setTimeout(()=>this.loadChoices(),400);},
  async loadChoices(){
    const request=(this._choiceRequest||0)+1;this._choiceRequest=request;
    const keyword=this.data.keyword.trim();this.setData({choiceStatus:'loading',choices:[]});
    try {
      const choices:MealFoodChoice[]=keyword?(await searchDishes(keyword)).map(d=>({dishId:d.id,dishName:d.name,locationText:d.locationText||d.stallName})):
        this.data.choiceTab==='favorites'?favoriteService.getFavorites().map(d=>({dishId:d.dishId,dishName:d.name,locationText:d.locationText||d.stallName||''})):await getRecentMealFoods();
      if(!this.active()||request!==this._choiceRequest)return;
      this.setData({choices,choiceStatus:choices.length?'normal':'empty'});
    }catch{if(this.active()&&request===this._choiceRequest)this.setData({choiceStatus:'error'});}
  },
  keepDraft(){
    if(!this._dirty||!this.active())return;
    const {dishId,dishName,locationText,image,date,time,verdict,mealPeriod,note,noteLength,photos,requestKey,noteExpanded}=this.data;
    const {custom,foodName,shopName,customLocation,stallId,share,publicText,score,shareKey,savedId,shareFailed}=this.data;
    saveMealDraft(this._draftKey,{dishId,dishName,locationText,image,date,time,verdict,mealPeriod,note,noteLength,photos,requestKey,noteExpanded,custom,foodName,shopName,customLocation,stallId,share,publicText,score,shareKey,savedId,shareFailed});
  },
  markDirty(){this._dirty=true;this.keepDraft();wx.enableAlertBeforeUnload?.({message:'尚未保存，本次登录中会保留草稿。'});},
  async discardDraft(){
    const epoch=privateMealEpoch();const answer=await wx.showModal({title:'放弃这份草稿？',confirmText:'放弃',confirmColor:'#A15447'});
    if(!answer.confirm||epoch!==privateMealEpoch()||!this.active())return;
    clearMealDraft(this._draftKey);this._dirty=false;wx.disableAlertBeforeUnload?.();this.leave();
  },
  toggleTime(){this.setData({timeExpanded:!this.data.timeExpanded});},
  addNote(){this.setData({noteExpanded:true});},
  onDate(e:{detail:{value:string}}){if(this.data.saving)return;this.setData({date:e.detail.value});this.markDirty();},
  onTime(e:{detail:{value:string}}){if(this.data.saving)return;this.setData({time:e.detail.value});this.markDirty();},
  onNote(e:{detail:{value:string}}){if(this.data.saving)return;const chars=Array.from(e.detail.value).slice(0,500);this.setData({note:chars.join(''),noteLength:chars.length});this.markDirty();},
  onVerdict(e:{currentTarget:{dataset:{value:MealVerdict}}}){if(this.data.saving)return;const value=e.currentTarget.dataset.value;this.setData({verdict:this.data.verdict===value?null:value});this.markDirty();},
  onPeriod(e:{currentTarget:{dataset:{value:MealPeriod}}}){if(this.data.saving)return;const value=e.currentTarget.dataset.value;const period=this.data.mealPeriod===value?null:value;this.setData({mealPeriod:period,periodLabel:period?periodLabels[period]:''});this.markDirty();},
  async choosePhotos(){
    if(this.data.saving||this._choosing)return;const remaining=3-this.data.photos.length;if(remaining<=0)return;
    this._choosing=true;const epoch=privateMealEpoch();
    try {
      const result=await wx.chooseMedia({count:remaining,mediaType:['image'],sourceType:['album','camera'],sizeType:['compressed']});
      const added=result.tempFiles.slice(0,remaining).map(file=>({localPath:file.tempFilePath,state:'pending' as const}));
      if(!this.active()||epoch!==privateMealEpoch())return;for(const photo of added)retainPrivateFile(photo.localPath,epoch);
      this.setData({photos:[...this.data.photos,...added]});this.markDirty();for(const photo of added)this.upload(photo.localPath);
    }catch{/* Selection cancelled. */}finally{this._choosing=false;}
  },
  async upload(localPath:string){
    if(!this.active())return;const epoch=privateMealEpoch();
    this.setData({photos:this.data.photos.map(p=>p.localPath===localPath?{...p,state:'uploading'}:p)});
    try{const result=await compressAndUploadMealImage(localPath);if(!this.active()||epoch!==privateMealEpoch())return;this.setData({photos:this.data.photos.map(p=>p.localPath===localPath?{...p,state:'success',mediaId:result.id}:p)});}
    catch{if(this.active()&&epoch===privateMealEpoch())this.setData({photos:this.data.photos.map(p=>p.localPath===localPath?{...p,state:'failed'}:p)});}
    finally{this.keepDraft();}
  },
  retry(e:{currentTarget:{dataset:{path:string}}}){const photo=this.data.photos.find(p=>p.localPath===e.currentTarget.dataset.path);if(!this.data.saving&&photo&&photo.state==='failed')this.upload(photo.localPath);},
  remove(e:{currentTarget:{dataset:{path:string}}}){if(this.data.saving)return;this.setData({photos:this.data.photos.filter(p=>p.localPath!==e.currentTarget.dataset.path)});this.markDirty();},
  async preview(e:{currentTarget:{dataset:{path:string}}}){
    const photo=this.data.photos.find(p=>p.localPath===e.currentTarget.dataset.path);if(!photo)return;
    try{const path=photo.displayUrl?await apiDownloadMealPhoto(photo.displayUrl):photo.localPath;if(this.active())wx.previewImage({current:path,urls:[path]});}
    catch{if(this.active())wx.showToast({title:'饭图暂时无法打开',icon:'none'});}
  },
  leave(){if(getCurrentPages().length>1)wx.navigateBack();else wx.redirectTo({url:'/pages/meal-records/meal-records'});},
  toggleShare(e:{detail:{value:boolean}}){if(this.data.saving||this.data.savedId)return;this.setData({share:e.detail.value});this.markDirty();},
  onPublicText(e:{detail:{value:string}}){if(this.data.saving)return;this.setData({publicText:Array.from(e.detail.value).slice(0,120).join('')});this.markDirty();},
  useNote(){if(!this.data.saving){this.setData({publicText:Array.from(this.data.note).slice(0,120).join('')});this.markDirty();}},
  onScore(e:{detail:{value:number}}){if(!this.data.saving){this.setData({score:e.detail.value});this.markDirty();}},
  togglePhotoShare(e:{currentTarget:{dataset:{path:string}}}){if(this.data.saving)return;this.setData({photos:this.data.photos.map(p=>p.localPath===e.currentTarget.dataset.path?{...p,share:!p.share}:p)});this.markDirty();},
  finish(){this._dirty=false;clearMealDraft(this._draftKey);wx.disableAlertBeforeUnload?.();this.leave();},
  async shareSaved(){
    const rating=await getMyRating(this.data.dishId);if(!this.active())return;
    if(rating?.score!==this.data.score){if(rating)await updateRating(this.data.dishId,this.data.score);else await setRating(this.data.dishId,this.data.score);}
    if(!this.active())return;
    const mediaIds=this.data.photos.filter(p=>p.share).map(p=>p.mediaId!);
    if(this.data.publicText.trim()||mediaIds.length)await createComment(this.data.dishId,this.data.publicText.trim(),[],{mealRecordId:this.data.savedId,mealMediaIds:mediaIds,requestKey:this.data.shareKey});
  },
  async save(){
    if(this.data.saving||this.data.status!=='normal'||!this.active())return;
    if(!this.data.dishId&&!this.data.foodName.trim()){wx.showToast({title:'写下这顿吃了什么',icon:'none'});return;}
    if(this.data.share&&!this.data.score){wx.showToast({title:'请选择公开评价的星级',icon:'none'});return;}
    if(this.data.photos.some(p=>p.state!=='success')){wx.showToast({title:'请先完成图片上传或移除失败图片',icon:'none'});return;}
    const epoch=privateMealEpoch();this.setData({saving:true});
    try{
      const input={eatenAt:new Date(`${this.data.date}T${this.data.time}:00+08:00`).toISOString(),verdict:this.data.verdict,mealPeriod:this.data.mealPeriod,note:this.data.note,mediaIds:this.data.photos.map(p=>p.mediaId!)};
      if(!this.data.savedId){
        const source=this.source();
        if(this.data.id&&JSON.stringify(source)!==JSON.stringify(this._originalSource)){await updateMealSource(this.data.id,source);this._originalSource=source;}
        if(!this.active())return;
        const meal=this.data.id?await updateMealRecord(this.data.id,input):await createOpenMealRecord(source,this.data.requestKey,input);
        if(!this.active())return;this.setData({savedId:meal.id});this.keepDraft();
      }
      if(!this.active()||epoch!==privateMealEpoch())return;
      if(this.data.share)await this.shareSaved();if(!this.active())return;
      wx.showToast({title:this.data.share?'饭迹与评价已保存':'已保存饭迹',icon:'success'});this.finish();
    }catch{if(this.active()){this.setData({shareFailed:!!this.data.savedId});this.keepDraft();wx.showToast({title:this.data.savedId?'饭迹已保存，评价可重试':'保存失败，请重试',icon:'none'});}}
    finally{if(this.active())this.setData({saving:false});}
  },
});
