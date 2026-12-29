/** Group exact score counts only for display; averages continue to use the original scores. */
export function groupRatingBreakdown(items: { rating: number; count: number }[], total: number) {
  return [5, 4, 3, 2, 1].map((rating) => {
    const count = items.filter((item) => item.rating >= rating && item.rating < rating + 1).reduce((sum, item) => sum + item.count, 0);
    return { rating, label: rating === 5 ? "5 分" : `${rating}～${rating}.5 分`, count, percentage: total ? Math.round(count / total * 100) : 0 };
  });
}
