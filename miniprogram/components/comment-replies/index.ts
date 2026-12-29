import type { CommentReply } from '../../data/models';
import type { DiscussionRequest } from '../discussion-panel/index';
import { getCommentThread } from '../../services/food-data-service';
import { ApiClientError } from '../../services/api-client';

const versions = new WeakMap<object, number>();
Component({
  properties: { commentId: { type: String, value: '' }, count: { type: Number, value: 0 }, previews: { type: Array, value: [] }, likeCount: { type: Number, value: 0 }, likedByMe: { type: Boolean, value: false } },
  data: { expanded: false, status: 'normal', visibleReplies: [] as CommentReply[], liveCount: 0, unavailable: false },
  observers: {
    'commentId, count, previews': function(_id: string, count: number, previews: CommentReply[]) {
      versions.set(this, (versions.get(this) || 0) + 1);
      this.setData({ expanded: false, status: 'normal', visibleReplies: (previews || []).slice(0, 2), liveCount: count, unavailable: false });
    },
  },
  lifetimes: { detached() { versions.set(this, (versions.get(this) || 0) + 1); } },
  methods: {
    async onExpand() {
      if (this.data.expanded && this.data.status !== 'error') {
        versions.set(this, (versions.get(this) || 0) + 1);
        this.setData({ expanded: false, status: 'normal', visibleReplies: (this.data.previews as CommentReply[]).slice(0, 2) }); return;
      }
      const version = (versions.get(this) || 0) + 1;
      versions.set(this, version);
      this.setData({ expanded: true, status: 'loading' });
      try {
        const result = await getCommentThread(this.data.commentId);
        if (versions.get(this) !== version) return;
        this.setData({ status: 'normal', visibleReplies: result.items.slice(0, 5), liveCount: result.comment.replyCount || 0 });
      } catch (error) {
        if (versions.get(this) !== version) return;
        const unavailable = error instanceof ApiClientError && error.statusCode === 404;
        this.setData({ status: 'error', unavailable, ...(unavailable ? { visibleReplies: [], liveCount: 0 } : {}) });
      }
    },
    showDiscussion(compose: boolean, targetId = '') {
      const id = this.data.commentId;
      if (!id || this.data.unavailable) return;
      const page = getCurrentPages().slice(-1)[0] as { selectComponent(selector: string): unknown } | undefined;
      const panel = page?.selectComponent('#discussion-panel') as { open(request: DiscussionRequest): void } | undefined;
      if (!panel) { wx.navigateTo({ url: `/pages/comment-thread/comment-thread?id=${encodeURIComponent(id)}${compose ? '&compose=1' : ''}${targetId ? '&replyId=' + encodeURIComponent(targetId) : ''}` }); return; }
      const version = versions.get(this);
      panel.open({ id, compose, targetId, onChange: result => {
        if (versions.get(this) !== version || this.data.commentId !== id) return;
        this.setData({ liveCount: result.comment.replyCount || 0, status: 'normal', visibleReplies: result.items.slice(0, this.data.expanded ? 5 : 2) });
      } });
    },
    onOpen() { this.showDiscussion(false); },
    onReply() { this.showDiscussion(true); },
    onReplyTarget(event: MiniProgramTapEvent) { this.showDiscussion(true, String(event.currentTarget.dataset.id || '')); },
  },
});
