import { Dish } from "../../data/models";

declare const Component: (options: Record<string, unknown>) => void;

export interface TodayRecommendationDish extends Pick<Dish, "id" | "name" | "price" | "unit"> {
  image?: string;
  priceText?: string;
  stallName?: string;
  floorName?: string;
  stallAddress?: string;
  locationText?: string;
  rating?: number | null;
  ratingCount?: number | null;
  reviewCount?: number | null;
  badge?: string;
}

interface TouchPoint {
  identifier?: number;
  clientX?: number;
  clientY?: number;
  pageX?: number;
  pageY?: number;
}

interface TouchEvent {
  touches?: TouchPoint[];
  changedTouches?: TouchPoint[];
  currentTarget?: { dataset?: { poolIndex?: string | number } };
}

interface RecommendationCard {
  poolIndex: number;
  virtualIndex: number;
  id: string;
  name: string;
  image: string;
  priceLabel: string;
  locationLabel: string;
  ratingLabel: string;
  reviewLabel: string;
  badgeLabel: string;
  hasImage: boolean;
  hasRating: boolean;
  isActive: boolean;
  canDrag: boolean;
  isPressed: boolean;
  cardStyle: string;
  shellStyle: string;
}

interface MotionFrame {
  x: number;
  y: number;
  scale: number;
  rotation: number;
  opacity: number;
  shadow: number;
}

interface PointSample {
  x: number;
  timestamp: number;
}

interface TodayRecommendationStackInstance {
  data: {
    dishes: unknown;
    cards: RecommendationCard[];
  };
  _isReady?: boolean;
  _currentVirtual?: number;
  _shift?: number;
  _stageWidth?: number;
  _pool?: Array<{ virtualIndex: number }>;
  _springToken?: number;
  _activeTouchId?: number | null;
  _activePoolIndex?: number;
  _gestureMode?: "idle" | "pending" | "horizontal" | "vertical";
  _isPressed?: boolean;
  _startX?: number;
  _startY?: number;
  _lastX?: number;
  _startTime?: number;
  _touchStartVirtual?: number;
  _samples?: PointSample[];
  _suppressTap?: boolean;
  _tapTimer?: ReturnType<typeof setTimeout>;
  setData(data: Partial<TodayRecommendationStackInstance["data"]>, callback?: () => void): void;
  triggerEvent(name: string, detail: Record<string, unknown>): void;
  measure(): void;
  finishTouch(event: TouchEvent, cancelled: boolean): void;
  createSelectorQuery(): {
    select(selector: string): {
      boundingClientRect(callback: (rect: { width?: number } | null) => void): void;
    };
    exec(): void;
  };
}

const STAGE_FALLBACK_WIDTH = 375;
const POOL_RADIUS = 3;
const DIRECTION_LOCK_DISTANCE = 8;
const FLICK_THRESHOLD = 0.5;

function mod(value: number, length: number): number {
  return ((value % length) + length) % length;
}

function clamp(value: number, min: number, max: number): number {
  return Math.max(min, Math.min(max, value));
}

function mix(from: number, to: number, progress: number): number {
  return from + (to - from) * progress;
}

function smoothstep(progress: number): number {
  return progress * progress * (3 - 2 * progress);
}

function normalizeDishes(value: unknown): TodayRecommendationDish[] {
  if (!Array.isArray(value)) {
    return [];
  }

  return value.filter((dish): dish is TodayRecommendationDish => Boolean(
    dish
      && typeof dish.id === "string"
      && typeof dish.name === "string"
      && typeof dish.price === "number",
  ));
}

function getTouch(event: TouchEvent, activeTouchId: number | null): TouchPoint | undefined {
  const touches = event.touches || [];
  const changedTouches = event.changedTouches || [];
  const allTouches = touches.concat(changedTouches);

  if (activeTouchId === null) {
    return allTouches[0];
  }

  return allTouches.find((touch) => touch.identifier === activeTouchId);
}

function getTouchX(touch: TouchPoint | undefined): number | undefined {
  if (!touch) {
    return undefined;
  }
  return typeof touch.clientX === "number" ? touch.clientX : touch.pageX;
}

function getTouchY(touch: TouchPoint | undefined): number | undefined {
  if (!touch) {
    return undefined;
  }
  return typeof touch.clientY === "number" ? touch.clientY : touch.pageY;
}

