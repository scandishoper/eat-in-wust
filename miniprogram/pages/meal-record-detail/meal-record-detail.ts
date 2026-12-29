import { MealRecord, PageStatus } from '../../data/models';
import { getMealRecord, deleteMealRecord } from '../../services/food-data-service';
import { apiDownloadMealPhoto, ensureApiSession } from '../../services/api-client';
import { observePrivateMealReset, privateMealEpoch } from '../../services/private-meal-session';
import { mealView } from '../../utils/meal-view';
Page({
  data:{id:'',status:'loading' as PageStatus,meal:null as ReturnType<typeof mealView> | null,busy:false},
  onLoad(options:{id?:string}) {this.setData({id:options.id||''});this._off=observePrivateMealReset(()=>{this._request=(this._request||0)+1;this.setData({meal:null,status:'error'});});},
  onShow(){this.load();},onUnload(){this._closed=true;this._off?.();},
  async load(){
    try{await ensureApiSession();}catch{if(!this._closed)this.setData({status:'error'});return;}if(this._closed)return;
    const request=(this._request||0)+1;this._request=request;if(!this.data.meal)this.setData({status:'loading'});
    try{const meal=await getMealRecord(this.data.id);if(!this._closed&&request===this._request)this.setData({meal:mealView(meal),status:'normal'});}
    catch{if(!this._closed&&request===this._request)this.setData({meal:null,status:'error'});}
  },
  async onPullDownRefresh(){try{await this.load();}finally{wx.stopPullDownRefresh();}},
  edit(){wx.navigateTo({url:`/pages/meal-record-edit/meal-record-edit?id=${this.data.id}`});},
  repeat(){const meal=this.data.meal;if(meal)wx.navigateTo({url:`/pages/meal-record-edit/meal-record-edit?repeatId=${meal.id}&fresh=1`});},
  openDish(){const meal=this.data.meal;if(meal?.dishId)wx.navigateTo({url:`/pages/dish-detail/dish-detail?dishId=${encodeURIComponent(meal.dishId)}`});},
  suggest(){wx.navigateTo({url:`/pages/catalog-leads/catalog-leads?mealId=${this.data.id}`});},
  publish(){const meal=this.data.meal;if(!meal)return;
    if(meal.linkedCommentId){wx.navigateTo({url:`/pages/my-evaluations/my-evaluations`});return;}
    if(meal.dishId)wx.navigateTo({url:`/pages/meal-record-edit/meal-record-edit?id=${meal.id}&share=1`});
  },
  async preview(e:{currentTarget:{dataset:{index:number}}}){const meal=this.data.meal;if(!meal)return;const photo=meal.photos[Number(e.currentTarget.dataset.index)];if(!photo)return;const epoch=privateMealEpoch();try{const path=await apiDownloadMealPhoto(photo.displayUrl);if(!this._closed&&epoch===privateMealEpoch())wx.previewImage({urls:[path],current:path});}catch{if(!this._closed&&epoch===privateMealEpoch())wx.showToast({title:'饭图暂时无法打开',icon:'none'});}},
  async remove(){if(this.data.busy)return;const epoch=privateMealEpoch();const confirmed=await wx.showModal({title:'删除这条饭迹？',content:'已提交的公开点评会保留。',confirmText:'删除',confirmColor:'#A15447'});if(!confirmed.confirm||this._closed||epoch!==privateMealEpoch())return;
    this.setData({busy:true});try{await deleteMealRecord(this.data.id);if(!this._closed&&epoch===privateMealEpoch())wx.navigateBack();}catch{if(!this._closed&&epoch===privateMealEpoch())wx.showToast({title:'删除失败，请重试',icon:'none'});}finally{if(!this._closed)this.setData({busy:false});}
  },
});
