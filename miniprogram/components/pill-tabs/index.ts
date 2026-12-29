declare const Component: (options: Record<string, unknown>) => void;

export interface PillTab {
  id: string;
  label: string;
}

interface PillTabItem extends PillTab {
  anchorId: string;
  isSelected: boolean;
}

interface PillTabsViewData {
  items: PillTabItem[];
  indicatorStyle: string;
  scrollIntoView: string;
}

interface PillTabsInstance {
  data: PillTabsViewData & {
    tabs: unknown;
    selectedId: string;
  };
  setData(data: PillTabsViewData): void;
  triggerEvent(name: string, detail: Record<string, unknown>): void;
}

const TAB_WIDTH = 112;
const INNER_PADDING = 16;
const INDICATOR_WIDTH = 44;

const DEFAULT_TABS: PillTab[] = [
  { id: "all", label: "全部" },
  { id: "rice", label: "米饭" },
  { id: "noodles", label: "面食" },
  { id: "rice-noodles", label: "粉面" },
  { id: "snacks", label: "小吃" },
  { id: "drinks", label: "饮品" },
];

function normalizeTabs(tabs: unknown): PillTab[] {
  const source = Array.isArray(tabs) && tabs.length ? tabs : DEFAULT_TABS;

  return source
    .filter((tab): tab is PillTab => Boolean(tab && typeof tab.id === "string" && typeof tab.label === "string"))
    .map((tab) => ({
      id: tab.id,
      label: tab.label,
    }));
}

function createViewData(tabs: unknown, preferredId: string): PillTabsViewData {
  const normalizedTabs = normalizeTabs(tabs);
  const selectedIndex = Math.max(
    normalizedTabs.findIndex((tab) => tab.id === preferredId),
    0,
  );
  const selectedId = normalizedTabs[selectedIndex]?.id || "";
  const indicatorLeft = INNER_PADDING + selectedIndex * TAB_WIDTH + (TAB_WIDTH - INDICATOR_WIDTH) / 2;

  return {
    items: normalizedTabs.map((tab, index) => ({
      ...tab,
      anchorId: `pill-tabs-item-${index}`,
      isSelected: tab.id === selectedId,
    })),
    indicatorStyle: `left: ${indicatorLeft}rpx;`,
    scrollIntoView: `pill-tabs-item-${selectedIndex}`,
  };
}

Component({
  properties: {
    tabs: {
      type: Array,
      value: DEFAULT_TABS,
    },
    selectedId: {
      type: String,
      value: "all",
    },
  },

  data: createViewData(DEFAULT_TABS, "all"),

  observers: {
    "tabs, selectedId"(this: PillTabsInstance, tabs: unknown, selectedId: string) {
      this.setData(createViewData(tabs, selectedId));
    },
  },

  methods: {
    // 横向滚动区域优先处理手势，阻止外层主 Tab swiper 跟随滑动。
    onLockTabSwipeMove() {},

    onTapTab(this: PillTabsInstance, event: { currentTarget: { dataset: { tabId: string } } }) {
      const selectedId = event.currentTarget.dataset.tabId;
      const tabs = normalizeTabs(this.data.tabs);
      const selectedTab = tabs.find((tab) => tab.id === selectedId);

      if (!selectedTab) {
        return;
      }

      this.setData(createViewData(tabs, selectedId));
      this.triggerEvent("change", {
        id: selectedTab.id,
        label: selectedTab.label,
      });
    },
  },
});
