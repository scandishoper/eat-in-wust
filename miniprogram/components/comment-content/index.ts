import { formatExperienceTitle } from '../../data/experience-config';
import { queueCommentRead, observeReadingContext, isReadingContextAllowed } from '../../services/food-data-service';
import { readingExposure } from '../../utils/reading-exposure';
const ready = new WeakSet<object>(), hidden = new WeakSet<object>();
const readingStops = new WeakMap<object, () => void>(), contextStops = new WeakMap<object, () => void>();

Component({
  properties: {
    active: {type: Boolean, value: true},
    comment: { type: Object, value: null }, showDish: { type: Boolean, value: false }, compact: { type: Boolean, value: false },
    actions: { type: Boolean, value: true }, canDelete: { type: Boolean, value: false }, canReport: { type: Boolean, value: false },
  },
  data: { author: '', initial: '', title: '', time: '', rating: '', longContent: false, expanded: false },
  lifetimes: {
    ready() { ready.add(this); contextStops.set(this, observeReadingContext(() => this.restartReading())); this.restartReading(); },
    detached() { ready.delete(this); readingStops.get(this)?.(); readingStops.delete(this); contextStops.get(this)?.(); contextStops.delete(this); },
  },
  pageLifetimes: {
    hide() { hidden.add(this); readingStops.get(this)?.(); },
    show() { hidden.delete(this); this.restartReading(); },
  },
  observers: {
    active() { this.restartReading(); },
    comment(value: any) {
      if (!value) { readingStops.get(this)?.(); return; }
      const author = value.displayAuthorLabel || value.authorLabel || '同学';
      const date = new Date(value.createdAt);
      this.setData({ author, initial: Array.from(author)[0] || '同',
        title: value.authorTitleLabel || (typeof value.authorExperience === 'number' ? formatExperienceTitle(value.authorExperience) : ''),
        time: value.timeLabel || `${date.getMonth() + 1}月${date.getDate()}日`,
        rating: value.ratingSnapshot ? Number(value.ratingSnapshot).toFixed(1) : '',
        longContent: Array.from(value.content || '').length > 90 || (value.content || '').split('\n').length > 4,
        expanded: false });
      this.restartReading();
    },
  },
  methods: {
    restartReading() {
      readingStops.get(this)?.();
      const comment=this.data.comment;
      if (!this.data.active || !ready.has(this) || hidden.has(this) || !comment || comment.status!=='approved' || typeof comment.likeCount!=='number' || comment.isMine || comment.isOwn || !isReadingContextAllowed(this.data.compact)) return;
      const exposure=readingExposure(()=>queueCommentRead(comment.id));
      let alive=true, observer:any;
      readingStops.set(this,()=>{alive=false;exposure.dispose();observer?.disconnect();});
      wx.nextTick(()=>{
        if (!alive) return;
        try {
          observer=this.createIntersectionObserver({thresholds:[0,0.5,1]});
          observer.relativeToViewport({bottom:-60}).observe('.evaluation__read-body',(entry:{intersectionRatio:number})=>{
            if (alive) exposure.update(entry.intersectionRatio, !hidden.has(this) && isReadingContextAllowed(this.data.compact));
          });
        } catch { exposure.dispose(); }
      });
    },
    stop() {},
    toggleText() { this.setData({ expanded: !this.data.expanded }); },
    onDish() { this.triggerEvent('dish'); },
    onReport() { this.triggerEvent('report'); },
    onRemove() { this.triggerEvent('remove'); },
    onPreview(event: MiniProgramTapEvent) {
      const comment = this.data.comment as any;
      const index = Number(event.currentTarget.dataset.index || 0);
      const urls = (comment.images || []).map((url: string, i: number) => comment.imageDisplayUrls?.[i] || url);
      if (urls[index]) wx.previewImage({ current: urls[index], urls });
    },
  },
});
