Component({
  properties: { value: { type: Number, value: 0 }, disabled: { type: Boolean, value: false } },
  data: { stars: [1, 2, 3, 4, 5] },
  methods: {
    onSelect(event: MiniProgramTapEvent) {
      if (this.data.disabled) return;
      const value = Number(event.currentTarget.dataset.value);
      if (Number.isInteger(value * 2) && value >= 1 && value <= 5) this.triggerEvent("change", { value });
    },
  },
});
