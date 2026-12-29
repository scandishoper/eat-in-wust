import { apiDownloadMealPhoto } from '../../services/api-client';
import { holdPrivateFile, observePrivateMealReset } from '../../services/private-meal-session';
Component({
  properties: { src: {type:String,value:'',observer:'loadImage'}, mode: {type:String,value:'aspectFill'} },
  data: { localPath:'', failed:false },
  lifetimes: {
    attached() { this._attached=true; this._off = observePrivateMealReset(() => { this._version = (this._version || 0)+1; this.setData({localPath:'',failed:true}); }); this.loadImage(); },
    detached() { this._attached=false; this._version = (this._version || 0)+1; this._off?.(); this._release?.(); },
  },
  methods: {
    async loadImage() {
      if (!this._attached) return;
      const version = (this._version || 0)+1; this._version = version;
      this._release?.(); this._release=null; this.setData({localPath:'',failed:false});
      if (!this.properties.src) return;
      try { const path = await apiDownloadMealPhoto(this.properties.src); if (this._version !== version) return; this._release=holdPrivateFile(path); this.setData({localPath:path}); }
      catch { if (this._version === version) this.setData({failed:true}); }
    },
  },
});