function getPriceLabel(dish: TodayRecommendationDish): string {
  if (dish.priceText && dish.priceText.trim()) {
    return dish.priceText.trim();
  }
  return `¥${dish.price}${dish.unit ? `/${dish.unit}` : ""}`;
}

function getLocationLabel(dish: TodayRecommendationDish): string {
  if (dish.locationText?.trim()) {
    return dish.locationText.trim();
  }
  const stallName = dish.stallName || "窗口待补充";
  if (dish.stallAddress?.trim()) {
    return `${dish.stallAddress.trim()} · ${stallName}`;
  }
  const floorName = dish.floorName || "楼层待补充";
  return `${stallName} · ${floorName}`;
}

function getRating(dish: TodayRecommendationDish): number | null {
  return typeof dish.rating === "number" && dish.rating > 0 ? dish.rating : null;
}

function getRatingCount(dish: TodayRecommendationDish): number {
  if (typeof dish.ratingCount === "number" && dish.ratingCount > 0) return dish.ratingCount;
  return typeof dish.reviewCount === "number" && dish.reviewCount > 0 ? dish.reviewCount : 0;
}

function getFrame(slot: number, width: number): MotionFrame {
  const sideX = width * 0.38;
  const outerX = width * 0.82;

  if (slot <= -2) {
    return { x: -outerX, y: 40, scale: 0.73, rotation: -7, opacity: 0.1, shadow: 0.25 };
  }
  if (slot === -1) {
    return { x: -sideX, y: 30, scale: 0.8, rotation: -4, opacity: 0.95, shadow: 0.52 };
  }
  if (slot === 0) {
    return { x: 0, y: 0, scale: 1, rotation: 0, opacity: 1, shadow: 1 };
  }
  if (slot === 1) {
    return { x: sideX, y: 30, scale: 0.8, rotation: 4, opacity: 0.95, shadow: 0.52 };
  }
  return { x: outerX, y: 40, scale: 0.73, rotation: 7, opacity: 0.1, shadow: 0.25 };
}

function getVisualFrame(position: number, width: number): MotionFrame {
  if (position <= -2) {
    return getFrame(-2, width);
  }
  if (position >= 2) {
    return getFrame(2, width);
  }

  const startSlot = Math.floor(position);
  const endSlot = Math.ceil(position);
  if (startSlot === endSlot) {
    return getFrame(startSlot, width);
  }

  const start = getFrame(startSlot, width);
  const end = getFrame(endSlot, width);
  const rawProgress = position - startSlot;
  const easedProgress = smoothstep(rawProgress);

  return {
    x: mix(start.x, end.x, rawProgress),
    y: mix(start.y, end.y, easedProgress),
    scale: mix(start.scale, end.scale, easedProgress),
    rotation: mix(start.rotation, end.rotation, easedProgress),
    opacity: mix(start.opacity, end.opacity, rawProgress),
    shadow: mix(start.shadow, end.shadow, easedProgress),
  };
}

function cancelMotion(instance: TodayRecommendationStackInstance) {
  instance._springToken = (instance._springToken || 0) + 1;
}

function recyclePool(instance: TodayRecommendationStackInstance) {
  const pool = instance._pool || [];
  const currentVirtual = instance._currentVirtual || 0;
  const poolSize = pool.length;
  const minimum = currentVirtual - POOL_RADIUS;
  const maximum = currentVirtual + POOL_RADIUS;

  if (!poolSize) {
    return;
  }

  pool.forEach((node) => {
    let virtualIndex = node.virtualIndex;
    while (virtualIndex < minimum) {
      virtualIndex += poolSize;
    }
    while (virtualIndex > maximum) {
      virtualIndex -= poolSize;
    }
    node.virtualIndex = virtualIndex;
  });
}

