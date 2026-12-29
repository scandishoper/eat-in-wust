import type { CommentReply, CommentReplyGroup, PublicCommentFeedItem } from '../../data/models';
import { COMMENT_REPORT_REASON_LABELS, CommentReportReason } from '../../data/models';
import { getCommentThread, getCommentReplyGroup, createCommentReply, deleteMyReply, reportReply, setDiscussionReading } from '../../services/food-data-service';
import { ApiClientError, observeApiLogout } from '../../services/api-client';
import type { CommentThreadPage } from '../../data/models';

function requestKey(): string {
  return 'xxxxxxxx-xxxx-4xxx-yxxx-xxxxxxxxxxxx'.replace(/[xy]/g, (c) => {
    const n = Math.floor(Math.random()*16); return (c==='x' ? n : (n&3)|8).toString(16);
  });
}
function view(reply: CommentReply) {
  const date = new Date(reply.createdAt);
  return { ...reply, timeLabel: `${date.getMonth()+1}月${date.getDate()}日 ${String(date.getHours()).padStart(2,'0')}:${String(date.getMinutes()).padStart(2,'0')}`,
    statusLabel: reply.status==='pending' ? '审核中' : reply.status==='rejected' ? '未通过' : '' };
}

function groupView(group: CommentReplyGroup) {
  return { ...group, root: group.root ? view(group.root) : null, items: group.items.map(view), visibleItems: group.items.slice(0,2).map(view), expanded: false, loading: false, error: '' };
}



