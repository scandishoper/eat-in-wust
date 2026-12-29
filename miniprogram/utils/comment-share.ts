const uuid = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
export function commentShare(event?: { from?: string; target?: { dataset?: { shareCommentId?: string } } }, fallbackId?: string) {
  const id = event?.from === 'button' ? event.target?.dataset?.shareCommentId : fallbackId;
  if (!id || !uuid.test(id)) return undefined;
  return { title: '来看看这条菜品评价｜吃在武科', path: `/pages/comment-thread/comment-thread?id=${encodeURIComponent(id)}`,
    // Never use an automatic screenshot: it could include a private draft or pending reply.
    imageUrl: '/images/demo-meal.png' };
}
