
import { logDevtoolsApiBaseUrl } from "./config/food-data";

interface AppGlobalData {
  currentCanteenId: string;
  mainTabIndex: number;
  reputationSection: 'ranking' | 'reviews';
}

App({
  onLaunch() {
    logDevtoolsApiBaseUrl();
  },

  globalData: {
    currentCanteenId: "",
    mainTabIndex: 0,
    reputationSection: 'ranking',
  } as AppGlobalData,
});
