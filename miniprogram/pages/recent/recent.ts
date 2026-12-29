import { favoriteService } from "../../services/favorite-service";
import { RecentDish, recentViewService } from "../../services/recent-view-service";

interface RecentDishCard extends RecentDish {
  id: string;
  favorite: boolean;
}

function toDishCard(dish: RecentDish): RecentDishCard {
  return {
    ...dish,
    id: dish.dishId,
    favorite: favoriteService.isFavorite(dish.dishId),
  };
}

Page({
  data: {
    recentDishes: [] as RecentDishCard[],
  },

  onShow() {
    this.loadRecentDishes();
  },

  onPullDownRefresh() {
    try {
      this.loadRecentDishes();
    } finally {
      wx.stopPullDownRefresh();
    }
  },

  loadRecentDishes() {
    this.setData({ recentDishes: recentViewService.getRecentDishes().map(toDishCard) });
  },

  onOpenDish(event: { detail: { id?: string } }) {
    const dishId = event.detail.id;
    if (!dishId) {
      return;
    }
    wx.navigateTo({ url: `/pages/dish-detail/dish-detail?dishId=${encodeURIComponent(dishId)}` });
  },

  onToggleFavorite(event: { detail: { id?: string; favorite?: boolean } }) {
    const dishId = event.detail.id;
    if (!dishId) {
      return;
    }
    const dish = this.data.recentDishes.find((item) => item.id === dishId);
    if (!dish) {
      return;
    }
    const success = event.detail.favorite
      ? favoriteService.addFavorite(dish)
      : favoriteService.removeFavorite(dishId);
    if (!success) {
      wx.showToast({ title: "保存收藏失败，请重试", icon: "none" });
      return;
    }
    this.loadRecentDishes();
  },

  onClearRecentDishes() {
    wx.showModal({
      title: "清空最近浏览？",
      content: "清空后无法恢复，但不会影响你的收藏。",
      confirmText: "清空",
      confirmColor: "#176345",
      success: (result) => {
        if (!result.confirm) {
          return;
        }
        if (!recentViewService.clearRecentDishes()) {
          wx.showToast({ title: "清空失败，请重试", icon: "none" });
          return;
        }
        this.loadRecentDishes();
      },
    });
  },
});
