import type { CommentActionRequest } from "../comment-action-sheet/index";

Component({
  properties: {
    content: { type: String, value: "" },
    canReport: { type: Boolean, value: false },
    canDelete: { type: Boolean, value: false },
  },
  methods: {
    onOpen() {
      const pages = getCurrentPages();
      const page = pages[pages.length - 1] as { selectComponent: (selector: string) => unknown } | undefined;
      const sheet = page && page.selectComponent("#comment-action-sheet") as { open: (request: CommentActionRequest) => void } | undefined;
      if (!sheet) return;
      sheet.open({
        content: this.data.content,
        canReport: this.data.canReport,
        canDelete: this.data.canDelete,
        report: () => this.triggerEvent("report"),
        remove: () => this.triggerEvent("remove"),
      });
    },
  },
});
