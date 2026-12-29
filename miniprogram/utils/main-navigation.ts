export type ReputationSection = 'ranking' | 'reviews';

export function openMainTab(index: number, section?: ReputationSection): void {
  const app = getApp();
  app.globalData.mainTabIndex = index;
  if (section) app.globalData.reputationSection = section;
  const page = getCurrentPages().slice(-1)[0] as any;
  if (page?.route === 'pages/main-tabs/main-tabs' && page.setActiveTab) page.setActiveTab(index);
  else wx.switchTab({ url: '/pages/main-tabs/main-tabs' });
}

/** Old public ?tab=2 links meant reviews, never the new private journal. */
export function publicTabDestination(tab?: string, section?: string) {
  return {
    tab: tab === '1' || tab === '2' ? 1 : 0,
    section: tab === '2' || section === 'reviews' ? 'reviews' as const : 'ranking' as const,
  };
}