function render(instance: TodayRecommendationStackInstance) {
  const dishes = normalizeDishes(instance.data.dishes);
  const pool = instance._pool || [];
  const currentVirtual = instance._currentVirtual || 0;
  const shift = instance._shift || 0;
  const stageWidth = instance._stageWidth || STAGE_FALLBACK_WIDTH;
  const activeTouchId = typeof instance._activeTouchId === "number" ? instance._activeTouchId : null;

  if (!dishes.length) {
    instance.setData({ cards: [] });
    return;
  }

  const cards = pool.map((node, poolIndex) => {
    const position = (node.virtualIndex - currentVirtual) + shift;
    const frame = getVisualFrame(position, stageWidth);
    const distance = Math.abs(position);
    const dish = dishes[mod(node.virtualIndex, dishes.length)];
    const rating = getRating(dish);
    const ratingCount = getRatingCount(dish);

    const lift = 1 + Math.max(0, 0.5 - distance) * 0.018;
    const finalScale = frame.scale * lift;
    const shadowAlpha = 0.035 + 0.075 * frame.shadow;
    const shadowY = 7 + 5 * frame.shadow;
    const shadowBlur = 18 + 12 * frame.shadow;

    return {
      poolIndex,
      virtualIndex: node.virtualIndex,
      id: dish.id,
      name: dish.name,
      image: dish.image || "",
      priceLabel: getPriceLabel(dish),
      locationLabel: getLocationLabel(dish),
      ratingLabel: rating ? rating.toFixed(1) : "暂无评分",
      reviewLabel: ratingCount ? `${ratingCount} 人评分` : "暂无评分",
      badgeLabel: (dish.badge && dish.badge.trim()) || `推荐 ${mod(node.virtualIndex, dishes.length) + 1}`,
      hasImage: Boolean(dish.image),
      hasRating: Boolean(rating),
      isActive: distance < 0.58,
      canDrag: false,
      isPressed: Boolean(instance._isPressed && poolIndex === instance._activePoolIndex),
      cardStyle: `transform: translate3d(${frame.x.toFixed(2)}px, ${frame.y.toFixed(2)}px, 0) rotate(${frame.rotation.toFixed(3)}deg) scale(${finalScale.toFixed(4)}); opacity: ${frame.opacity.toFixed(4)}; z-index: ${1000 - Math.round(distance * 100)};`,
      shellStyle: `box-shadow: 0 ${shadowY.toFixed(1)}px ${shadowBlur.toFixed(1)}px rgba(23, 99, 69, ${shadowAlpha.toFixed(3)});`,
    } as RecommendationCard;
  });

  if (activeTouchId === null) {
    cards.forEach((card) => {
      // 中央与两侧可见卡共享同一条连续拖拽轨道；更深层卡不接收手势。
      card.canDrag = Math.abs((card.virtualIndex - currentVirtual) + shift) <= 1.05;
    });
  }

  instance.setData({ cards });
}

function reset(instance: TodayRecommendationStackInstance, shouldRender: boolean) {
  cancelMotion(instance);
  instance._currentVirtual = 0;
  instance._shift = 0;
  instance._activeTouchId = null;
  instance._activePoolIndex = -1;
  instance._gestureMode = "idle";
  instance._isPressed = false;
  instance._samples = [];
  instance._pool = [];

  for (let index = -POOL_RADIUS; index <= POOL_RADIUS; index += 1) {
    instance._pool.push({ virtualIndex: index });
  }

  if (shouldRender) {
    render(instance);
  }
}

function getVelocity(instance: TodayRecommendationStackInstance): number {
  const samples = instance._samples || [];
  if (samples.length < 2) {
    return 0;
  }

  const newest = samples[samples.length - 1];
  let oldest = samples[0];
  for (let index = samples.length - 2; index >= 0; index -= 1) {
    oldest = samples[index];
    if (newest.timestamp - samples[index].timestamp >= 60) {
      break;
    }
  }

  const duration = newest.timestamp - oldest.timestamp;
  return duration > 0 ? (newest.x - oldest.x) / duration : 0;
}

function normalizeForTakeover(instance: TodayRecommendationStackInstance) {
  while ((instance._shift || 0) <= -0.5) {
    instance._currentVirtual = (instance._currentVirtual || 0) + 1;
    instance._shift = (instance._shift || 0) + 1;
    recyclePool(instance);
  }
  while ((instance._shift || 0) >= 0.5) {
    instance._currentVirtual = (instance._currentVirtual || 0) - 1;
    instance._shift = (instance._shift || 0) - 1;
    recyclePool(instance);
  }
}

function emitChange(instance: TodayRecommendationStackInstance) {
  const dishes = normalizeDishes(instance.data.dishes);
  if (!dishes.length) {
    return;
  }
  const index = mod(instance._currentVirtual || 0, dishes.length);
  instance.triggerEvent("change", { index, dish: dishes[index] });
}

