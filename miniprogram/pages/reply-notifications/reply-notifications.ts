import type { ReplyNotification } from '../../data/models';
import { getReplyNotifications, markReplyNotificationRead } from '../../services/food-data-service';
Page({
  data: { status: 'loading', items: [] as ReplyNotification[], nextCursor: '', loadingMore: false, marking: false },
  onShow() { this.load(); },
  async onPullDownRefresh() { try { await this.load(); } finally { wx.stopPullDownRefresh(); } },
  onReachBottom() { this.loadMore(); },
  async load() {
    try { const result = await getReplyNotifications(); this.setData({ status: result.items.length ? 'normal' : 'empty', items: result.items, nextCursor: result.nextCursor || '' }); }
    catch { this.setData({ status: 'error' }); }
  },
  async loadMore() {
    if (this.data.loadingMore || !this.data.nextCursor) return;
    this.setData({ loadingMore: true });
    try {
      const result = await getReplyNotifications(this.data.nextCursor), seen = new Set(this.data.items.map((n) => n.id));
      this.setData({ items: [...this.data.items,...result.items.filter((n) => !seen.has(n.id))], nextCursor: result.nextCursor || '' });
    } catch { wx.showToast({ title: '加载失败，请重试', icon: 'none' }); }
    finally { this.setData({ loadingMore: false }); }
  },
  async onOpen(event: MiniProgramTapEvent) {
    const notification = this.data.items.find((n) => n.id===event.currentTarget.dataset.id); if (!notification) return;
    try { await markReplyNotificationRead(notification.id); this.setData({ items: this.data.items.map((n) => n.id===notification.id ? { ...n, unread: false } : n) }); }
    catch { wx.showToast({ title: '已读状态同步失败', icon: 'none' }); }
    wx.navigateTo({ url: `/pages/comment-thread/comment-thread?id=${encodeURIComponent(notification.commentId)}&replyId=${encodeURIComponent(notification.replyId)}` });
  },
  async onReadAll() {
    if (this.data.marking) return;
    this.setData({ marking: true });
    try { await markReplyNotificationRead(); this.setData({ items: this.data.items.map((n) => ({ ...n, unread: false })) }); }
    catch { wx.showToast({ title: '操作失败，请重试', icon: 'none' }); }
    finally { this.setData({ marking: false }); }
  },
});
