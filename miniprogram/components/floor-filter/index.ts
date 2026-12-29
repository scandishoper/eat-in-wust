import { Floor } from "../../data/models";
import { getFloorsByCanteen } from "../../services/food-data-service";

Component({
  properties: {
    canteenId: { type: String, value: "" },
    selectedId: { type: String, value: "" },
    compact: { type: Boolean, value: false },
  },
  data: {
    status: "idle",
    floors: [] as Floor[],
    options: [{ id: "", name: "全部楼层" }],
    selectedIndex: 0,
    selectedName: "全部楼层",
  },
  observers: {
    canteenId() { this.loadFloors(); },
    selectedId() { this.syncSelection(); },
  },
  lifetimes: {
    attached() { if (this.data.status === "idle") this.loadFloors(); },
    detached() { this._requestId = (this._requestId || 0) + 1; },
  },
  methods: {
    async loadFloors() {
      const canteenId = this.data.canteenId;
      const requestId = this._requestId = (this._requestId || 0) + 1;
      this.setData({ floors: [], options: [{ id: "", name: "全部楼层" }], status: canteenId ? "loading" : "idle" });
      if (!canteenId) return;
      try {
        const records = await getFloorsByCanteen(canteenId);
        if (requestId !== this._requestId || canteenId !== this.data.canteenId) return;
        const floors = records.filter((floor) => floor.canteenId === canteenId).sort((a, b) => a.level - b.level);
        this.setData({ floors, options: [{ id: "", name: "全部楼层" }, ...floors.map((floor) => ({ id: floor.id, name: floor.name }))], status: "normal" });
        this.syncSelection();
        if (this.data.selectedId && (floors.length <= 1 || !floors.some((floor) => floor.id === this.data.selectedId))) {
          this.emitSelection("");
        } else if (this.data.selectedId) {
          this.emitSelection(this.data.selectedId);
        }
      } catch (_error) {
        if (requestId === this._requestId) this.setData({ status: "error" });
      }
    },
    syncSelection() {
      const selectedIndex = Math.max(0, this.data.options.findIndex((item) => item.id === this.data.selectedId));
      this.setData({ selectedIndex, selectedName: this.data.options[selectedIndex]?.name || "全部楼层" });
    },
    emitSelection(id: string) {
      const option = this.data.options.find((item) => item.id === id);
      if (option) this.triggerEvent("change", { id, name: id ? option.name : "", canteenId: this.data.canteenId });
    },
    onTapFloor(event: MiniProgramTapEvent) { this.emitSelection(event.currentTarget.dataset.floorId || ""); },
    onPickFloor(event: { detail: { value: string } }) {
      const option = this.data.options[Number(event.detail.value)];
      if (option) this.emitSelection(option.id);
    },
  },
});