function commit(instance: TodayRecommendationStackInstance, target: number) {
  instance._shift = target;
  if (target <= -0.999) {
    instance._currentVirtual = (instance._currentVirtual || 0) + 1;
    instance._shift = (instance._shift || 0) + 1;
    recyclePool(instance);
  } else if (target >= 0.999) {
    instance._currentVirtual = (instance._currentVirtual || 0) - 1;
    instance._shift = (instance._shift || 0) - 1;
    recyclePool(instance);
  } else {
    instance._shift = 0;
  }
  render(instance);
  emitChange(instance);
}

function springTo(instance: TodayRecommendationStackInstance, target: number, initialVelocity = 0) {
  cancelMotion(instance);
  const token = instance._springToken || 0;
  let position = instance._shift || 0;
  let velocity = initialVelocity;
  let lastTime = Date.now();
  const startTime = lastTime;
  const stiffness = 92;
  const damping = 17.2;

  const step = () => {
    if (token !== instance._springToken) {
      return;
    }

    const now = Date.now();
    const deltaTime = Math.min((now - lastTime) / 1000, 0.032);
    lastTime = now;
    const acceleration = -stiffness * (position - target) - damping * velocity;
    velocity += acceleration * deltaTime;
    position += velocity * deltaTime;
    instance._shift = position;
    render(instance);

    const isSettled = Math.abs(position - target) < 0.0025 && Math.abs(velocity) < 0.018;
    if (isSettled || now - startTime > 720) {
      commit(instance, target);
      return;
    }
    setTimeout(step, 16);
  };

  setTimeout(step, 16);
}

function suppressTap(instance: TodayRecommendationStackInstance) {
  instance._suppressTap = true;
  if (instance._tapTimer) {
    clearTimeout(instance._tapTimer);
  }
  instance._tapTimer = setTimeout(() => {
    instance._suppressTap = false;
  }, 120);
}

