// x-e2e-schalter: switches its bound light through the WidgetHost; it runs
// in the sandbox frame. VERSION is replaced by the test.
customElements.define('x-e2e-schalter', class extends HTMLElement {
  set host(h) {
    this._host = h;
    this.render();
  }
  get host() {
    return this._host;
  }
  set bound(b) {
    this._bound = b;
    this.render();
  }
  get bound() {
    return this._bound;
  }
  render() {
    const cap = this._bound && this._bound[0] && this._bound[0].cap;
    if (!this._host || !cap || this._button) return;
    const label = document.createElement('span');
    label.textContent = 'E2E-Version VERSION';
    this._button = document.createElement('button');
    const show = (s) => (this._button.textContent = s && s.reported && s.reported.on ? 'Licht ist an' : 'Licht ist aus');
    show(this._host.state(cap.id));
    this._host.subscribe([cap.id], (_, s) => show(s));
    this._button.onclick = () => {
      const s = this._host.state(cap.id);
      this._host.command(cap.id, s && s.reported && s.reported.on ? 'turn_off' : 'turn_on', {});
    };
    this.append(label, this._button);
  }
});
