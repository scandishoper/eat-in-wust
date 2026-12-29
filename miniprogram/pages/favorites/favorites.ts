import { FavoriteDish, favoriteService } from "../../services/favorite-service";

interface FavoriteDishCard extends FavoriteDish {
  id: string;
  favorite: boolean;
}

function toDishCard(dish: FavoriteDish): FavoriteDishCard {
  return {
    ...dish,
    id: dish.dishId,
    favorite: true,
  };
}

Page({
  data: {
    favorites: [] as FavoriteDishCard[],
  },

  onShow() {
    this.loadFavorites();
  },

  onPullDownRefresh() {
    try {
      this.loadFavorites();
    } finally {
      wx.stopPullDownRefresh();
    }
  },

  loadFavorites() {
    this.setData({ favorites: favoriteService.getFavorites().map(toDishCard) });
  },

  onOpenDish(event: { detail: { id?: string } }) {
    const dishId = event.detail.id;
    if (!dishId) {
      return;
    }
    wx.navigateTo({ url: `/pages/dish-detail/dish-detail?dishId=${encodeURIComponent(dishId)}` });
  },

  onRemoveFavorite(event: { detail: { id?: string } }) {
    const dishId = event.detail.id;
    if (!dishId || !favoriteService.removeFavorite(dishId)) {
      wx.showToast({ title: "取消收藏失败，请重试", icon: "none" });
      return;
    }
    this.loadFavorites();
  },
});