export interface DiscussionRequest {
  id: string;
  compose?: boolean;
  targetId?: string;
  onChange?: (result: CommentThreadPage) => void;
}
const requests = new WeakMap<object, DiscussionRequest>();
const versions = new WeakMap<object, number>();
const reads = new WeakMap<object, number>();
const cleanups = new WeakMap<object, () => void>();
const tabBars = new WeakMap<object, { setDiscussionOpen(value: boolean): void }>();
function coverTabBar(self: object, covered: boolean) {
  if (covered) {
    const page = getCurrentPages().slice(-1)[0] as { getTabBar?(): any } | undefined;
    const bar = page?.getTabBar?.();
    if (typeof bar?.setDiscussionOpen === 'function') tabBars.set(self, bar);
  }
  tabBars.get(self)?.setDiscussionOpen(covered);
  if (!covered) tabBars.delete(self);
}
const drafts = new WeakMap<object, Map<string, { draft: string; requestKey: string }>>();
const invalidate = (self: object) => { const value = (versions.get(self) || 0) + 1; versions.set(self, value); return value; };
const draftKey = (root: string, target: string) => root + ':' + target;
Component({
  properties: { standalone: { type: Boolean, value: false }, threadId: { type: String, value: '' }, initialCompose: { type: Boolean, value: false }, initialReplyId: { type: String, value: '' } },
  observers: { 'threadId, initialCompose, initialReplyId': function(id: string, compose: boolean, targetId: string) { if (id) this.open({ id, compose, targetId }); } },
  lifetimes: {
    attached() {
      cleanups.set(this, observeApiLogout(() => {
        setDiscussionReading(false);
        coverTabBar(this, false);
        invalidate(this); drafts.delete(this); requests.delete(this);
        this.setData({ visible: false, commentId: '', comment: null, replies: [], groups: [], ownReplies: [], focusedReply: null, draft: '', requestKey: '', inputFocus: false, submitting: false, actionBusy: false, keyboardHeight: 0 });
      }));
    },
    detached() { if (this.data.visible) setDiscussionReading(false); invalidate(this); coverTabBar(this, false); cleanups.get(this)?.(); cleanups.delete(this); drafts.delete(this); requests.delete(this); },
  },
  pageLifetimes: {
    hide() { if (this.data.visible) setDiscussionReading(false); coverTabBar(this, false); this.setData({ inputFocus: false, keyboardHeight: 0 }); },
    show() { if (this.data.visible) { setDiscussionReading(true); if (!this.data.standalone) coverTabBar(this, true); } },
  },
  data: {
    visible: false, keyboardHeight: 0, pendingTarget: '', targetUnavailable: false,
    commentId: '', status: 'loading', comment: null as PublicCommentFeedItem | null,
    replies: [] as ReturnType<typeof view>[], ownReplies: [] as ReturnType<typeof view>[],
    groups: [] as ReturnType<typeof groupView>[],
    focusedReply: null as ReturnType<typeof view> | null, focusId: '', nextCursor: '', loadingMore: false,
    ownNextCursor: '', loadingOwn: false,
    composerOpen: false, inputFocus: false, replyToReplyId: '', replyToLabel: '', draft: '', requestKey: '',
    submitting: false, submitError: '', actionBusy: false, threadUnavailable: false,
  },
  methods: {

    open(request: DiscussionRequest) {
      if (this.data.submitting || this.data.actionBusy || !request.id) return;
      this.saveDraft();
      invalidate(this);
      requests.set(this, request);
      setDiscussionReading(true);
      if (!this.data.standalone) coverTabBar(this, true);
      const saved = drafts.get(this)?.get(draftKey(request.id, ''));
      this.setData({
        visible: true, commentId: request.id, focusId: request.targetId || '', pendingTarget: request.compose ? request.targetId || '' : '',
        status: 'loading', comment: null, replies: [], groups: [], ownReplies: [], focusedReply: null, nextCursor: '', ownNextCursor: '',
        loadingMore: false, loadingOwn: false, actionBusy: false, threadUnavailable: false, keyboardHeight: 0,
        composerOpen: Boolean(request.compose), inputFocus: false, replyToReplyId: '', replyToLabel: '',
        draft: saved?.draft || '', requestKey: saved?.requestKey || '', submitError: '', targetUnavailable: false,
      });
      return this.loadThread();
    },
    saveDraft() {
      if (!this.data.commentId) return;
      let saved = drafts.get(this);
      if (!saved) { saved = new Map(); drafts.set(this, saved); }
      const key = draftKey(this.data.commentId, this.data.replyToReplyId);
      if (this.data.draft) saved.set(key, { draft: this.data.draft, requestKey: this.data.requestKey });
      else saved.delete(key);
    },
    close() {
      if (this.data.submitting || this.data.actionBusy) return;
      this.saveDraft(); invalidate(this); requests.delete(this);
      coverTabBar(this, false);
      setDiscussionReading(false);
      this.setData({ visible: false, inputFocus: false, keyboardHeight: 0 });
      wx.hideKeyboard();
    },
    onKeyboard(event: { detail: { height: number } }) {
      this.setData({ keyboardHeight: this.data.visible && this.data.composerOpen ? Math.max(0, event.detail.height || 0) : 0 });
    },
  async loadThread() {
    const version = versions.get(this), id = this.data.commentId;
    const read=(reads.get(this)||0)+1; reads.set(this,read);
    try {
      const result = await getCommentThread(id, undefined, this.data.focusId || undefined, undefined, true);
      if (versions.get(this) !== version || reads.get(this)!==read) return;
      this.setData({ status: 'normal', loadingMore:false, loadingOwn:false, threadUnavailable: false, comment: result.comment, replies: result.items.map(view), groups: (result.groups || []).map(groupView), ownReplies: result.ownReplies.map(view),
        focusedReply: result.focusedReply && !result.items.some((r) => r.id===result.focusedReply!.id) ? view(result.focusedReply) : null,
        nextCursor: result.nextCursor || '', ownNextCursor: result.ownNextCursor || '', replyToLabel: this.data.replyToReplyId ? this.data.replyToLabel : result.comment.authorLabel,
        inputFocus: this.data.visible && this.data.composerOpen });
      if (this.data.pendingTarget) {
        const target = this.data.pendingTarget;
        this.setData({ pendingTarget: '' });
        this.openComposer(target);
      }
      requests.get(this)?.onChange?.(result);
    } catch (error) {
      if (versions.get(this) !== version || reads.get(this)!==read) return;
      const unavailable = error instanceof ApiClientError && error.statusCode===404;
      this.setData({ status: 'error', threadUnavailable: unavailable, inputFocus: false, keyboardHeight: 0, ...(unavailable ? { comment: null, replies: [], groups: [], ownReplies: [], focusedReply: null, composerOpen: false } : {}) });
    }
  },
  async loadMore() {
    if (!this.data.nextCursor || this.data.loadingMore || this.data.status!=='normal') return;
    this.setData({ loadingMore: true });
    const version = versions.get(this), read=reads.get(this);
    try {
      const result = await getCommentThread(this.data.commentId,this.data.nextCursor,undefined,undefined,true);
      if (versions.get(this) !== version || reads.get(this)!==read) return;
      const existing = new Set(this.data.replies.map((r) => r.id));
      const replies = [...this.data.replies,...result.items.filter((r) => !existing.has(r.id)).map(view)];
      const groupIds = new Set(this.data.groups.map(g=>g.id));
      this.setData({ replies, groups:[...this.data.groups,...(result.groups || []).filter(g=>!groupIds.has(g.id)).map(groupView)], nextCursor: result.nextCursor || '',
        focusedReply: replies.some((r) => r.id===this.data.focusId) ? null : this.data.focusedReply });
    } catch (error) {
      if (versions.get(this) !== version || reads.get(this)!==read) return;
      if (error instanceof ApiClientError && error.statusCode===404) await this.loadThread();
      else wx.showToast({ title: '加载失败，请重试', icon: 'none' });
    } finally { if (versions.get(this) === version && reads.get(this)===read) this.setData({ loadingMore: false }); }
  },
  async onExpandGroup(event: MiniProgramTapEvent) {
    const id=String(event.currentTarget.dataset.id), group=this.data.groups.find(g=>g.id===id);
    if (!group || group.loading) return;
    const version=versions.get(this), read=reads.get(this);
    const update=(changes:object)=>this.setData({groups:this.data.groups.map(g=>g.id===id?{...g,...changes}:g)});
    update({expanded:true,visibleItems:group.items,error:''});
    if (!group.nextCursor) return;
    update({loading:true});
    try {
      const result=await getCommentReplyGroup(this.data.commentId,id,group.nextCursor);
      if (versions.get(this)!==version || reads.get(this)!==read) return;
      const known=new Set(group.items.map(r=>r.id));
      const items=[...group.items,...result.items.filter(r=>!known.has(r.id)).map(view)];
      update({root:result.root?view(result.root):null,items,visibleItems:items,nextCursor:result.nextCursor||'',replyCount:result.replyCount});
      const seen=new Set(this.data.replies.map(r=>r.id));
      this.setData({replies:[...this.data.replies,...items.filter(r=>!seen.has(r.id))],focusedReply:items.some(r=>r.id===this.data.focusId)?null:this.data.focusedReply});
    } catch(error) {
      if (versions.get(this)!==version || reads.get(this)!==read) return;
      if (error instanceof ApiClientError && error.statusCode===404) await this.loadThread();
      else update({error:'回复加载失败，点击重试'});
    } finally { if (versions.get(this)===version && reads.get(this)===read) update({loading:false}); }
  },
  onCollapseGroup(event:MiniProgramTapEvent) {
    const id=String(event.currentTarget.dataset.id);
    this.setData({groups:this.data.groups.map(g=>g.id===id&&!g.loading?{...g,expanded:false,visibleItems:g.items.slice(0,2)}:g)});
  },
  async loadMoreOwn() {
    if (!this.data.ownNextCursor || this.data.loadingOwn || this.data.status!=='normal') return;
    this.setData({ loadingOwn: true });
    const version = versions.get(this), read=reads.get(this);
    try {
      const result = await getCommentThread(this.data.commentId, undefined, undefined, this.data.ownNextCursor, true);
      if (versions.get(this) !== version || reads.get(this)!==read) return;
      const seen = new Set(this.data.ownReplies.map((r) => r.id));
      this.setData({ ownReplies: [...this.data.ownReplies,...result.ownReplies.filter((r) => !seen.has(r.id)).map(view)], ownNextCursor: result.ownNextCursor || '' });
    } catch (error) {
      if (versions.get(this) !== version || reads.get(this)!==read) return;
      if (error instanceof ApiClientError && error.statusCode===404) await this.loadThread();
      else wx.showToast({ title: '加载失败，请重试', icon: 'none' });
    } finally { if (versions.get(this) === version && reads.get(this)===read) this.setData({ loadingOwn: false }); }
  },
  onReplyRoot() { this.openComposer(''); },
  onReply(event: MiniProgramTapEvent) { this.openComposer(String(event.currentTarget.dataset.id || '')); },
  openComposer(id: string) {
    if (this.data.submitting || !this.data.comment || this.data.status!=='normal') return;
    const reply = [...this.data.replies,...this.data.ownReplies,...(this.data.focusedReply ? [this.data.focusedReply] : [])].find((r) => r.id===id);
    if (id && (!reply || reply.status!=='approved')) {
      this.setData({ submitError: '这条回复已不可见，请重新选择回复对象', targetUnavailable: true, inputFocus: false });
      return;
    }
    this.saveDraft();
    const saved = drafts.get(this)?.get(draftKey(this.data.commentId, id));
    this.setData({ composerOpen: true, inputFocus: true, replyToReplyId: id, replyToLabel: reply?.authorLabel || this.data.comment.authorLabel,
      draft: saved?.draft || '', requestKey: saved?.requestKey || '', submitError: '', targetUnavailable: false });
  },
  onCloseComposer() { if (!this.data.submitting) { this.saveDraft(); this.setData({ composerOpen: false, inputFocus: false, keyboardHeight: 0 }); wx.hideKeyboard(); } },
  onInput(event: { detail: { value: string } }) { if (!this.data.submitting) this.setData({ draft: event.detail.value, requestKey: '', submitError: this.data.targetUnavailable ? '这条回复已不可见，请重新选择回复对象' : '' }); },
  onStopBubble() {},
  async onSubmit() {
    if (this.data.submitting || this.data.targetUnavailable || this.data.status !== 'normal') return;
    const version = versions.get(this);
    const content = this.data.draft.trim();
    if (!content || Array.from(content).length>500) { this.setData({ submitError: '请输入 1–500 字的回复' }); return; }
    const key = this.data.requestKey || requestKey();
    this.setData({ submitting: true, requestKey: key, submitError: '' });
    try {
      const result = await createCommentReply(this.data.commentId,content,key,this.data.replyToReplyId || undefined);
      if (versions.get(this) !== version) return;
      this.setData({ draft: '', requestKey: '', composerOpen: false, inputFocus: false, keyboardHeight: 0 });
      this.saveDraft();
      wx.hideKeyboard();
      wx.showToast({ title: result.status === 'approved' ? '回复已发布' : result.status === 'rejected' ? '回复未通过' : result.status === 'deleted' ? '这条回复已删除' : '已提交，审核中', icon: 'none' });
      await this.loadThread();
    } catch (error) {
      if (versions.get(this) !== version) return;
      this.setData({ submitError: error instanceof Error ? error.message : '提交失败，请重试' });
      if (error instanceof ApiClientError && error.code === 'REPLY_TARGET_UNAVAILABLE') {
        this.setData({ targetUnavailable: true, submitError: '这条回复已不可见，请重新选择回复对象' });
      } else if (error instanceof ApiClientError && error.code === 'REQUEST_KEY_CONFLICT') {
        this.setData({ requestKey: '' });
      }
      if (error instanceof ApiClientError && error.statusCode===404) await this.loadThread();
    } finally { if (versions.get(this) === version) this.setData({ submitting: false }); }
  },
  onOpenDish() { if (this.data.comment) wx.navigateTo({ url: `/pages/dish-detail/dish-detail?dishId=${encodeURIComponent(this.data.comment.dishId)}` }); },
  onPreview(event: MiniProgramTapEvent) {
    const index = Number(event.currentTarget.dataset.index || 0), comment = this.data.comment;
    const urls = comment?.imageDisplayUrls?.length ? comment.imageDisplayUrls : comment?.images || [];
    if (urls.length) wx.previewImage({ current: urls[index], urls });
  },
  async removeReply(id: string) {
    if (this.data.actionBusy) return;
    const version = versions.get(this);
    this.setData({ actionBusy: true });
    try {
      const confirmation = await wx.showModal({ title: '删除这条回复？', confirmColor: '#176345' });
      if (!confirmation.confirm || versions.get(this) !== version) return;
      await deleteMyReply(id);
      if (versions.get(this) === version) await this.loadThread();
    }
    catch { if (versions.get(this) === version) wx.showToast({ title: '删除失败，请重试', icon: 'none' }); }
    finally { if (versions.get(this) === version) this.setData({ actionBusy: false }); }
  },
  onRemove(event: MiniProgramTapEvent) { this.removeReply(String(event.currentTarget.dataset.id || '')); },
  async report(id: string) {
    if (this.data.actionBusy) return;
    const version = versions.get(this);
    const reasons = Object.keys(COMMENT_REPORT_REASON_LABELS) as CommentReportReason[];
    this.setData({ actionBusy: true });
    try {
      const selection = await wx.showActionSheet({ itemList: reasons.map((r) => COMMENT_REPORT_REASON_LABELS[r]) });
      if (versions.get(this) !== version) return;
      const result = await reportReply(id,reasons[selection.tapIndex]);
      if (versions.get(this) !== version) return;
      wx.showToast({ title: result.alreadyReported ? '你已举报过这条回复' : '举报已提交', icon: 'none' });
    } catch (error) { if (versions.get(this) === version && !(error && String((error as { errMsg?: string }).errMsg).includes('cancel'))) wx.showToast({ title: '举报失败，请重试', icon: 'none' }); }
    finally { if (versions.get(this) === version) this.setData({ actionBusy: false }); }
  },
  onReport(event: MiniProgramTapEvent) { this.report(String(event.currentTarget.dataset.id || '')); },
  },
});
