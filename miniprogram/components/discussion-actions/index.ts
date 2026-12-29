import { observeDiscussionLike, setDiscussionLike } from '../../services/food-data-service';
import { observeApiLogout } from '../../services/api-client';
const cleanups = new WeakMap<object, () => void>();
const logoutCleanups = new WeakMap<object, () => void>();
const versions = new WeakMap<object, number>();
Component({
  properties: { targetId: String, kind: { type: String, value: 'comment' }, likeCount: { type: Number, value: 0 },
    likedByMe: { type: Boolean, value: false }, replyCount: { type: Number, value: 0 }, share: { type: Boolean, value: false } },
  data: { liveLikes: 0, liked: false, busy: false },
  observers: { 'targetId, kind, likeCount, likedByMe': function(id: string, kind: 'comment' | 'reply', count: number, liked: boolean) {
    versions.set(this, (versions.get(this) || 0) + 1); cleanups.get(this)?.();
    this.setData({ liveLikes: count || 0, liked: Boolean(liked), busy: false });
    cleanups.set(this, observeDiscussionLike(kind, id, value => this.setData({ liveLikes: value.likeCount < 0 ? this.data.liveLikes : value.likeCount, liked: value.likedByMe })));
  } },
  lifetimes: {
    attached() { logoutCleanups.set(this, observeApiLogout(() => { versions.set(this,(versions.get(this)||0)+1); this.setData({liked:false,busy:false}); })); },
    detached() { versions.set(this,(versions.get(this)||0)+1); cleanups.get(this)?.(); cleanups.delete(this); logoutCleanups.get(this)?.(); logoutCleanups.delete(this); },
  },
  methods: {
    stop() {},
    onReply() { this.triggerEvent('reply'); },
    async onLike() {
      if (this.data.busy || !this.data.targetId) return;
      const version = versions.get(this), before = { liveLikes: this.data.liveLikes, liked: this.data.liked };
      this.setData({ busy: true, liked: !before.liked, liveLikes: Math.max(0,before.liveLikes+(before.liked?-1:1)) });
      try {
        const state = await setDiscussionLike(this.data.kind, this.data.targetId, !before.liked);
        if (versions.get(this) === version) this.setData({ liveLikes: state.likeCount, liked: state.likedByMe });
      } catch (error) {
        if (versions.get(this) === version) { this.setData(before); wx.showToast({title:error instanceof Error ? error.message : '操作失败，请重试',icon:'none'}); }
      } finally { if (versions.get(this) === version) this.setData({ busy: false }); }
    },
  },
});
