import { copyText } from "../../services/clipboard";

export interface CommentActionRequest {
  content: string;
  canReport: boolean;
  canDelete: boolean;
  report: () => void;
  remove: () => void;
}
// Callbacks stay out of setData; each page owns exactly one sheet.
const requests = new WeakMap<object, CommentActionRequest>();

Component({
  data: { visible: false, hasContent: false, canReport: false, canDelete: false },
  pageLifetimes: { hide() { this.close(); } },
  lifetimes: { detached() { requests.delete(this); } },
  methods: {
    open(request: CommentActionRequest) {
      requests.set(this, request);
      this.setData({ visible: true, hasContent: !!request.content.trim(), canReport: request.canReport, canDelete: request.canDelete });
    },
    close() {
      requests.delete(this);
      this.setData({ visible: false });
    },
    onCopy() {
      const request = requests.get(this);
      if (!request) return;
      this.close();
      copyText(request.content);
    },
    onReport() {
      const request = requests.get(this);
      if (!request?.canReport) return;
      this.close();
      request.report();
    },
    onRemove() {
      const request = requests.get(this);
      if (!request?.canDelete) return;
      this.close();
      request.remove();
    },
    onStopBubble() {},
  },
});
