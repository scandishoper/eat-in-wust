/**
 * 微信开发者工具会为小程序运行时提供这些全局对象。
 * 保留最小声明，避免 Phase 1 为了类型检查引入额外依赖。
 */
declare const App: any;
declare const Page: any;
declare const Behavior: any;
declare const Component: any;
declare const wx: any;
declare function getApp<T = any>(): T;
declare function getCurrentPages(): Array<{
  route?: string;
  options?: Record<string, string | undefined>;
}>;

interface MiniProgramTapEvent {
  currentTarget: {
    dataset: Record<string, string>;
  };
}

interface MiniProgramInputEvent {
  detail: {
    value: string;
  };
}
