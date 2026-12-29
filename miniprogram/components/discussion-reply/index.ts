Component({
  properties: { item: {type:Object,value:null} },
  methods: { onReply(){this.triggerEvent('reply');}, onRemove(){this.triggerEvent('remove');}, onReport(){this.triggerEvent('report');} },
});
