// e2e-market-page: the page of the marketplace plugin of e2e/market.spec.ts.
// It runs in the sandbox frame: it shows what the frame's code can reach
// (cookies, the API with the session) and calls the plugin's action
// through window.smarthome.
class E2EMarketPage extends HTMLElement {
  connectedCallback() {
    const cookie = document.createElement('p');
    cookie.id = 'probe-cookie';
    // In the opaque origin of the frame reading cookies throws (SecurityError).
    try {
      cookie.textContent = `cookie=${JSON.stringify(document.cookie)}`;
    } catch {
      cookie.textContent = 'cookie=blocked';
    }
    const api = document.createElement('p');
    api.id = 'probe-api';
    api.textContent = 'api=pending';
    fetch('/api/v1/me', { credentials: 'include' }).then(
      (r) => (api.textContent = `api=status ${r.status}`),
      () => (api.textContent = 'api=failed')
    );
    const out = document.createElement('p');
    out.id = 'result';
    const button = document.createElement('button');
    button.textContent = 'Aktion ausführen';
    button.onclick = async () => {
      try {
        const res = await window.smarthome.pluginAction('e2e-markt', 'hello', { name: 'E2E' });
        out.textContent = res.greeting;
      } catch (e) {
        out.textContent = `Fehler: ${e && e.message ? e.message : e}`;
      }
    };
    const h = document.createElement('h2');
    h.textContent = 'Marktseite';
    this.append(h, cookie, api, button, out);
  }
}
customElements.define('e2e-market-page', E2EMarketPage);
