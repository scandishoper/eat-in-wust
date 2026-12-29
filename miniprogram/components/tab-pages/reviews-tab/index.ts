import { reviewsTabBehavior } from "../../../pages/reviews/reviews";

Component({
  properties: { active: {type: Boolean, value: false} },
  observers: { active(value: boolean) { if (value) this.onTabActivated(); } },
  behaviors: [reviewsTabBehavior],
});
