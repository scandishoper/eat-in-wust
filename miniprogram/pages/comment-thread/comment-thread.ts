// Notifications and deep links use the same discussion UI as the sheet.
import { commentShare } from '../../utils/comment-share';
Page({
  onShareAppMessage(event:any) {
    const comment=this.selectComponent('#discussion-panel')?.data?.comment;
    return commentShare(event,comment?.status==='approved'?comment.id:undefined) || {title:'吃在武科',path:'/pages/main-tabs/main-tabs?tab=0',imageUrl:'/images/demo-meal.png'};
  },
  data: { commentId: '', compose: false, replyId: '' },
  onLoad(query: { id?: string; compose?: string; replyId?: string }) {
    this.setData({ commentId: query.id || '', compose: query.compose === '1', replyId: query.replyId || '' });
  },
  async onPullDownRefresh() {
    try { await this.selectComponent('#discussion-panel')?.loadThread(); }
    finally { wx.stopPullDownRefresh(); }
  },
});