Component({
  properties: {
    dishes: { type: Array, value: [] },
  },

  data: {
    cards: [] as RecommendationCard[],
  },

  lifetimes: {
    attached(this: TodayRecommendationStackInstance) {
      this._isReady = false;
      this._stageWidth = STAGE_FALLBACK_WIDTH;
      reset(this, false);
    },
    ready(this: TodayRecommendationStackInstance) {
      this._isReady = true;
      this.measure();
    },
    detached(this: TodayRecommendationStackInstance) {
      cancelMotion(this);
      if (this._tapTimer) {
        clearTimeout(this._tapTimer);
      }
    },
  },

  pageLifetimes: {
    show(this: TodayRecommendationStackInstance) {
      if (this._isReady) {
        this.measure();
      }
    },
    resize(this: TodayRecommendationStackInstance) {
      if (this._isReady) {
        this.measure();
      }
    },
  },

  observers: {
    dishes(this: TodayRecommendationStackInstance) {
      reset(this, this._isReady === true);
    },
  },

  methods: {
    measure(this: TodayRecommendationStackInstance) {
      const query = this.createSelectorQuery();
      query.select("#todayRecommendationStage").boundingClientRect((rect) => {
        if (rect && rect.width) {
          this._stageWidth = rect.width;
        }
        render(this);
      });
      query.exec();
    },

    onTouchStart(this: TodayRecommendationStackInstance, event: TouchEvent) {
      if (this._activeTouchId !== null && this._activeTouchId !== undefined) {
        return;
      }
      const dataset = (event.currentTarget && event.currentTarget.dataset) || {};
      const poolIndex = Number(dataset.poolIndex);
      const card = this.data.cards[poolIndex];
      if (!card || !card.canDrag) {
        return;
      }
      const touch = getTouch(event, null);
      const startX = getTouchX(touch);
      const startY = getTouchY(touch);
      if (!touch || startX === undefined || startY === undefined) {
        return;
      }

      cancelMotion(this);
      normalizeForTakeover(this);
      this._activeTouchId = typeof touch.identifier === "number" ? touch.identifier : 0;
      this._activePoolIndex = poolIndex;
      this._gestureMode = "pending";
      this._isPressed = true;
      this._startX = startX;
      this._startY = startY;
      this._lastX = startX;
      this._startTime = Date.now();
      this._touchStartVirtual = this._currentVirtual || 0;
      this._samples = [{ x: startX, timestamp: this._startTime }];
      render(this);
    },

    onTouchMove(this: TodayRecommendationStackInstance, event: TouchEvent) {
      if (this._activeTouchId === null || this._activeTouchId === undefined) {
        return;
      }
      const touch = getTouch(event, this._activeTouchId);
      const currentX = getTouchX(touch);
      const currentY = getTouchY(touch);
      if (currentX === undefined || currentY === undefined || this._startX === undefined || this._startY === undefined) {
        return;
      }

      const deltaX = currentX - this._startX;
      const deltaY = currentY - this._startY;
      if (this._gestureMode === "pending" && Math.sqrt(deltaX * deltaX + deltaY * deltaY) >= DIRECTION_LOCK_DISTANCE) {
        if (Math.abs(deltaX) > Math.abs(deltaY) * 1.2) {
          this._gestureMode = "horizontal";
        } else if (Math.abs(deltaY) > Math.abs(deltaX) * 1.05) {
          this._gestureMode = "vertical";
          this._isPressed = false;
          render(this);
        }
      }
      if (this._gestureMode !== "horizontal") {
        return;
      }

      const sideOffset = (this._stageWidth || STAGE_FALLBACK_WIDTH) * 0.38;
      const stepDistance = currentX - (this._lastX === undefined ? currentX : this._lastX);
      this._lastX = currentX;
      this._shift = (this._shift || 0) + stepDistance / sideOffset;

      while ((this._shift || 0) <= -1) {
        this._currentVirtual = (this._currentVirtual || 0) + 1;
        this._shift = (this._shift || 0) + 1;
        recyclePool(this);
      }
      while ((this._shift || 0) >= 1) {
        this._currentVirtual = (this._currentVirtual || 0) - 1;
        this._shift = (this._shift || 0) - 1;
        recyclePool(this);
      }

      const now = Date.now();
      const samples = this._samples || [];
      samples.push({ x: currentX, timestamp: now });
      while (samples.length > 2 && now - samples[0].timestamp > 120) {
        samples.shift();
      }
      this._samples = samples;
      render(this);
    },

    finishTouch(this: TodayRecommendationStackInstance, event: TouchEvent, cancelled: boolean) {
      if (this._activeTouchId === null || this._activeTouchId === undefined) {
        return;
      }
      const touch = getTouch(event, this._activeTouchId);
      const releaseX = getTouchX(touch);
      const startX = this._startX || 0;
      const finalX = releaseX === undefined ? (this._lastX || startX) : releaseX;
      const duration = Math.max(1, Date.now() - (this._startTime || Date.now()));
      const directVelocity = (finalX - startX) / duration;
      const sampleVelocity = getVelocity(this);
      const velocity = Math.abs(sampleVelocity) > Math.abs(directVelocity) ? sampleVelocity : directVelocity;
      const sideOffset = (this._stageWidth || STAGE_FALLBACK_WIDTH) * 0.38;
      const velocitySlots = velocity * 1000 / sideOffset;
      const wasHorizontal = this._gestureMode === "horizontal";
      const didChangeCard = (this._currentVirtual || 0) !== (this._touchStartVirtual || 0);
      let target = 0;

      if (!cancelled && wasHorizontal) {
        let projectedShift = this._shift || 0;
        if (Math.abs(velocity) >= FLICK_THRESHOLD) {
          projectedShift += velocitySlots * 0.11;
        }
        target = clamp(Math.round(projectedShift), -1, 1);
      }

      this._activeTouchId = null;
      this._activePoolIndex = -1;
      this._gestureMode = "idle";
      this._isPressed = false;
      this._samples = [];
      if (wasHorizontal) {
        // 只有真正切换到另一张卡时才抑制后续 tap；轻微横向偏移仍应视为点击。
        if (didChangeCard || target !== 0) {
          suppressTap(this);
        }
      }
      render(this);
      springTo(this, target, wasHorizontal && !cancelled ? velocitySlots * 0.58 : 0);
    },

    onTouchEnd(this: TodayRecommendationStackInstance, event: TouchEvent) {
      this.finishTouch(event, false);
    },

    onTouchCancel(this: TodayRecommendationStackInstance, event: TouchEvent) {
      this.finishTouch(event, true);
    },

    onTapCard(this: TodayRecommendationStackInstance, event: { currentTarget: { dataset: { poolIndex: string | number } } }) {
      const poolIndex = Number(event.currentTarget.dataset.poolIndex);
      const card = this.data.cards[poolIndex];
      if (!card || !card.isActive || this._suppressTap) {
        return;
      }
      this.triggerEvent("dishselect", { dishId: card.id });
    },
  },
});
