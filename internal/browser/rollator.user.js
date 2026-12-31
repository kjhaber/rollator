// ==UserScript==
// @name         Rollator browser bridge
// @namespace    rollator
// @version      @@VERSION@@
// @description  Lets a rollator demo drive this tab. The stepper shows each action before it runs.
//@@MATCHES@@
// @connect      127.0.0.1
// @grant        GM_xmlhttpRequest
// @grant        unsafeWindow
// @run-at       document-idle
// @noframes
// ==/UserScript==

// The bridge runs only while a demo with `browser: true` runs. The rest of
// the time this script finds nothing listening and checks again every few
// seconds; it does nothing else.
(function () {
  'use strict';
  var BRIDGE = 'http://127.0.0.1:@@PORT@@';
  var TOKEN = '@@TOKEN@@';
  var VERSION = @@VERSION@@; // named elements (a target with a page check, a jsLocator) need 2

  // One id per tab, kept across page loads (per origin: sessionStorage).
  var tab = null;
  try { tab = sessionStorage.getItem('rollator-tab'); } catch (e) {}
  if (!tab) {
    tab = Math.random().toString(36).slice(2) + Date.now().toString(36);
    try { sessionStorage.setItem('rollator-tab', tab); } catch (e) {}
  }
  var load = Math.random().toString(36).slice(2);
  var leaving = false;
  var warned = false;
  window.addEventListener('pagehide', function () { leaving = true; });

  // Whether an action started a navigation: a click on a link or a submit
  // button, or a handler that sets location. The Navigation API says so
  // during the click itself; beforeunload is the fallback.
  var started = false;
  if (window.navigation && window.navigation.addEventListener) {
    window.navigation.addEventListener('navigate', function (e) {
      if (!e.hashChange && !e.downloadRequest) started = true;
    });
  }
  window.addEventListener('beforeunload', function () { started = true; });

  async function clicked(el) {
    started = false;
    el.click();
    await sleep(50); // let a navigation the click caused begin
    return started ? { ok: true, navigating: true } : { ok: true };
  }

  function info(extra) {
    var o = {
      tab: tab, load: load, version: VERSION, url: location.href, title: document.title,
      focused: document.hasFocus(), visible: document.visibilityState === 'visible'
    };
    for (var k in extra) o[k] = extra[k];
    return o;
  }

  function send(path, body, timeout) {
    return new Promise(function (resolve) {
      GM_xmlhttpRequest({
        method: 'POST', url: BRIDGE + path, data: JSON.stringify(body), timeout: timeout || 30000,
        headers: { 'Content-Type': 'application/json', 'X-Rollator-Token': TOKEN },
        onload: function (r) { resolve({ status: r.status, text: r.responseText }); },
        onerror: function () { resolve({ status: 0 }); },
        ontimeout: function () { resolve({ status: 0 }); }
      });
    });
  }

  function sleep(ms) { return new Promise(function (r) { setTimeout(r, ms); }); }


  // As typing would: through the value setter frameworks watch, then the
  // events they listen for.
  function setValue(el, text) {
    el.focus();
    var d = null;
    for (var p = Object.getPrototypeOf(el); p && !d; p = Object.getPrototypeOf(p)) {
      d = Object.getOwnPropertyDescriptor(p, 'value');
    }
    if (d && d.set) d.set.call(el, text); else el.value = text;
    el.dispatchEvent(new Event('input', { bubbles: true }));
    el.dispatchEvent(new Event('change', { bubbles: true }));
  }

  // The page's own window, where its globals live, when the userscript
  // manager sandboxes this script.
  var page = typeof unsafeWindow !== 'undefined' ? unsafeWindow : window;

  // A named element or page from a page file comes as c.target: how to
  // find it, what to call it, and the page it must be on.
  function label(ref, desc) { return desc && desc !== ref ? desc + ' (' + ref + ')' : ref; }

  function what(c) {
    var t = c.target;
    if (!t) return c.args[0];
    var how = t.css || t.js;
    return label(t.ref, t.desc) + (how ? ': ' + how : '');
  }

  // Why this isn't page p, or '' when it is.
  function pageProblem(p) {
    if (p.title && document.title !== p.title) return 'its title is ' + JSON.stringify(document.title) + ', want ' + JSON.stringify(p.title);
    if (p.url && !new RegExp(p.url).test(location.href)) return 'its URL ' + location.href + ' doesn\'t match /' + p.url + '/';
    if (p.selector && !document.querySelector(p.selector)) return 'nothing on it matches ' + p.selector;
    return '';
  }

  function checkPage(c) {
    var p = c.target && c.target.page;
    var why = p ? pageProblem(p) : '';
    if (why) throw new Error('not on ' + label(p.ref, p.desc) + ': ' + why);
  }

  // Everything the selector or the target finds, in order.
  function all(c) {
    var t = c.target;
    if (!t || (!t.css && !t.js)) return Array.prototype.slice.call(document.querySelectorAll(c.args[0]));
    if (t.css) return Array.prototype.slice.call(document.querySelectorAll(t.css));
    var v = page.eval(t.js);
    if (v === null || v === undefined) return [];
    if (v.nodeType === 1) return [v];
    if (typeof v.length === 'number') return Array.prototype.slice.call(v);
    throw new Error(label(t.ref, t.desc) + ': its jsLocator gave ' + typeof v + ', not an element');
  }

  function one(c) {
    checkPage(c);
    var el = all(c)[0];
    if (!el) throw new Error('no element matches ' + what(c));
    return el;
  }

  // Until the page is the target's (when it names one) and, unless the
  // target is just a page, something matches.
  async function waitFor(c, ms) {
    var t = c.target;
    var p = t && t.page;
    var pageOnly = t && !t.css && !t.js;
    var end = Date.now() + ms;
    for (;;) {
      var why = p ? pageProblem(p) : '';
      if (!why && (pageOnly || all(c).length)) return;
      if (Date.now() >= end) {
        var secs = (ms / 1000).toFixed(1) + 's';
        if (why) throw new Error('not on ' + label(p.ref, p.desc) + ' within ' + secs + ': ' + why);
        throw new Error('no element matched ' + what(c) + ' within ' + secs);
      }
      await sleep(50);
    }
  }

  async function run(c) {
    var a = c.args || [];
    switch (c.op) {
      case 'goto': {
        var to = new URL(a[0], location.href);
        var here = new URL(location.href);
        if (to.hash && to.href.split('#')[0] === here.href.split('#')[0] && to.hash !== here.hash) {
          location.hash = to.hash; // no new page
          return { ok: true, value: location.href };
        }
        return { ok: true, navigating: true, value: to.href, go: to.href };
      }
      case 'url': return { ok: true, value: location.href };
      case 'title': return { ok: true, value: document.title };
      case 'click': return clicked(one(c));
      case 'type': setValue(one(c), a[1]); return { ok: true };
      case 'wait': await waitFor(c, Math.max(0, (c.timeout_ms || 10000) - 500)); return { ok: true };
      case 'text': return { ok: true, value: one(c).innerText };
      case 'html': return { ok: true, value: one(c).outerHTML };
      case 'count': checkPage(c); return { ok: true, value: String(all(c).length) };
      case 'eval': {
        var v = await page.eval(a[0]);
        var s = v === undefined ? 'undefined' : page.JSON.stringify(v);
        return { ok: true, value: s === undefined ? String(v) : s };
      }
    }
    return { ok: false, error: 'unknown action ' + c.op };
  }

  function report(r) {
    if (r.status === 403 && !warned) {
      warned = true;
      console.warn('rollator: the bridge refused this userscript\'s token. Reinstall it: rollator browser userscript');
    }
  }

  async function loop() {
    var backoff = 0;
    while (!leaving) {
      var r = await send('/poll', info({}), 40000);
      if (leaving) return;
      if (r.status === 204) { backoff = 0; continue; }
      if (r.status !== 200) {
        report(r);
        backoff = Math.min(5000, backoff + 1000);
        await sleep(backoff);
        continue;
      }
      backoff = 0;
      var c;
      try { c = JSON.parse(r.text); } catch (e) { continue; }
      var res;
      try {
        res = await run(c);
      } catch (e) {
        res = { ok: false, error: String((e && e.message) || e) };
      }
      var go = res.go;
      delete res.go;
      await send('/result', info({ id: c.id, result: res }));
      if (go) { location.assign(go); return; }
    }
  }

  ['focus', 'blur'].forEach(function (ev) {
    window.addEventListener(ev, function () { send('/state', info({})); });
  });
  document.addEventListener('visibilitychange', function () { send('/state', info({})); });
  loop();
})();
