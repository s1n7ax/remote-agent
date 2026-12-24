// Tiny hash router over the routes in routes.ts.

import { href, parse, type Route } from './routes';

export { defaultTab, href, parse, type Route } from './routes';

class Router {
  route = $state<Route>(parse(typeof location === 'undefined' ? '' : location.hash));

  constructor() {
    if (typeof window !== 'undefined') {
      window.addEventListener('hashchange', () => {
        this.route = parse(location.hash);
      });
    }
  }

  go(r: Route, replace = false): void {
    const h = href(r);
    if (replace) {
      // A redirect is worked out from the current route. When the address
      // has already moved on (a hash change whose event has not run yet),
      // that navigation is newer: replacing it would land on the wrong page.
      if (href(parse(location.hash)) !== href(this.route)) return;
      // The entry keeps its state: the Manager's sheet may be open on it.
      history.replaceState(history.state, '', h);
      this.route = parse(h);
    } else location.hash = h;
  }
}

export const router = new Router();
